package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestMatchesAgentExecutionContext(t *testing.T) {
	if !matchesAgentExecutionContext(17, 17) {
		t.Fatal("matching isolated execution context was rejected")
	}
	for _, pair := range [][2]int64{{0, 0}, {0, 17}, {17, 0}, {17, 18}, {-1, -1}} {
		if matchesAgentExecutionContext(pair[0], pair[1]) {
			t.Fatalf("mismatched execution context accepted: %v", pair)
		}
	}
}

func TestCreateAgentExecutionContextUsesNamedIsolatedWorld(t *testing.T) {
	upgrader := websocket.Upgrader{}
	consumed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		for _, expected := range []struct {
			method string
			result any
		}{
			{"Page.getFrameTree", map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "main-frame"}}}},
			{"Page.createIsolatedWorld", map[string]any{"executionContextId": 73}},
		} {
			var request struct {
				ID        uint64         `json:"id"`
				Method    string         `json:"method"`
				Params    map[string]any `json:"params"`
				SessionID string         `json:"sessionId"`
			}
			if err := conn.ReadJSON(&request); err != nil {
				t.Error(err)
				return
			}
			if request.Method != expected.method || request.SessionID != "hidden-session" {
				t.Errorf("unexpected CDP command: %#v", request)
				return
			}
			if expected.method == "Page.createIsolatedWorld" {
				if request.Params["frameId"] != "main-frame" || request.Params["worldName"] != agentWorldName || request.Params["grantUniveralAccess"] != false {
					t.Errorf("isolated world was not restricted to the named world: %#v", request.Params)
					return
				}
			}
			result, err := json.Marshal(expected.result)
			if err != nil {
				t.Error(err)
				return
			}
			if err := conn.WriteJSON(map[string]any{"id": request.ID, "result": json.RawMessage(result)}); err != nil {
				t.Error(err)
				return
			}
		}
		// Success fixture stays alive until the caller consumes both responses.
		// The separate CDP tests explicitly exercise disconnect ordering.
		select {
		case <-consumed:
		case <-time.After(5 * time.Second):
			t.Error("isolated world response not consumed")
		}
	}))
	defer server.Close()
	defer close(consumed)

	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if response != nil {
		defer func() { _ = response.Body.Close() }()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := &cdpClient{
		conn: conn, pending: make(map[uint64]chan cdpResult),
		events: make(chan cdpMessage, 8), done: make(chan struct{}),
	}
	go client.readLoop()
	defer func() { _ = client.Close() }()

	agent := &Agent{cdp: client, hiddenSession: "hidden-session"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	contextID, err := agent.createAgentExecutionContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if contextID != 73 {
		t.Fatalf("unexpected isolated execution context: %d", contextID)
	}
}
