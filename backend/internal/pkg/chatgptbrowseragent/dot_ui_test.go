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
	for _, bad := range []string{`{"dot_id":"owner~dot","room_id":"anything"}`, `{"dot_id":"owner~dot","include_ui_evidence":false}`, `{"dot_id":"owner~dot","include_ui_evidence":null}`, `{"dot_id":"owner~dot","INCLUDE_UI_EVIDENCE":true}`, `{"dot_id":"owner~dot","include_ui_evidence":true,"selector":"*"}`, `{"DOT_ID":"owner~dot"}`, `{"dot_id":null}`, `{"dot_id":"owner~dot","dot_id":"other~dot"}`, `{"dot_id":"owner~dot/other"}`, `{"dot_id":"owner~dot?url=x"}`, `{"dot_id":"dot"}`, `{"dot_id":"owner~dot","text":"message"}`, `{"dot_id":"owner~dot"}{}`} {
		if _, err := ValidateDotUIProbe([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	id := "owner~dot"
	if _, err := ValidateDotUIProbe([]byte(`{"dot_id":"owner~dot"}`)); err != nil {
		t.Fatal(err)
	}
	if req, err := ValidateDotUIProbe([]byte(`{"dot_id":"owner~dot","include_ui_evidence":true}`)); err != nil || !req.IncludeUIEvidence {
		t.Fatal("valid diagnostic rejected", err)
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
		{"cleanup-unconfirmed", "https://chatgpt.com/dots/owner~dot", false, ErrDotUIUnavailable},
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
				defer func() { _ = conn.Close() }()
				methods := []string{"Target.createTarget", "Target.attachToTarget", "Page.enable", "Runtime.enable", "Page.navigate", "Page.getFrameTree"}
				if tc.url == dotPageURL("owner~dot") {
					methods = append(methods, "Page.createIsolatedWorld", "Runtime.evaluate")
				}
				methods = append(methods, "Target.closeTarget")
				if tc.name != "cleanup-unconfirmed" {
					methods = append(methods, "Target.getTargets")
				}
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
						result = map[string]any{"success": tc.name != "cleanup-unconfirmed"}
					case "Target.getTargets":
						result = map[string]any{"targetInfos": []any{map[string]any{"targetId": "existing-user-tab"}}}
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
			defer func() { _ = c.Close() }()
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

func TestDotUIEvidenceFixtureExpression(t *testing.T) {
	fmt.Println("DOT_UI_EVIDENCE_EXPR_BASE64:" + base64.StdEncoding.EncodeToString([]byte(dotUIProbeExpression(dotPageURL("owner~dot"), true))))
}

// A real WebSocket fake CDP peer: the visible diagnostic changes during
// initial rendering. The Agent must wait for stable buckets, never click
// or fetch anything, and close only its own disposable target.
func TestDotUIEvidenceCDPSettling(t *testing.T) {
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = conn.Close() }()
		prefix := []string{"Target.createTarget", "Target.attachToTarget", "Page.enable", "Runtime.enable", "Page.navigate"}
		loop := []string{"Page.getFrameTree", "Page.createIsolatedWorld", "Runtime.evaluate"}
		index, reads := 0, 0
		for {
			var cmd struct {
				ID        uint64         `json:"id"`
				Method    string         `json:"method"`
				SessionID string         `json:"sessionId"`
				Params    map[string]any `json:"params"`
			}
			if err = conn.ReadJSON(&cmd); err != nil {
				done <- err
				return
			}
			if cmd.Method == "Target.closeTarget" {
				if reads < 6 || index < len(prefix) || (index-len(prefix))%3 != 0 || cmd.Params["targetId"] != "disposable" {
					done <- fmt.Errorf("premature/wrong cleanup after %d reads", reads)
					return
				}
				err = conn.WriteJSON(map[string]any{"id": cmd.ID, "result": map[string]any{"success": true}})
				if err != nil {
					done <- err
					return
				}
				var verification struct {
					ID     uint64 `json:"id"`
					Method string `json:"method"`
				}
				if err = conn.ReadJSON(&verification); err != nil || verification.Method != "Target.getTargets" {
					done <- fmt.Errorf("cleanup verification: %v %s", err, verification.Method)
					return
				}
				err = conn.WriteJSON(map[string]any{"id": verification.ID, "result": map[string]any{"targetInfos": []any{}}})
				done <- err
				return
			}
			var want string
			if index < len(prefix) {
				want = prefix[index]
			} else {
				want = loop[(index-len(prefix))%3]
			}
			index++
			if cmd.Method != want {
				done <- fmt.Errorf("unexpected CDP command %s, expected %s", cmd.Method, want)
				return
			}
			var value any = map[string]any{}
			switch cmd.Method {
			case "Target.createTarget":
				value = map[string]any{"targetId": "disposable"}
			case "Target.attachToTarget":
				value = map[string]any{"sessionId": "scoped"}
			case "Page.getFrameTree":
				value = map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "f", "url": dotPageURL("owner~dot")}}}
			case "Page.createIsolatedWorld":
				value = map[string]any{"executionContextId": 123}
			case "Runtime.evaluate":
				if cmd.Params["expression"] != dotUIProbeExpression(dotPageURL("owner~dot"), true) || cmd.SessionID != "scoped" {
					done <- fmt.Errorf("wrong evaluation scope")
					return
				}
				reads++
				e := DotUIEvidence{Version: 1, VisibleSendControls: 1}
				if reads >= 2 {
					e.VisibleMessageMarkers = 2
				}
				value = map[string]any{"result": map[string]any{"value": dotPageProbe{Same: true, Ready: true, Available: true, UIEvidence: &e}}}
			}
			if err = conn.WriteJSON(map[string]any{"id": cmd.ID, "result": value}); err != nil {
				done <- err
				return
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialCDP(ctx, "ws"+strings.TrimPrefix(server.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	a := &Agent{cdp: c}
	result, err := a.probeDotPage(ctx, "owner~dot", true)
	if err != nil || result.UIEvidence == nil || result.UIEvidence.VisibleMessageMarkers != 2 {
		t.Fatalf("diagnostic failed: %+v %v", result, err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("missing cleanup")
	}
}

func TestDotUIErrorCodesArePageLocal(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{ErrDotUIUnavailable, CodeDotUIUnavailable}, {ErrDotUIInteractionRequired, CodeDotUIInteraction}, {ErrDotUIBusy, CodeDotUIBusy}, {context.DeadlineExceeded, CodeDotUITimeout}, {ErrIdentityMismatch, ""}, {ErrUpstreamInteractionRequired, ""},
	} {
		got := DotUIErrorCode(tc.err)
		if got != tc.code || isDotPageErrorCode(got) != (tc.code != "") {
			t.Fatalf("unexpected classification %q", got)
		}
	}
}

func TestDotUILogRequestIDRejectsSensitiveValues(t *testing.T) {
	valid := "12345678-1234-1234-abcd-123456789abc"
	if safeDotLogRequestID(valid) != valid {
		t.Fatal("valid correlation lost")
	}
	for _, bad := range []string{"synthetic secret token", "12345678-1234-1234-abcd-123456789abZ", strings.Repeat("x", 36), "12345678-1234-1234-abcd-123456789abc\n"} {
		if safeDotLogRequestID(bad) != "" {
			t.Fatal("peer-controlled correlation logged")
		}
	}
}
