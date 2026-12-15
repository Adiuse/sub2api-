//go:build integration

package repository

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gorilla/websocket"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// Cut real TCP connections to the integration PostgreSQL server, not a SQL
// mock. Other integration tests use a separate pool and remain unaffected.
type browserAgentFaultDialer struct {
	mu      sync.Mutex
	blocked bool
	sockets []net.Conn
}

func (d *browserAgentFaultDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (d *browserAgentFaultDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, network, address)
}

func (d *browserAgentFaultDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	blocked := d.blocked
	d.mu.Unlock()
	if blocked {
		return nil, errors.New("fixture database disconnected")
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.blocked {
		_ = conn.Close()
		return nil, errors.New("fixture database disconnected")
	}
	d.sockets = append(d.sockets, conn)
	return conn, nil
}

func (d *browserAgentFaultDialer) setBlocked(blocked bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.blocked = blocked
	if blocked {
		for _, conn := range d.sockets {
			_ = conn.Close()
		}
		d.sockets = nil
	}
}

type recoveryWireFrame struct {
	Type           string `json:"type"`
	Protocol       int    `json:"protocol"`
	AgentID        string `json:"agent_id"`
	AccountID      int64  `json:"account_id"`
	ProfileID      string `json:"profile_id"`
	AgentToken     string `json:"agent_token"`
	Nonce          string `json:"nonce"`
	ExpectedUserID string `json:"expected_user_id"`
	ErrorCode      string `json:"error_code"`
	RequestID      string `json:"request_id"`
	OperationID    string `json:"operation_id"`
}

type browserAgentRecoveryPeer struct {
	key       ed25519.PrivateKey
	public    ed25519.PublicKey
	agentID   string
	token     string
	accountID int64
}

func (p *browserAgentRecoveryPeer) connect(t *testing.T, ctx context.Context, serverURL, pairingCode string) (*websocket.Conn, recoveryWireFrame) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for {
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(serverURL, "http"), nil)
		if err == nil {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			hello := map[string]any{
				"type": "hello", "protocol": chatgptbrowseragent.BindingProtocol,
				"profile_id": "work", "device_id": "fixture",
				"public_key": base64.RawURLEncoding.EncodeToString(p.public),
				"settings":   chatgptbrowseragent.LaunchSettings{Browser: "chrome"},
			}
			if pairingCode != "" {
				hello["pairing_code"] = pairingCode
			} else {
				hello["agent_id"], hello["agent_token"] = p.agentID, p.token
			}
			if err = conn.WriteJSON(hello); err == nil {
				var challenge recoveryWireFrame
				err = conn.ReadJSON(&challenge)
				if err == nil && (challenge.Type == "pair_challenge" || challenge.Type == "agent_challenge") {
					return conn, challenge
				}
				if err == nil && challenge.Type == "error" && challenge.ErrorCode != chatgptbrowseragent.CodeRetryable {
					_ = conn.Close()
					t.Fatalf("unexpected terminal handshake code %q", challenge.ErrorCode)
				}
			}
			_ = conn.Close()
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			t.Fatal("gateway never recovered its authenticated WSS handshake")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readRecoveryFrame(t *testing.T, conn *websocket.Conn, want string) recoveryWireFrame {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	var frame recoveryWireFrame
	require.NoError(t, conn.ReadJSON(&frame))
	require.Equal(t, want, frame.Type)
	return frame
}

func (p *browserAgentRecoveryPeer) sendProof(t *testing.T, conn *websocket.Conn, challenge recoveryWireFrame, pairing bool) {
	t.Helper()
	require.Equal(t, chatgptbrowseragent.BindingProtocol, challenge.Protocol)
	require.Equal(t, p.accountID, challenge.AccountID)
	require.Equal(t, "work", challenge.ProfileID)
	if !pairing {
		require.Equal(t, p.agentID, challenge.AgentID)
	}
	timestamp := time.Now().Unix()
	message := strings.Join([]string{
		"sub2api-browser-agent-proof-v1", challenge.AgentID, strconv.FormatInt(challenge.AccountID, 10),
		challenge.ProfileID, challenge.Nonce, strconv.FormatInt(timestamp, 10),
	}, "\n")
	proofType := "agent_proof"
	if pairing {
		proofType = "pair_proof"
	}
	require.NoError(t, conn.WriteJSON(map[string]any{
		"type": proofType, "agent_id": challenge.AgentID, "nonce": challenge.Nonce,
		"timestamp": timestamp, "signature": base64.RawURLEncoding.EncodeToString(ed25519.Sign(p.key, []byte(message))),
	}))
}

func (p *browserAgentRecoveryPeer) receiveOffer(t *testing.T, conn *websocket.Conn, challenge recoveryWireFrame) recoveryWireFrame {
	t.Helper()
	offer := readRecoveryFrame(t, conn, "credential_offer")
	require.Equal(t, challenge.AgentID, offer.AgentID)
	require.Equal(t, challenge.Nonce, offer.Nonce)
	require.NotEmpty(t, offer.AgentToken)
	return offer
}

func (p *browserAgentRecoveryPeer) sendReceipt(t *testing.T, conn *websocket.Conn, offer recoveryWireFrame) {
	t.Helper()
	p.agentID, p.token = offer.AgentID, offer.AgentToken
	timestamp := time.Now().Unix()
	message := strings.Join([]string{
		"sub2api-browser-agent-proof-v1", offer.AgentID, strconv.FormatInt(offer.AccountID, 10),
		offer.ProfileID, chatgptbrowseragent.CredentialReceiptNonce(offer.Nonce, offer.AgentToken), strconv.FormatInt(timestamp, 10),
	}, "\n")
	require.NoError(t, conn.WriteJSON(map[string]any{
		"type": "credential_saved", "protocol": chatgptbrowseragent.BindingProtocol,
		"agent_id": offer.AgentID, "account_id": offer.AccountID, "profile_id": offer.ProfileID,
		"nonce": offer.Nonce, "timestamp": timestamp,
		"signature": base64.RawURLEncoding.EncodeToString(ed25519.Sign(p.key, []byte(message))),
	}))
}

func (p *browserAgentRecoveryPeer) authenticate(t *testing.T, conn *websocket.Conn, challenge recoveryWireFrame, pairing bool) {
	t.Helper()
	p.sendProof(t, conn, challenge, pairing)
	welcomeType := "welcome"
	if pairing {
		p.sendReceipt(t, conn, p.receiveOffer(t, conn, challenge))
		welcomeType = "paired"
	}
	welcome := readRecoveryFrame(t, conn, welcomeType)
	require.Equal(t, chatgptbrowseragent.BindingProtocol, welcome.Protocol)
	require.Equal(t, challenge.AgentID, welcome.AgentID)
	require.Equal(t, p.accountID, welcome.AccountID)
	require.Equal(t, "work", welcome.ProfileID)
	require.Empty(t, welcome.AgentToken)
}

func (p *browserAgentRecoveryPeer) identity(t *testing.T, ctx context.Context, svc *service.BrowserAgentService, conn *websocket.Conn, adminID int64, initial bool) {
	t.Helper()
	challenge := readRecoveryFrame(t, conn, "identity_challenge")
	require.False(t, svc.IsAvailable(p.accountID), "handshake alone is not ready")
	require.Equal(t, p.agentID, challenge.AgentID)
	require.Equal(t, p.accountID, challenge.AccountID)
	require.Equal(t, "work", challenge.ProfileID)
	identity := "fixture-identity"
	timestamp := time.Now().Unix()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(identity))
	message := strings.Join([]string{
		"sub2api-browser-agent-identity-v1", p.agentID, strconv.FormatInt(p.accountID, 10), "work",
		challenge.Nonce, strconv.FormatInt(timestamp, 10), encoded, "", "",
	}, "\n")
	require.NoError(t, conn.WriteJSON(map[string]any{
		"type": "identity", "agent_id": p.agentID, "account_id": p.accountID,
		"profile_id": "work", "nonce": challenge.Nonce, "timestamp": timestamp,
		"identity":  map[string]string{"id": identity},
		"signature": base64.RawURLEncoding.EncodeToString(ed25519.Sign(p.key, []byte(message))),
	}))
	if initial {
		readRecoveryFrame(t, conn, "identity_received")
		require.False(t, svc.IsAvailable(p.accountID))
		status, err := svc.Status(ctx, p.accountID, adminID)
		require.NoError(t, err)
		require.NotNil(t, status)
		require.NotEmpty(t, status.IdentityFingerprint)
		require.NoError(t, svc.ConfirmIdentity(ctx, p.accountID, adminID, status.IdentityFingerprint))
	}
	bind := readRecoveryFrame(t, conn, "bind")
	require.False(t, svc.IsAvailable(p.accountID), "bind is not a ready acknowledgement")
	require.Equal(t, identity, bind.ExpectedUserID)
	require.NoError(t, conn.WriteJSON(map[string]any{
		"type": "ready", "agent_id": p.agentID, "account_id": p.accountID,
		"profile_id": "work", "nonce": bind.Nonce, "expected_user_id": identity,
	}))
	ack := readRecoveryFrame(t, conn, "ready_ack")
	require.Equal(t, bind.Nonce, ack.Nonce)
	require.Equal(t, p.agentID, ack.AgentID)
	require.Equal(t, p.accountID, ack.AccountID)
	require.Equal(t, "work", ack.ProfileID)
	require.Eventually(t, func() bool { return svc.IsAvailable(p.accountID) }, 2*time.Second, 10*time.Millisecond)
}

func startBrowserRecoveryGateway(t *testing.T, db *sql.DB, repo service.AccountRepository) (*service.BrowserAgentService, *httptest.Server) {
	t.Helper()
	svc, err := service.ProvideBrowserAgentService(db, repo, nil)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = svc.ServeConnection(req.Context(), conn)
	}))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, svc.Stop(ctx))
		server.Close()
	})
	return svc, server
}

