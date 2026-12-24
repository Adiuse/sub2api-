package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Real loopback CDP fixture. It never navigates a real site or handles a
// challenge; it proves which window requests the Agent produces and when.
func TestManualLoginOpensNoBackgroundWindowUntilOwnerContinues(t *testing.T) {
	var creates, backgrounds, bindings, navigations atomic.Int32
	var u websocket.Upgrader
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			var req struct {
				ID        uint64         `json:"id"`
				Method    string         `json:"method"`
				SessionID string         `json:"sessionId"`
				Params    map[string]any `json:"params"`
			}
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			result := map[string]any{}
			switch req.Method {
			case "Target.getTargets":
				result["targetInfos"] = []any{map[string]any{"targetId": "initial", "type": "page", "url": "about:blank", "attached": false}}
			case "Target.createTarget":
				creates.Add(1)
				if req.Params["newWindow"] != true {
					t.Error("redundant visible tab created")
				}
				backgrounds.Add(1)
				result["targetId"] = "background"
			case "Target.attachToTarget":
				result["sessionId"] = req.Params["targetId"].(string) + "-session"
			case "Runtime.addBinding":
				bindings.Add(1)
				if req.SessionID != "background-session" {
					t.Error("binding installed on manual login page")
				}
			case "Browser.getWindowForTarget":
				result["windowId"] = 1
			case "Page.navigate":
				navigations.Add(1)
			case "Runtime.evaluate":
				result["result"] = map[string]any{"value": "https://chatgpt.com/|complete"}
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Error(err)
				return
			}
			if err := conn.WriteJSON(map[string]any{"id": req.ID, "result": json.RawMessage(encoded)}); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client, err := dialCDP(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	a := &Agent{config: Config{Browser: "chrome"}, cdp: client, done: make(chan struct{})}
	if err := a.initializePageTargets(ctx, false); err != nil {
		t.Fatal(err)
	}
	if a.visibleSession != "initial-session" || a.hiddenSession != "" || creates.Load() != 0 || bindings.Load() != 0 || navigations.Load() != 1 {
		t.Fatal("login phase created extra target or background activity")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		err := waitForOwnerLogin(ctx, a.done, func(c context.Context) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-c.Done():
				return c.Err()
			}
		})
		if err == nil {
			err = a.startBackground(ctx)
		}
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("owner prompt did not start")
	}
	if backgrounds.Load() != 0 || bindings.Load() != 0 || navigations.Load() != 1 {
		t.Fatal("background opened during manual sign-in")
	}
	close(release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("background did not start after confirmation")
	}
	if a.hiddenSession != "background-session" || creates.Load() != 1 || backgrounds.Load() != 1 || bindings.Load() != 1 || navigations.Load() != 2 {
		t.Fatal("background session did not initialize exactly once")
	}
}

func TestManualLoginCancellationStopsBeforeBackground(t *testing.T) {
	for _, scenario := range []string{"context canceled", "browser closed", "owner declined"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			started := make(chan struct{})
			result := make(chan error, 1)
			rejected := errors.New("owner declined")
			go func() {
				result <- waitForOwnerLogin(ctx, done, func(c context.Context) error {
					close(started)
					if scenario == "owner declined" {
						return rejected
					}
					<-c.Done()
					return c.Err()
				})
			}()
			<-started
			var want error
			switch scenario {
			case "context canceled":
				cancel()
				want = context.Canceled
			case "browser closed":
				close(done)
				want = errRemoteBrowserExited
			default:
				want = rejected
			}
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatalf("expected %v got %v", want, err)
				}
			case <-time.After(time.Second):
				t.Fatal("login cancellation did not return")
			}
		})
	}
}

func TestVisibleLoginFallbackDoesNotOpenOrCloseExtraWindow(t *testing.T) {
	for _, scenario := range []string{"no initial page", "ambiguous initial pages"} {
		t.Run(scenario, func(t *testing.T) {
			var creates atomic.Int32
			var u websocket.Upgrader
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := u.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				for {
					var req struct {
						ID     uint64         `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if err := conn.ReadJSON(&req); err != nil {
						return
					}
					result := map[string]any{}
					switch req.Method {
					case "Target.getTargets":
						pages := []any{}
						if scenario == "ambiguous initial pages" {
							pages = append(pages, map[string]any{"targetId": "one", "type": "page", "url": "about:blank"}, map[string]any{"targetId": "two", "type": "page", "url": "about:blank"})
						}
						result["targetInfos"] = pages
					case "Target.createTarget":
						creates.Add(1)
						if req.Params["newWindow"] != false {
							t.Error("fallback opened another window")
						}
						result["targetId"] = "new-tab"
					case "Target.attachToTarget":
						if req.Params["targetId"] != "new-tab" {
							t.Error("ambiguous existing page was adopted")
						}
						result["sessionId"] = "visible"
					case "Target.closeTarget", "Browser.close":
						t.Error("another target was closed")
					case "Runtime.evaluate":
						result["result"] = map[string]any{"value": "https://chatgpt.com/|complete"}
					}
					if err := conn.WriteJSON(map[string]any{"id": req.ID, "result": result}); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			client, err := dialCDP(ctx, "ws"+strings.TrimPrefix(server.URL, "http"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			a := &Agent{config: Config{Browser: "chrome"}, cdp: client, done: make(chan struct{})}
			if err := a.initializePageTargets(ctx, false); err != nil {
				t.Fatal(err)
			}
			if creates.Load() != 1 || a.visibleSession != "visible" || a.hiddenSession != "" {
				t.Fatal("visible fallback did not remain login-only")
			}
		})
	}
}
