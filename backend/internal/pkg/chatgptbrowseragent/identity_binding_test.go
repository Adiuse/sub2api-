package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type identityCDPFixture struct {
	mu           sync.Mutex
	sessionID    string
	profileID    string
	sessionReads int
	profileReads int
}

func (f *identityCDPFixture) identityFor(operation OperationID) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch operation {
	case OperationIdentitySessionRead:
		f.sessionReads++
		return f.sessionID
	case OperationIdentityProfileRead:
		f.profileReads++
		return f.profileID
	default:
		return ""
	}
}

func (f *identityCDPFixture) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessionReads, f.profileReads
}

func (f *identityCDPFixture) serve(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var command struct {
			ID        uint64 `json:"id"`
			Method    string `json:"method"`
			SessionID string `json:"sessionId"`
			Params    struct {
				Expression string `json:"expression"`
			} `json:"params"`
		}
		if err := json.Unmarshal(payload, &command); err != nil {
			return
		}
		var result any = map[string]any{}
		switch command.Method {
		case "Page.getFrameTree":
			result = map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "main-frame"}}}
		case "Page.createIsolatedWorld":
			result = map[string]any{"executionContextId": 42}
		case "Runtime.evaluate":
			if strings.Contains(command.Params.Expression, "location.origin +") {
				result = map[string]any{"result": map[string]any{"value": chatGPTOrigin + "|complete"}}
			} else {
				request, err := decodeIdentityCDPRequest(command.Params.Expression)
				if err != nil {
					return
				}
				identity := f.identityFor(request.OperationID)
				body, _ := json.Marshal(Identity{ID: identity, Email: identity + "@example.test"})
				for _, event := range []wireEvent{
					{RequestID: request.RequestID, Type: "headers", Status: http.StatusOK},
					{RequestID: request.RequestID, Type: "chunk", Data: string(body)},
					{RequestID: request.RequestID, Type: "done"},
				} {
					eventPayload, _ := json.Marshal(event)
					params, _ := json.Marshal(map[string]any{
						"name": bindingName, "payload": string(eventPayload), "executionContextId": 42,
					})
					if err := conn.WriteJSON(cdpMessage{
						Method: "Runtime.bindingCalled", SessionID: command.SessionID, Params: params,
					}); err != nil {
						return
					}
				}
			}
		}
		resultJSON, _ := json.Marshal(result)
		if err := conn.WriteJSON(cdpMessage{ID: command.ID, Result: resultJSON}); err != nil {
			return
		}
	}
}

func decodeIdentityCDPRequest(expression string) (wireRequest, error) {
	const prefix = "const input = JSON.parse("
	start := strings.Index(expression, prefix)
	if start < 0 {
		return wireRequest{}, errors.New("fetch expression did not contain its request")
	}
	rest := expression[start+len(prefix):]
	end := strings.Index(rest, ");")
	if end < 0 {
		return wireRequest{}, errors.New("fetch expression request was not terminated")
	}
	var encoded string
	if err := json.Unmarshal([]byte(rest[:end]), &encoded); err != nil {
		return wireRequest{}, err
	}
	var request wireRequest
	if err := json.Unmarshal([]byte(encoded), &request); err != nil {
		return wireRequest{}, err
	}
	return request, nil
}

func newIdentityTestAgent(t *testing.T, fixture *identityCDPFixture) *Agent {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
	client, err := dialCDP(context.Background(), endpoint)
	if err != nil {
		server.Close()
		t.Fatalf("connect fake CDP: %v", err)
	}
	agent := &Agent{
		config: Config{Profile: "work"}, deviceID: "device-test",
		done: make(chan struct{}), cdp: client, hiddenSession: "hidden-session",
		requestSlots: make(chan struct{}, maxConcurrentBrowserRequests),
		requests:     make(map[string]*requestWaiter),
	}
	go agent.dispatchEvents()
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
	})
	return agent
}

func bindTestIdentity(agent *Agent, verifiedAt time.Time) {
	agent.boundIdentityID = "user-a"
	agent.bindingAccountID = 73
	agent.bindingProfileID = "work"
	agent.profileVerifiedAt = verifiedAt
}

func TestEnsureBoundIdentityRejectsChangedChatGPTSessionImmediately(t *testing.T) {
	fixture := &identityCDPFixture{sessionID: "user-b", profileID: "user-a"}
	agent := newIdentityTestAgent(t, fixture)
	bindTestIdentity(agent, time.Now())

	err := agent.ensureBoundIdentity(context.Background(), 73, "work")
	if !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("changed ChatGPT session returned %v, want ErrIdentityMismatch", err)
	}
	if agent.boundIdentityID != "" || agent.bindingAccountID != 0 || agent.bindingProfileID != "" || !agent.profileVerifiedAt.IsZero() {
		t.Fatal("session identity mismatch did not revoke the in-memory binding")
	}
	sessionReads, profileReads := fixture.counts()
	if sessionReads != 1 || profileReads != 0 {
		t.Fatalf("identity reads = session:%d profile:%d, want session:1 profile:0", sessionReads, profileReads)
	}
}

func TestEnsureBoundIdentityRefreshesProfileIdentityAfterInterval(t *testing.T) {
	fixture := &identityCDPFixture{sessionID: "user-a", profileID: "user-b"}
	agent := newIdentityTestAgent(t, fixture)
	bindTestIdentity(agent, time.Now().Add(-identityProfileRefreshInterval-time.Second))

	err := agent.ensureBoundIdentity(context.Background(), 73, "work")
	if !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("changed ChatGPT profile returned %v, want ErrIdentityMismatch", err)
	}
	if agent.boundIdentityID != "" || agent.bindingAccountID != 0 || agent.bindingProfileID != "" || !agent.profileVerifiedAt.IsZero() {
		t.Fatal("profile identity mismatch did not revoke the in-memory binding")
	}
	sessionReads, profileReads := fixture.counts()
	if sessionReads != 1 || profileReads != 1 {
		t.Fatalf("identity reads = session:%d profile:%d, want session:1 profile:1", sessionReads, profileReads)
	}
}

func TestEnsureBoundIdentityChecksSessionOnEveryOperationWithoutProfileRefresh(t *testing.T) {
	fixture := &identityCDPFixture{sessionID: "user-a", profileID: "user-a"}
	agent := newIdentityTestAgent(t, fixture)
	bindTestIdentity(agent, time.Now())

	if err := agent.ensureBoundIdentity(context.Background(), 73, "work"); err != nil {
		t.Fatalf("matching identity was rejected: %v", err)
	}
	sessionReads, profileReads := fixture.counts()
	if sessionReads != 1 || profileReads != 0 {
		t.Fatalf("identity reads = session:%d profile:%d, want session:1 profile:0", sessionReads, profileReads)
	}
}
