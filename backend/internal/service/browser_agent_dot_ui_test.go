package service

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/gorilla/websocket"
)

func TestDotUIOnlyOwnerOperation(t *testing.T) {
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	body := []byte(`{"dot_id":"owner~dot"}`)
	// The ordinary API model dispatch path can never invoke UI navigation.
	svc := &BrowserAgentService{}
	if err := svc.Execute(t.Context(), 42, chatgptbrowseragent.OperationDotUIProbe, body, func(chatgptbrowseragent.ResponseEvent) error { return nil }); err == nil {
		t.Fatal("model route accepted UI probe")
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	svc = NewBrowserAgentService(db, &browserAgentAvailabilityRepoStub{account: &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "8"}, Status: StatusActive, Schedulable: true}}, make([]byte, 32))
	if !svc.publishOwnership(t.Context()) {
		t.Fatal("ownership unavailable")
	}
	cols := []string{"agent", "account", "profile", "status", "hash", "email", "name", "lastseen", "lease", "changed", "blocked", "settings"}
	mock.ExpectQuery("SELECT id::text, account_id, profile_id, status").WithArgs(int64(42), int64(8)).WillReturnRows(sqlmock.NewRows(cols))
	mock.ExpectQuery("SELECT profile_id, expires_at FROM chatgpt_browser_agent_pairings").WithArgs(int64(42), int64(8)).WillReturnRows(sqlmock.NewRows([]string{"profile", "expiry"}))
	if _, err = svc.ProbeDotUI(t.Context(), 42, 8, body); err == nil {
		t.Fatal("different administrator admitted")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDotUIProbeUsesPinnedSession(t *testing.T) {
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	for _, tc := range []struct {
		name, result string
		pass         bool
		evidence     bool
	}{
		{"valid", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false}`, true, false},
		{"forged delivery", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":true,"delivery_verified":true}`, false, false},
		{"wrong Dot", `{"dot_id":"other~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false}`, false, false},
		{"valid diagnostic", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false,"ui_evidence":{"version":1,"composer_room_markers":1,"composer_room_id_markers":1,"composer_conversation_id_markers":0,"composer_thread_id_markers":0,"visible_room_markers":1,"visible_message_markers":2,"visible_message_role_markers":2,"visible_log_regions":1,"visible_message_link_candidates":0,"visible_send_controls":1,"enabled_send_controls":0,"file_input_candidates":1}}`, true, true},
		{"missing diagnostic", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false}`, false, true},
		{"private diagnostic", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false,"ui_evidence":{"version":1,"composer_room_markers":1,"composer_room_id_markers":1,"composer_conversation_id_markers":0,"composer_thread_id_markers":0,"visible_room_markers":1,"visible_message_markers":2,"visible_message_role_markers":2,"visible_log_regions":1,"visible_message_link_candidates":0,"visible_send_controls":1,"enabled_send_controls":0,"file_input_candidates":1,"room_id":"synthetic-private"}}`, false, true},
		{"unsolicited diagnostic", `{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false,"ui_evidence":{"version":1,"composer_room_markers":1,"composer_room_id_markers":1,"composer_conversation_id_markers":0,"composer_thread_id_markers":0,"visible_room_markers":1,"visible_message_markers":2,"visible_message_role_markers":2,"visible_log_regions":1,"visible_message_link_candidates":0,"visible_send_controls":1,"enabled_send_controls":0,"file_input_candidates":1}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			svc := NewBrowserAgentService(db, &browserAgentAvailabilityRepoStub{account: &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "7"}, Status: StatusActive, Schedulable: true}}, make([]byte, 32))
			if !svc.publishOwnership(ctx) {
				t.Fatal("ownership unavailable")
			}
			opened := make(chan *websocket.Conn, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				up := websocket.Upgrader{}
				conn, err := up.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				opened <- conn
			}))
			defer server.Close()
			client, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if resp != nil {
				defer func() { _ = resp.Body.Close() }()
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			sess := &browserAgentSession{conn: <-opened, accountID: 42, adminID: 7, agentID: "agent", profileID: "work", closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame)}
			defer sess.close()
			sess.ready.Store(true)
			sess.lastBeat.Store(time.Now().UnixNano())
			svc.sessions[42] = sess
			expectStatus := func() {
				now := time.Now()
				mock.ExpectQuery("SELECT id::text, account_id, profile_id, status").WithArgs(int64(42), int64(7)).WillReturnRows(sqlmock.NewRows([]string{"agent", "account", "profile", "status", "hash", "email", "name", "lastseen", "lease", "changed", "blocked", "settings"}).AddRow("agent", 42, "work", "active", make([]byte, 32), "", "", now, now.Add(time.Minute), now, "", "null"))
			}
			expectHold := func(allow bool) {
				mock.ExpectBegin()
				mock.ExpectQuery("SELECT 1 FROM chatgpt_browser_agents").WithArgs("agent", int64(42), int64(7), "work").WillReturnRows(sqlmock.NewRows([]string{"one"}).AddRow(1))
				mock.ExpectQuery("SELECT 1 FROM chatgpt_browser_agents").WithArgs("agent").WillReturnRows(sqlmock.NewRows([]string{"one"}).AddRow(1))
				mock.ExpectQuery("SELECT EXISTS").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"held"}).AddRow(false))
				rows := sqlmock.NewRows([]string{"one"})
				if allow {
					rows.AddRow(1)
				}
				mock.ExpectQuery("INSERT INTO dot_connector_probe_holds").WithArgs(int64(42)).WillReturnRows(rows)
				if allow {
					mock.ExpectCommit()
				} else {
					mock.ExpectRollback()
				}
			}
			expectStatus()
			expectHold(true)
			if tc.pass {
				expectStatus()
			}
			done := make(chan error, 1)
			requestBody := `{"dot_id":"owner~dot"}`
			if tc.evidence {
				requestBody = `{"dot_id":"owner~dot","include_ui_evidence":true}`
			}
			go func() { _, err := svc.ProbeDotUI(ctx, 42, 7, []byte(requestBody)); done <- err }()
			var req browserAgentFrame
			if err := client.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if err = client.ReadJSON(&req); err != nil {
				t.Fatal(err)
			}
			decoded, err := base64.StdEncoding.DecodeString(req.BodyBase64)
			if err != nil || req.AgentID != "agent" || req.ProfileID != "work" || req.AccountID != 42 || req.OperationID != string(chatgptbrowseragent.OperationDotUIProbe) || string(decoded) != requestBody {
				t.Fatalf("unscoped request: %+v", req)
			}
			if !sess.deliver(browserAgentFrame{Type: "response", RequestID: req.RequestID, EventType: "headers", Status: http.StatusOK}) || !sess.deliver(browserAgentFrame{Type: "response", RequestID: req.RequestID, EventType: "chunk", Data: tc.result}) || !sess.deliver(browserAgentFrame{Type: "result", RequestID: req.RequestID}) {
				t.Fatal("fixture delivery failed")
			}
			select {
			case err := <-done:
				if (err == nil) != tc.pass {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("timed out")
			}
			if tc.pass {
				expectStatus()
				expectHold(false)
				_, err = svc.ProbeDotUI(ctx, 42, 7, []byte(`{"dot_id":"owner~dot"}`))
				if err == nil || !strings.Contains(err.Error(), "cooldown") {
					t.Fatalf("second UI navigation was not rate-limited: %v", err)
				}
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDotUIWireErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		code     string
		expected error
	}{
		{chatgptbrowseragent.CodeDotUIUnavailable, chatgptbrowseragent.ErrDotUIUnavailable},
		{chatgptbrowseragent.CodeDotUIInteraction, chatgptbrowseragent.ErrDotUIInteractionRequired},
		{chatgptbrowseragent.CodeDotUIBusy, chatgptbrowseragent.ErrDotUIBusy},
		{chatgptbrowseragent.CodeDotUITimeout, context.DeadlineExceeded},
	} {
		frame := browserAgentFrame{Error: tc.code}
		if validBrowserAgentResultErrorCode(tc.code) || !validBrowserAgentResultErrorCode("") || !errors.Is(browserAgentOperationResultError(chatgptbrowseragent.OperationDotUIProbe, frame), tc.expected) ||
			errors.Is(browserAgentOperationResultError(chatgptbrowseragent.OperationModelsList, frame), tc.expected) {
			t.Fatalf("unrecognized fixed error code %s", tc.code)
		}
	}
}

