package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/gorilla/websocket"
)

func TestBrowserAgentSecurePairing(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	svc := NewBrowserAgentService(db, &browserAgentAvailabilityRepoStub{}, []byte(strings.Repeat("k", 32)))
	if !svc.publishOwnership(context.Background()) {
		t.Fatal("test Browser Agent service could not publish exclusive ownership")
	}
	results := make(chan error, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, upgradeErr := upgrader.Upgrade(w, r, nil)
		if upgradeErr != nil {
			results <- upgradeErr
			return
		}
		defer func() { _ = socket.Close() }()
		results <- svc.ServeConnection(r.Context(), socket)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	dialer := websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hello := browserAgentFrame{
		Type: "hello", Protocol: chatgptbrowseragent.BindingProtocol, ProfileID: "work", DeviceID: "fixture", PairingCode: "fixture-code", Settings: chatgptbrowseragent.LaunchSettings{Browser: "chrome"},
		PublicKey: base64.RawURLEncoding.EncodeToString(pub),
	}
	digest := sha256.Sum256([]byte(hello.PairingCode))
	launch, err := json.Marshal(hello.Settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"database outage", "expired", "wrong profile", "wrong settings", "locked", "stale proof", "already consumed", "replay"} {
		t.Run(scenario, func(t *testing.T) {
			conn, resp, dialErr := dialer.DialContext(t.Context(), "wss"+strings.TrimPrefix(server.URL, "https"), nil)
			if resp != nil {
				defer func() { _ = resp.Body.Close() }()
			}
			if dialErr != nil {
				t.Fatal(dialErr)
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			query := mock.ExpectQuery("SELECT account_id, profile_id, created_by_admin_id").WithArgs(digest[:], string(launch))
			rows := sqlmock.NewRows([]string{"account", "profile", "admin", "hash", "attempts", "expiry", "settings_match"})
			expiry := time.Now().Add(time.Minute)
			profile := "work"
			switch scenario {
			case "database outage":
				query.WillReturnError(errors.New("transient database outage"))
			case "replay":
				query.WillReturnRows(rows)
			default:
				if scenario == "expired" {
					expiry = time.Now().Add(-time.Minute)
				}
				if scenario == "wrong profile" {
					profile = "other"
				}
				attempts := 0
				if scenario == "locked" {
					attempts = 5
				}
				query.WillReturnRows(rows.AddRow(42, profile, 1, digest[:], attempts, expiry, scenario != "wrong settings"))
			}
			if err := conn.WriteJSON(hello); err != nil {
				t.Fatal(err)
			}
			if scenario == "stale proof" || scenario == "already consumed" {
				var ch browserAgentFrame
				if err := conn.ReadJSON(&ch); err != nil {
					t.Fatal(err)
				}
				ts := time.Now().Unix()
				if scenario == "stale proof" {
					ts -= 120
					mock.ExpectExec("UPDATE chatgpt_browser_agent_pairings").WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectExec("DELETE FROM chatgpt_browser_agent_pairings").WillReturnResult(sqlmock.NewResult(0, 0))
				} else {
					mock.ExpectBegin()
					mock.ExpectQuery("SELECT created_by_admin_id, profile_id, pairing_code_hash").WillReturnRows(sqlmock.NewRows([]string{"owner", "profile", "hash", "expiry", "attempts"}))
					mock.ExpectRollback()
				}
				sig := ed25519.Sign(key, browserAgentProofMessage(ch.AgentID, 42, "work", ch.Nonce, ts))
				if err := conn.WriteJSON(browserAgentFrame{
					Type: "pair_proof", AgentID: ch.AgentID, Nonce: ch.Nonce, Timestamp: ts,
					Signature: base64.RawURLEncoding.EncodeToString(sig),
				}); err != nil {
					t.Fatal(err)
				}
				if scenario == "already consumed" {
					var offer browserAgentFrame
					if err := conn.ReadJSON(&offer); err != nil || offer.Type != "credential_offer" {
						t.Fatal("missing credential offer", err)
					}
					ts = time.Now().Unix()
					sig := ed25519.Sign(key, browserAgentProofMessage(offer.AgentID, offer.AccountID, offer.ProfileID,
						chatgptbrowseragent.CredentialReceiptNonce(offer.Nonce, offer.AgentToken), ts))
					if err := conn.WriteJSON(browserAgentFrame{Type: "credential_saved", Protocol: chatgptbrowseragent.BindingProtocol,
						AgentID: offer.AgentID, AccountID: offer.AccountID, ProfileID: offer.ProfileID, Nonce: offer.Nonce,
						Timestamp: ts, Signature: base64.RawURLEncoding.EncodeToString(sig)}); err != nil {
						t.Fatal(err)
					}
				}
			}
			var failure browserAgentFrame
			if err := conn.ReadJSON(&failure); err != nil {
				t.Fatal(err)
			}
			wantReason := map[string]string{
				"database outage":  chatgptbrowseragent.ReasonGatewayLookupFailed,
				"expired":          chatgptbrowseragent.ReasonPairingExpired,
				"wrong profile":    chatgptbrowseragent.ReasonPairingProfileMismatch,
				"wrong settings":   chatgptbrowseragent.ReasonPairingSettingsMismatch,
				"locked":           chatgptbrowseragent.ReasonPairingLocked,
				"stale proof":      chatgptbrowseragent.ReasonPairingClockMismatch,
				"already consumed": chatgptbrowseragent.ReasonPairingSuperseded,
				"replay":           chatgptbrowseragent.ReasonPairingInvalid,
			}[scenario]
			if failure.Type != "error" || failure.Error != wantReason {
				t.Fatalf("expected safe diagnostic %s, got %+v", wantReason, failure)
			}
			select {
			case result := <-results:
				if result == nil || IsBrowserAgentCredentialError(result) == (scenario == "database outage") {
					t.Fatalf("unexpected pairing outcome: %v", result)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("pairing did not terminate")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBrowserAgentPendingAndChallengeStates(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repo := &browserAgentAvailabilityRepoStub{account: &Account{ID: 42, Status: StatusActive, Schedulable: true}}
	svc := NewBrowserAgentService(db, repo, []byte(strings.Repeat("k", 32)))
	if !svc.publishOwnership(t.Context()) {
		t.Fatal("test Browser Agent service could not publish exclusive ownership")
	}
	session := &browserAgentSession{agentID: "fixture", accountID: 42, adminID: 7, profileID: "work", identityNonce: "fresh", identityNonceExpiry: time.Now().Add(time.Minute)}
	svc.sessions[42] = session
	for _, state := range []string{"identity_pending", "interaction_required", "reauth_required", "identity_mismatch"} {
		session.ready.Store(true)
		session.observe("fixture", []byte("hash"), "stale")
		old := session.confirmation
		mock.ExpectExec("UPDATE chatgpt_browser_agents SET").WithArgs("fixture", state).WillReturnResult(sqlmock.NewResult(0, 1))
		frame := browserAgentFrame{Type: "identity_unavailable", Nonce: "fresh", ErrorCode: state}
		if err := svc.suspendIdentity(context.Background(), session, frame); err != nil {
			t.Fatal(err)
		}
		if session.ready.Load() || session.confirmation != "" || svc.ConfirmIdentity(t.Context(), 42, 7, old) == nil {
			t.Fatal("stale confirmation survived suspension")
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayCancelsOversizedStream(t *testing.T) {
	received := make(chan browserAgentFrame, 1)
	opened := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		opened <- socket
	}))
	defer server.Close()
	client, resp, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	session := &browserAgentSession{conn: <-opened, closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame)}
	defer session.close()
	session.ready.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		var request browserAgentFrame
		if err := client.ReadJSON(&request); err != nil {
			return
		}
		session.deliver(browserAgentFrame{Type: "response", EventType: "headers", RequestID: request.RequestID, Status: http.StatusOK})
		data := strings.Repeat("x", 64<<10)
		for i := 0; i <= 64; i++ {
			session.deliver(browserAgentFrame{Type: "response", EventType: "chunk", RequestID: request.RequestID, Data: data})
		}
		var stop browserAgentFrame
		if err := client.ReadJSON(&stop); err == nil && stop.RequestID == request.RequestID {
			received <- stop
		}
	}()
	count := 0
	err = session.execute(ctx, chatgptbrowseragent.OperationModelsList, nil, func(event chatgptbrowseragent.ResponseEvent) error {
		count += len(event.Data)
		return nil
	})
	if !errors.Is(err, chatgptbrowseragent.ErrResponseTooLarge) || count != 4<<20 {
		t.Fatalf("unexpected stream result %d, %v", count, err)
	}
	select {
	case frame := <-received:
		if frame.Type != "cancel" || len(session.pending) != 0 {
			t.Fatal("cancellation did not release request")
		}
	case <-ctx.Done():
		t.Fatal("missing cancellation")
	}
}

func TestBrowserConversationRejectsSchemaDrift(t *testing.T) {
	for _, event := range []string{`{"renamed":"field"}`, `{}`, `[1]`, `invalid`} {
		stream := strings.NewReader("data: " + event + "\n\ndata: [DONE]\n\n")
		err := parseBrowserConversation(stream, func(chatgptweb.Event) error {
			t.Fatal("incompatible event reached consumer")
			return nil
		})
		if !errors.Is(err, chatgptbrowseragent.ErrUnsupportedUpstream) {
			t.Fatalf("unexpected contract error: %v", err)
		}
	}
}

func TestReadyBoundToCurrentChallenge(t *testing.T) {
	session := &browserAgentSession{
		agentID: "device", accountID: 42, profileID: "work", identityID: "user",
		bindNonce: "fresh", bindUntil: time.Now().Add(time.Minute),
	}
	valid := browserAgentFrame{Type: "ready", AgentID: "device", AccountID: 42, ProfileID: "work", ExpectedUserID: "user", Nonce: "fresh"}
	for _, change := range []func(*browserAgentFrame){
		func(f *browserAgentFrame) { f.AgentID = "other" },
		func(f *browserAgentFrame) { f.AccountID++ },
		func(f *browserAgentFrame) { f.ProfileID = "other" },
		func(f *browserAgentFrame) { f.ExpectedUserID = "other" },
		func(f *browserAgentFrame) { f.Nonce = "stale" },
		func(f *browserAgentFrame) { f.Nonce = "" },
	} {
		frame := valid
		change(&frame)
		if session.consumeReady(frame) {
			t.Fatal("foreign or stale readiness accepted")
		}
	}
	session.bindUntil = time.Now().Add(-time.Second)
	if session.consumeReady(valid) {
		t.Fatal("expired readiness accepted")
	}
	session.bindUntil = time.Now().Add(time.Minute)
	if !session.consumeReady(valid) || session.consumeReady(valid) {
		t.Fatal("ready must be accepted exactly once")
	}
}

func TestBrowserResultWithoutMessage(t *testing.T) {
	for _, frame := range []browserAgentFrame{
		{ErrorCode: "interaction_required"},
		{ErrorCode: "response_too_large"},
		{ErrorCode: "unknown"},
		{Status: http.StatusForbidden},
		{Error: "private-fixture"},
	} {
		err := browserAgentResultError(frame)
		if err == nil || strings.Contains(err.Error(), "private-fixture") {
			t.Fatal("silent success or leaked upstream detail")
		}
	}
}

func TestBrowserAgentRejectsSecondGateway(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT pg_try_advisory_lock").WillReturnRows(sqlmock.NewRows([]string{"held"}).AddRow(false))
	svc := NewBrowserAgentService(db, &browserAgentAvailabilityRepoStub{}, []byte(strings.Repeat("k", 32)))
	if err := svc.startSingleGateway(t.Context()); err == nil || !strings.Contains(err.Error(), "one replica") {
		t.Fatal("second gateway not rejected before reconciliation")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserAgentCancelledRequestTombstonesAreBoundedAndExpire(t *testing.T) {
	session := &browserAgentSession{pending: make(map[string]chan browserAgentFrame)}
	session.markCancelledRequest("request-1")
	if !session.wasCancelledRequest("request-1") {
		t.Fatal("late frame for a cancelled request was not recognized")
	}
	session.pending["request-1"] = make(chan browserAgentFrame, 1)
	if session.deliver(browserAgentFrame{RequestID: "request-1"}) {
		t.Fatal("late frame was delivered after cancellation was recorded")
	}
	delete(session.pending, "request-1")

	session.pendingMu.Lock()
	session.cancelled["expired"] = time.Now().Add(-time.Second)
	session.pendingMu.Unlock()
	if session.wasCancelledRequest("expired") {
		t.Fatal("expired cancellation tombstone was accepted")
	}
	for i := 0; i < browserAgentMaxCancelledRequests+5; i++ {
		session.markCancelledRequest(fmt.Sprintf("request-%d", i))
	}
	session.pendingMu.Lock()
	count := len(session.cancelled)
	session.pendingMu.Unlock()
	if count > browserAgentMaxCancelledRequests {
		t.Fatalf("cancellation tombstones exceeded bound: %d", count)
	}
}

func TestBrowserAgentDeliverRejectsUnknownRequestIDs(t *testing.T) {
	session := &browserAgentSession{pending: make(map[string]chan browserAgentFrame), closed: make(chan struct{})}
	if session.deliver(browserAgentFrame{RequestID: "unknown"}) {
		t.Fatal("frame for an unknown request was delivered")
	}
	waiter := make(chan browserAgentFrame, 1)
	session.pending["known"] = waiter
	if !session.deliver(browserAgentFrame{RequestID: "known", Type: "response"}) {
		t.Fatal("frame for a pending request was not delivered")
	}
}

func TestBrowserAgentCancellationReleasesBlockedDelivery(t *testing.T) {
	full := make(chan browserAgentFrame, 1)
	full <- browserAgentFrame{}
	other := make(chan browserAgentFrame, 1)
	stop := make(chan struct{})
	session := &browserAgentSession{
		pending:       map[string]chan browserAgentFrame{"slow": full, "other": other},
		deliveryStops: map[string]chan struct{}{"slow": stop},
		closed:        make(chan struct{}),
	}
	result := make(chan bool, 1)
	go func() { result <- session.deliver(browserAgentFrame{RequestID: "slow"}) }()
	session.markCancelledRequest("slow")
	session.markCancelledRequest("slow")
	select {
	case <-stop:
	default:
		t.Fatal("cancellation did not signal the blocked delivery")
	}
	select {
	case accepted := <-result:
		if accepted {
			t.Fatal("cancelled reply accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled queue stalled the session")
	}
	if !session.deliver(browserAgentFrame{RequestID: "other"}) {
		t.Fatal("unrelated request lost")
	}
}

func TestBrowserAgentCatalogAdmissionPinsSession(t *testing.T) {
	for _, tc := range []struct {
		name, catalog string
		replace, pass bool
	}{
		{"allowed", `{"models":[{"slug":"fixture"}]}`, false, true},
		{"different model", `{"models":[{"slug":"other"}]}`, false, false},
		{"disabled", `{"models":[{"slug":"fixture","enabled":false}]}`, false, false},
		{"invalid availability", `{"models":[{"slug":"fixture","enabled":"false"}]}`, false, false},
		{"ambiguous", `{"models":[],"models":[{"slug":"fixture"}]}`, false, false},
		{"reconnected", `{"models":[{"slug":"fixture"}]}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened := make(chan *websocket.Conn, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upgrader := websocket.Upgrader{}
				socket, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				opened <- socket
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if resp != nil {
				defer func() { _ = resp.Body.Close() }()
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			session := &browserAgentSession{
				conn: <-opened, accountID: 42, agentID: "device", profileID: "work",
				closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame),
			}
			defer session.close()
			session.ready.Store(true)
			session.lastBeat.Store(time.Now().UnixNano())
			svc := &BrowserAgentService{sessions: map[int64]*browserAgentSession{42: session}}
			done := make(chan error, 1)
			go func() {
				done <- svc.Execute(ctx, 42, chatgptbrowseragent.OperationConversationCreate, []byte(`{"model":"fixture"}`), func(chatgptbrowseragent.ResponseEvent) error { return nil })
			}()
			deadline, _ := ctx.Deadline()
			if err := client.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			var req browserAgentFrame
			if err := client.ReadJSON(&req); err != nil || req.OperationID != string(chatgptbrowseragent.OperationModelsList) || req.BodyBase64 != "" {
				t.Fatalf("first operation was not catalog-only: %v", err)
			}
			if tc.replace {
				svc.mu.Lock()
				delete(svc.sessions, 42)
				svc.mu.Unlock()
			}
			reply := func(id, data string) {
				session.deliver(browserAgentFrame{Type: "response", EventType: "headers", RequestID: id, Status: http.StatusOK})
				session.deliver(browserAgentFrame{Type: "response", EventType: "chunk", RequestID: id, Data: data})
				session.deliver(browserAgentFrame{Type: "result", RequestID: id})
			}
			reply(req.RequestID, tc.catalog)
			if tc.pass {
				if err := client.ReadJSON(&req); err != nil || req.OperationID != string(chatgptbrowseragent.OperationConversationCreate) || req.AccountID != 42 {
					t.Fatalf("authorized generation missing: %v", err)
				}
				reply(req.RequestID, "ok")
			}
			select {
			case err := <-done:
				if (err == nil) != tc.pass || ctx.Err() != nil {
					t.Fatalf("unexpected admission outcome: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("model admission stalled or dispatched a disallowed request")
			}
		})
	}
}

type browserPairExpiryMatcher struct{ start time.Time }

func (m browserPairExpiryMatcher) Match(v driver.Value) bool {
	ts, ok := v.(time.Time)
	return ok && !ts.Before(m.start.Add(15*time.Minute)) && !ts.After(m.start.Add(15*time.Minute+5*time.Second))
}

func TestBrowserAgentCreatePairingExpiresInFifteenMinutes(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repo := &browserAgentAvailabilityRepoStub{account: &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "1"}, Status: StatusActive, Schedulable: true}}
	svc := NewBrowserAgentService(db, repo, []byte(strings.Repeat("k", 32)))
	if !svc.publishOwnership(context.Background()) {
		t.Fatal("failed to publish test ownership")
	}
	start := time.Now()
	mock.ExpectBegin()
	mock.ExpectExec("SELECT id FROM accounts").WithArgs(int64(42)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT created_by_admin_id FROM chatgpt_browser_agents").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"owner"}))
	mock.ExpectQuery("SELECT created_by_admin_id FROM chatgpt_browser_agent_pairings").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"owner"}))
	mock.ExpectQuery("SELECT EXISTS").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"bound"}).AddRow(false))
	mock.ExpectExec("DELETE FROM chatgpt_browser_agent_pairings").WithArgs(int64(42), int64(1)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO chatgpt_browser_agent_pairings").WithArgs(int64(42), "work", int64(1), sqlmock.AnyArg(), browserPairExpiryMatcher{start}, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	result, err := svc.CreatePairing(t.Context(), 42, "work", 1, chatgptbrowseragent.LaunchSettings{Browser: "chrome"})
	if err != nil || result == nil || !(browserPairExpiryMatcher{start}).Match(result.ExpiresAt) {
		t.Fatalf("invalid pairing expiry: %v", err)
	}
	if repo.setReason != "browser_agent:pairing_pending" || !repo.setUntil.Equal(browserAgentUnavailableUntil) {
		t.Fatal("browser-only hold weakened")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