func assertRecoveredBrowserOperation(t *testing.T, ctx context.Context, svc *service.BrowserAgentService, peer *browserAgentRecoveryPeer, conn *websocket.Conn) {
	t.Helper()
	type result struct {
		events []chatgptbrowseragent.ResponseEvent
		err    error
	}
	done := make(chan result, 1)
	go func() {
		var got result
		got.err = svc.Execute(ctx, peer.accountID, chatgptbrowseragent.OperationModelsList, nil, func(event chatgptbrowseragent.ResponseEvent) error {
			got.events = append(got.events, event)
			return nil
		})
		done <- got
	}()
	request := readRecoveryFrame(t, conn, "request")
	require.Equal(t, string(chatgptbrowseragent.OperationModelsList), request.OperationID)
	require.Equal(t, peer.agentID, request.AgentID)
	require.Equal(t, peer.accountID, request.AccountID)
	require.Equal(t, "work", request.ProfileID)
	scope := map[string]any{"agent_id": peer.agentID, "account_id": peer.accountID, "profile_id": "work", "request_id": request.RequestID}
	headers := map[string]any{"type": "response", "event_type": "headers", "status": 200}
	chunk := map[string]any{"type": "response", "event_type": "chunk", "data": "{}"}
	terminal := map[string]any{"type": "result"}
	for key, value := range scope {
		headers[key] = value
		chunk[key] = value
		terminal[key] = value
	}
	require.NoError(t, conn.WriteJSON(headers))
	require.NoError(t, conn.WriteJSON(chunk))
	require.NoError(t, conn.WriteJSON(terminal))
	select {
	case got := <-done:
		require.NoError(t, got.err)
		require.Len(t, got.events, 2)
		require.Equal(t, 200, got.events[0].Status)
		require.Equal(t, "{}", got.events[1].Data)
	case <-time.After(5 * time.Second):
		t.Fatal("operation did not complete after recovery")
	}
}

