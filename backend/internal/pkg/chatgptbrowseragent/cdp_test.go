package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Reproduce the exact ordering reported by CI: both the matched reply and
// connection termination are ready before the command goroutine is scheduled.
func TestCDPReplyBeforeDisconnectIsNotLost(t *testing.T) {
	for i := 0; i < 100; i++ {
		waiter := make(chan cdpResult, 1)
		client := &cdpClient{pending: make(map[uint64]chan cdpResult), done: make(chan struct{})}
		waiter <- cdpResult{result: json.RawMessage(`{"executionContextId":73}`)}
		client.finish(errors.New("peer EOF"))
		var output struct {
			ExecutionContextID int `json:"executionContextId"`
		}
		if err := client.awaitCommandResult(context.Background(), 1, "Page.createIsolatedWorld", waiter, &output); err != nil || output.ExecutionContextID != 73 {
			t.Fatalf("matched reply lost after disconnect: output=%+v err=%v", output, err)
		}
	}
}

func TestCDPDisconnectCompletesPendingCommands(t *testing.T) {
	cases := []struct {
		name      string
		reply     map[string]any
		wantError string
	}{
		{"reply then EOF", map[string]any{"result": map[string]any{"executionContextId": 73}}, ""},
		{"command error then EOF", map[string]any{"error": map[string]any{"code": -32000, "message": "test rejected"}}, "test rejected"},
		{"EOF without reply", nil, "browser debugging connection closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upgrader := websocket.Upgrader{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
				var req cdpMessage
				if err := conn.ReadJSON(&req); err != nil {
					t.Error(err)
					return
				}
				if tc.reply != nil {
					response := make(map[string]any)
					for k, v := range tc.reply {
						response[k] = v
					}
					response["id"] = req.ID
					if err := conn.WriteJSON(response); err != nil {
						t.Error(err)
					}
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client, err := dialCDP(ctx, "ws"+strings.TrimPrefix(server.URL, "http"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			var output struct {
				ExecutionContextID int `json:"executionContextId"`
			}
			err = client.command(ctx, "hidden-session", "Page.createIsolatedWorld", nil, &output)
			if tc.wantError == "" {
				if err != nil || output.ExecutionContextID != 73 {
					t.Fatalf("reply not delivered: %+v %v", output, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
			select {
			case <-client.done:
			case <-ctx.Done():
				t.Fatal("connection not closed")
			}
			if err := client.command(ctx, "", "Page.getFrameTree", nil, nil); err == nil {
				t.Fatal("new command accepted after connection closed")
			}
			client.mu.Lock()
			defer client.mu.Unlock()
			if len(client.pending) != 0 {
				t.Fatal("pending commands not drained")
			}
		})
	}
}

func TestCDPCanceledWaitRemovesOnlyItsPendingCommand(t *testing.T) {
	canceled := make(chan cdpResult, 1)
	other := make(chan cdpResult, 1)
	client := &cdpClient{pending: map[uint64]chan cdpResult{1: canceled, 2: other}, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.awaitCommandResult(ctx, 1, "Page.getFrameTree", canceled, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if len(client.pending) != 1 || client.pending[2] != other {
		t.Fatal("wrong pending command removed")
	}
	eof := errors.New("peer EOF")
	client.finish(eof)
	if err := client.awaitCommandResult(context.Background(), 2, "Page.getFrameTree", other, nil); !errors.Is(err, eof) {
		t.Fatalf("finish failed to deliver pending error: %v", err)
	}
}
