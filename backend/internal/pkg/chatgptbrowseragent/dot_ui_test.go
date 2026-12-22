package chatgptbrowseragent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDotUIProbeContract(t *testing.T) {
	for _, bad := range []string{`{"dot_id":"owner~dot","room_id":"anything"}`, `{"DOT_ID":"owner~dot"}`, `{"dot_id":null}`, `{"dot_id":"owner~dot","dot_id":"other~dot"}`, `{"dot_id":"owner~dot/other"}`, `{"dot_id":"owner~dot?url=x"}`, `{"dot_id":"dot"}`, `{"dot_id":"owner~dot","text":"message"}`, `{"dot_id":"owner~dot"}{}`} {
		if _, err := ValidateDotUIProbe([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	id := "owner~dot"
	if _, err := ValidateDotUIProbe([]byte(`{"dot_id":"owner~dot"}`)); err != nil {
		t.Fatal(err)
	}
	if !isDotPage(dotPageURL(id), id) {
		t.Fatal("valid target")
	}
	for _, bad := range []string{"http://chatgpt.com/dots/owner~dot", "https://chatgpt.com/dots/home", "https://chatgpt.com/dots/other~dot", "https://chatgpt.com.evil.test/dots/owner~dot", "https://user@chatgpt.com/dots/owner~dot", "https://chatgpt.com/dots/owner~dot?", "https://chatgpt.com/dots/owner%7Edot", "https://chatgpt.com/dots/owner~dot?room=x", "https://chatgpt.com/dots/owner~dot#x"} {
		if isDotPage(bad, id) {
			t.Fatal(bad)
		}
	}
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "")
	a := &Agent{}
	r := OperationRequest{ID: OperationDotUIProbe, Body: []byte(`{"dot_id":"owner~dot"}`)}
	if err := a.Execute(context.Background(), r, func(ResponseEvent) error { return nil }); err == nil {
		t.Fatal("opt-in required")
	}
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	if err := a.Execute(context.Background(), r, func(ResponseEvent) error { return nil }); !errors.Is(err, ErrIdentityNotBound) {
		t.Fatal(err)
	}
}

// The CDP transport is real WebSocket; responses are synthetic. Assert the
// exact restricted command list and cleanup on success and redirects. No
// live ChatGPT account or upstream network is used.
func TestDotUIProbeCDP(t *testing.T) {
	for _, tc := range []struct {
		name, url string
		blocked   bool
		want      error
	}{
		{"ready", "https://chatgpt.com/dots/owner~dot", false, nil},
		{"redirect", "https://chatgpt.com/dots/home", false, ErrDotUIUnavailable},
		{"cross-origin", "https://other.invalid/dots/owner~dot", false, ErrDotUIUnavailable},
		{"blocked", "https://chatgpt.com/dots/owner~dot", true, ErrDotUIInteractionRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan bool, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				up := websocket.Upgrader{}
				conn, err := up.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					done <- false
					return
				}
				defer conn.Close()
				methods := []string{"Target.createTarget", "Target.attachToTarget", "Page.enable", "Runtime.enable", "Page.navigate", "Page.getFrameTree"}
				if tc.url == dotPageURL("owner~dot") {
					methods = append(methods, "Page.createIsolatedWorld", "Runtime.evaluate")
				}
				methods = append(methods, "Target.closeTarget")
				for _, expected := range methods {
					var cmd struct {
						ID        uint64         `json:"id"`
						Method    string         `json:"method"`
						SessionID string         `json:"sessionId"`
						Params    map[string]any `json:"params"`
					}
					if err = conn.ReadJSON(&cmd); err != nil {
						t.Error(err)
						done <- false
						return
					}
					if cmd.Method != expected {
						t.Errorf("want %s got %s", expected, cmd.Method)
						done <- false
						return
					}
					if strings.HasPrefix(expected, "Page.") || strings.HasPrefix(expected, "Runtime.") {
						if cmd.SessionID != "disposable" {
							t.Error("wrong target scope")
							done <- false
							return
						}
					}
					var result any = map[string]any{}
					switch expected {
					case "Target.createTarget":
						if cmd.Params["url"] != "about:blank" || cmd.Params["background"] != true {
							t.Error("not isolated tab")
						}
						result = map[string]any{"targetId": "new-target"}
					case "Target.attachToTarget":
						if cmd.Params["targetId"] != "new-target" {
							t.Error("wrong target")
						}
						result = map[string]any{"sessionId": "disposable"}
					case "Page.navigate":
						if cmd.Params["url"] != dotPageURL("owner~dot") {
							t.Error("wrong URL")
						}
					case "Page.getFrameTree":
						result = map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "f", "url": tc.url}}}
					case "Page.createIsolatedWorld":
						if cmd.Params["grantUniveralAccess"] != false || cmd.Params["frameId"] != "f" {
							t.Error("unsafe world")
						}
						result = map[string]any{"executionContextId": 123}
					case "Runtime.evaluate":
						expression, _ := cmd.Params["expression"].(string)
						for _, forbidden := range []string{"fetch(", ".click(", "localStorage", "document.cookie", "innerHTML", "XMLHttpRequest", "/backend-api/"} {
							if strings.Contains(expression, forbidden) {
								t.Error("unexpected operation", forbidden)
							}
						}
						if cmd.Params["contextId"] != float64(123) || expression != dotUIProbeExpression(dotPageURL("owner~dot")) {
							t.Error("wrong evaluation")
						}
						result = map[string]any{"result": map[string]any{"value": dotPageProbe{Same: true, Ready: true, Available: true, Blocked: tc.blocked}}}
					case "Target.closeTarget":
						if cmd.Params["targetId"] != "new-target" {
							t.Error("closed wrong target")
						}
					}
					if err = conn.WriteJSON(map[string]any{"id": cmd.ID, "result": result}); err != nil {
						t.Error(err)
						done <- false
						return
					}
				}
				done <- true
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			c, err := dialCDP(ctx, "ws"+strings.TrimPrefix(server.URL, "http"))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			a := &Agent{cdp: c}
			result, err := a.probeDotPage(ctx, "owner~dot")
			if !errors.Is(err, tc.want) {
				t.Fatalf("%+v %v", result, err)
			}
			if tc.want == nil && !result.Available {
				t.Fatal("missing composer")
			}
			select {
			case ok := <-done:
				if !ok {
					t.Fatal("fixture did not finish")
				}
			case <-ctx.Done():
				t.Fatal("no cleanup")
			}
		})
	}
}

// Emit exactly the constant expression to a local fixture runner on request.
// No actual user input, credentials or account state are included.
func TestDotUIProbeExpressionContract(t *testing.T) {
	result := DotUIProbeResult{DotID: "owner~dot", PageReady: true, ComposerAvailable: true}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"room_verified":false`) || !strings.Contains(string(data), `"delivery_verified":false`) {
		t.Fatal(string(data))
	}
}

// The separate Chromium fixture obtains the exact production expression.
// The only input here is a fabricated Dot ID.
func TestDotUIProbeFixtureExpression(t *testing.T) {
	fmt.Println("DOT_UI_EXPR_BASE64:" + base64.StdEncoding.EncodeToString([]byte(dotUIProbeExpression(dotPageURL("owner~dot")))))
}