func TestBrowserAgentPostgresTransportOutageAndGatewayRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)))
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION", "1")
	client := testEntClient(t)
	admin := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin})
	account := mustCreateAccount(t, client, &service.Account{Name: "browser-recovery-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth})
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = integrationDB.ExecContext(cleanupCtx, "DELETE FROM chatgpt_browser_agents WHERE account_id=$1", account.ID)
		_, _ = integrationDB.ExecContext(cleanupCtx, "DELETE FROM chatgpt_browser_agent_pairings WHERE account_id=$1", account.ID)
		_ = client.Account.DeleteOneID(account.ID).Exec(cleanupCtx)
		_ = client.User.DeleteOneID(admin.ID).Exec(cleanupCtx)
	})
	dialer := &browserAgentFaultDialer{}
	connector, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	connector.Dialer(dialer)
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	faultClient := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = faultClient.Close() })
	repo := NewAccountRepository(faultClient, db, nil)
	require.NoError(t, repo.SetTempUnschedulable(ctx, account.ID, time.Now().Add(time.Hour), "fixture-quota"))
	svc, server := startBrowserRecoveryGateway(t, db, repo)
	pair, err := svc.CreatePairing(ctx, account.ID, "work", admin.ID, chatgptbrowseragent.LaunchSettings{Browser: "chrome"})
	require.NoError(t, err)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	peer := &browserAgentRecoveryPeer{key: priv, public: pub, accountID: account.ID}
	// Disconnect after the offer, before the durable receipt. Neither the
	// device row nor intent consumption is allowed to occur.
	abandoned, challenge := peer.connect(t, ctx, server.URL, pair.Code)
	peer.sendProof(t, abandoned, challenge, true)
	_ = peer.receiveOffer(t, abandoned, challenge)
	require.NoError(t, abandoned.Close())
	var registered, pending bool
	require.NoError(t, db.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM chatgpt_browser_agents WHERE account_id=$1),
       EXISTS(SELECT 1 FROM chatgpt_browser_agent_pairings WHERE account_id=$1)