func TestDotUIGrantedServiceCannotBypassGroupOrTarget(t *testing.T) {
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	ctx := WithBrowserAgentPolicy(t.Context(), BrowserAgentPolicy{AccountID: 42})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	repo := &browserAgentAvailabilityRepoStub{account: &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "7"}, Status: StatusActive, Schedulable: true, GroupIDs: []int64{12}}}
	s := NewBrowserAgentService(db, repo, make([]byte, 32))
	if !s.publishOwnership(ctx) {
		t.Fatal("ownership unavailable")
	}
	grant := DotGatewayGrant{AccountID: 42, AdminID: 7, GroupID: 11, DotIDs: []string{"owner~dot"}}
	for _, body := range []string{`{"dot_id":"owner~other"}`, `{"dot_id":"owner~dot"}`} {
		if _, err := s.ProbeGrantedDotUI(ctx, grant, []byte(body)); err == nil {
			t.Fatal("unauthorized group or Dot admitted")
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDotUIBusyAndCanceledBeforeDispatch(t *testing.T) {
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	body := []byte(`{"dot_id":"owner~dot"}`)
	s := &browserAgentSession{closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame)}
	s.ready.Store(true)
	s.lastBeat.Store(time.Now().UnixNano())
	for _, id := range []string{"1", "2", "3", "4"} {
		s.pending[id] = make(chan browserAgentFrame)
	}
	if err := s.execute(t.Context(), chatgptbrowseragent.OperationDotUIProbe, body, func(chatgptbrowseragent.ResponseEvent) error { return nil }); !errors.Is(err, chatgptbrowseragent.ErrDotUIBusy) {
		t.Fatal(err)
	}
	s.pending = make(map[string]chan browserAgentFrame)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.execute(ctx, chatgptbrowseragent.OperationDotUIProbe, body, func(chatgptbrowseragent.ResponseEvent) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDotUIQueuedWriterCannotNavigateAfterCancellation(t *testing.T) {
	s := &browserAgentSession{closed: make(chan struct{})}
	s.ready.Store(true)
	s.lastBeat.Store(time.Now().UnixNano())
	ctx, cancel := context.WithCancel(t.Context())
	s.writeMu.Lock()
	result := make(chan error, 1)
	go func() {
		result <- s.writeDotProbe(ctx, browserAgentFrame{Type: "request", OperationID: string(chatgptbrowseragent.OperationDotUIProbe)})
	}()
	cancel()
	s.writeMu.Unlock()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer did not stop")
	}
}