`, account.ID).Scan(&registered, &pending))
	require.False(t, registered)
	require.True(t, pending)

	// A successful receipt commits both SQL changes. Simulate losing the
	// commit acknowledgement by reconnecting without reading it.
	unacknowledged, challenge := peer.connect(t, ctx, server.URL, pair.Code)
	peer.sendProof(t, unacknowledged, challenge, true)
	peer.sendReceipt(t, unacknowledged, peer.receiveOffer(t, unacknowledged, challenge))
	require.Eventually(t, func() bool {
		err := db.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM chatgpt_browser_agents WHERE account_id=$1),
       EXISTS(SELECT 1 FROM chatgpt_browser_agent_pairings WHERE account_id=$1)
`, account.ID).Scan(&registered, &pending)
		return err == nil && registered && !pending
	}, 5*time.Second, 25*time.Millisecond)
	require.NoError(t, unacknowledged.Close())
	conn, challenge := peer.connect(t, ctx, server.URL, "")
	defer func() { _ = conn.Close() }()
	peer.authenticate(t, conn, challenge, false)
	peer.identity(t, ctx, svc, conn, admin.ID, true)
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "fixture-quota", current.TempUnschedulableReason, "prior scheduler block must be restored")
	require.NoError(t, repo.ClearTempUnschedulable(ctx, account.ID))
	assertRecoveredBrowserOperation(t, ctx, svc, peer, conn)

	// A second service must not obtain the advisory lock.
	other, err := service.ProvideBrowserAgentService(db, repo, nil)
	if err == nil {
		_ = other.Stop(ctx)
		t.Fatal("two gateways acquired the registry")
	}

	dialer.setBlocked(true)
	defer dialer.setBlocked(false)
	pingCtx, pingCancel := context.WithTimeout(ctx, time.Second)
	require.Error(t, db.PingContext(pingCtx))
	pingCancel()
	require.Eventually(t, func() bool { return !svc.IsAvailable(account.ID) }, 15*time.Second, 50*time.Millisecond)
	require.Error(t, svc.Execute(ctx, account.ID, chatgptbrowseragent.OperationModelsList, nil, func(chatgptbrowseragent.ResponseEvent) error { return nil }))
	_ = conn.Close()
	dialer.setBlocked(false)
	recovered, challenge := peer.connect(t, ctx, server.URL, "")
	defer func() { _ = recovered.Close() }()
	peer.authenticate(t, recovered, challenge, false)
	peer.identity(t, ctx, svc, recovered, admin.ID, false)
	assertRecoveredBrowserOperation(t, ctx, svc, peer, recovered)
	current, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Empty(t, current.TempUnschedulableReason)

	// Recreate the real Gateway service and SQL registry, keeping the persisted
	// device binding. This is a service restart, not a full server binary restart.
	require.NoError(t, svc.Stop(ctx))
	require.Eventually(t, func() bool {
		var locked bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks
WHERE locktype='advisory' AND classid=1937072741 AND objid=42004
  AND objsubid=2 AND granted)`).Scan(&locked)
		return err == nil && !locked
	}, 3*time.Second, 25*time.Millisecond, "graceful Stop must release the Browser Agent registry lock")
	server.Close()
	restarted, restartedServer := startBrowserRecoveryGateway(t, db, repo)
	require.False(t, restarted.IsAvailable(account.ID))
	reconnected, challenge := peer.connect(t, ctx, restartedServer.URL, "")
	defer func() { _ = reconnected.Close() }()
	peer.authenticate(t, reconnected, challenge, false)
	peer.identity(t, ctx, restarted, reconnected, admin.ID, false)
	assertRecoveredBrowserOperation(t, ctx, restarted, peer, reconnected)
	// A revoke must fence an in-flight reconnect proof and terminate a
	// request already admitted by the old session.
	stale, staleChallenge := peer.connect(t, ctx, restartedServer.URL, "")
	defer func() { _ = stale.Close() }()
	activeDone := make(chan error, 1)
	go func() {
		activeDone <- restarted.Execute(ctx, account.ID, chatgptbrowseragent.OperationModelsList, nil, func(chatgptbrowseragent.ResponseEvent) error {
			return errors.New("unexpected event during revocation")
		})
	}()
	_ = readRecoveryFrame(t, reconnected, "request")
	require.NoError(t, restarted.Revoke(ctx, account.ID, admin.ID))
	revoke := readRecoveryFrame(t, reconnected, "revoke")
	require.Equal(t, peer.agentID, revoke.AgentID)
	require.False(t, restarted.IsAvailable(account.ID))
	select {
	case err := <-activeDone:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("revocation did not terminate active request")
	}
	peer.sendProof(t, stale, staleChallenge, false)
	rejected := readRecoveryFrame(t, stale, "error")
	require.Equal(t, chatgptbrowseragent.CodeCredentialRejected, rejected.ErrorCode)
	require.False(t, restarted.IsAvailable(account.ID))
	require.Error(t, restarted.Execute(ctx, account.ID, chatgptbrowseragent.OperationModelsList, nil, func(chatgptbrowseragent.ResponseEvent) error { return nil }))
	current, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Empty(t, current.TempUnschedulableReason, "stale execution must not restore a revoked block")
}

func TestBrowserClusterPostgresTakeover(t *testing.T) {
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)))
	t.Setenv("BROWSER_AGENT_PEERS", `{"a":"https://a.internal","b":"https://b.internal"}`)
	client := testEntClient(t)
	repo := NewAccountRepository(client, integrationDB, nil)
	start := func(node string) *service.BrowserAgentService {
		t.Setenv("BROWSER_AGENT_NODE", node)
		s, err := service.ProvideBrowserAgentService(integrationDB, repo, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.Stop(context.Background()) })
		return s
	}
	a, b := start("a"), start("b")
	ctx := t.Context()
	results := make(chan bool, 32)
	for i := 0; i < cap(results); i++ {
		go func() {
			local, errA := a.BrowserOwner(ctx)
			remote, errB := b.BrowserOwner(ctx)
			results <- errA == nil && local == nil && errB == nil && remote != nil && remote.Host == "a.internal"
		}()
	}
	for i := 0; i < cap(results); i++ {
		require.True(t, <-results)
	}
	_, err := b.NewBrowserAccount(ctx, 1, 1, "follower")
	require.ErrorContains(t, err, "ownership unavailable")
	require.NoError(t, a.Stop(ctx))
	require.Eventually(t, func() bool {
		target, err := b.BrowserOwner(ctx)
		return err == nil && target == nil
	}, 15*time.Second, 100*time.Millisecond)
	target, err := a.BrowserOwner(ctx)
	require.NoError(t, err)
	require.NotNil(t, target)
	require.Equal(t, "b.internal", target.Host)
}

func TestBrowserIndependentPoolPairing(t *testing.T) {
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)))
	t.Setenv("BROWSER_AGENT_NODE", "")
	t.Setenv("BROWSER_AGENT_PEERS", "")
	ctx := t.Context()
	client := testEntClient(t)
	admin := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin})
	defer func() { _ = client.User.DeleteOneID(admin.ID).Exec(ctx) }()
	group, err := client.Group.Create().SetName("browser-independent-" + strconv.FormatInt(admin.ID, 10)).SetPlatform(service.PlatformOpenAI).Save(ctx)
	require.NoError(t, err)
	defer func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) }()
	repo := NewAccountRepository(client, integrationDB, nil)
	s, err := service.ProvideBrowserAgentService(integrationDB, repo, nil)
	require.NoError(t, err)
	defer func() { _ = s.Stop(ctx) }()
	id, err := s.NewBrowserAccount(ctx, admin.ID, group.ID, "Browser Independent")
	require.NoError(t, err)
	defer func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM chatgpt_browser_agent_pairings WHERE account_id=$1", id)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1", id)
		_ = client.Account.DeleteOneID(id).Exec(ctx)
	}()
	account, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, account.IsBrowserOnly())
	require.Empty(t, account.GetCredential("access_token"))
	require.NotNil(t, account.TempUnschedulableUntil)
	_, err = s.NewBrowserAccount(ctx, admin.ID, group.ID, "browser independent")
	require.ErrorIs(t, err, sql.ErrNoRows)
	settings := chatgptbrowseragent.LaunchSettings{Browser: "chrome"}
	_, err = s.CreatePairing(ctx, id, "work", admin.ID+1, settings)
	require.Error(t, err)
	pair, err := s.CreatePairing(ctx, id, "work", admin.ID, settings)
	require.NoError(t, err)
	require.NotEmpty(t, pair.Code)
}
