package handler

import (
	"context"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dotconnector"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Exercises the actual handler. Middleware identity is injected as a fixture;
// no real account, key or browser is involved. Successful grant reaches the
// existing BrowserAgent service getter, while negative cases cannot.
func TestDotGatewayHandlerScope(t *testing.T) {
	t.Setenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED", "1")
	t.Setenv("BROWSER_AGENT_DOT_GATEWAY_GRANTS", "5:7:42:owner~dot")
	groupID := int64(11)
	for _, tc := range []struct {
		name, path, body string
		keyID, pin       int64
		want             int
	}{
		{"allowed probe", "/probe", `{"dot_id":"owner~dot"}`, 5, 42, 503},
		{"configured list", "/targets", "", 5, 42, 503},
		{"other key", "/probe", `{"dot_id":"owner~dot"}`, 6, 42, 403},
		{"other pin", "/probe", `{"dot_id":"owner~dot"}`, 5, 43, 403},
		{"other Dot", "/probe", `{"dot_id":"other~dot"}`, 5, 42, 403},
		{"submit body", "/probe", `{"dot_id":"owner~dot","text":"send me"}`, 5, 42, 400},
		{"forged account", "/probe", `{"dot_id":"owner~dot","account_id":"42"}`, 5, 42, 400},
		{"duplicate", "/probe", `{"dot_id":"owner~dot","dot_id":"other~dot"}`, 5, 42, 400},
		{"query bypass", "/probe?room_id=abc", `{"dot_id":"owner~dot"}`, 5, 42, 400},
		{"no auth", "/targets", "", 0, 42, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				if tc.keyID > 0 {
					c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: tc.keyID, UserID: 7, Status: service.StatusAPIKeyActive, GroupID: &groupID, User: &service.User{ID: 7, Role: service.RoleAdmin, Status: service.StatusActive}, Group: &service.Group{ID: 11, Platform: service.PlatformOpenAI, Status: service.StatusActive}})
					c.Request = c.Request.WithContext(service.WithBrowserAgentPolicy(c.Request.Context(), service.BrowserAgentPolicy{AccountID: tc.pin}))
				}
			})
			h := &OpenAIGatewayHandler{}
			r.POST("/probe", h.ProbePinnedDotUI)
			r.GET("/targets", h.ListPinnedDotTargets)
			method := http.MethodPost
			if tc.path == "/targets" {
				method = http.MethodGet
			}
			req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status %d wanted %d: %s", w.Code, tc.want, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "other~dot") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("unexpected response")
			}
		})
	}
}

func TestDotGatewayProbeError(t *testing.T) {
	for _, tc := range []struct {
		err         error
		status      int
		code, retry string
	}{
		{&chatgptweb.UpstreamError{StatusCode: 429, Message: "private"}, 429, "rate_limited", ""},
		{service.ErrDotProbeCooldown, 429, "dot_probe_cooldown", "10"},
		{dotconnector.ErrReadHeld, 429, "rate_limited", ""},
		{chatgptbrowseragent.ErrDotUIBusy, 429, chatgptbrowseragent.CodeDotUIBusy, "10"},
		{context.DeadlineExceeded, 504, chatgptbrowseragent.CodeDotUITimeout, ""},
		{chatgptbrowseragent.ErrDotUIInteractionRequired, 409, chatgptbrowseragent.CodeDotUIInteraction, ""},
		{errors.New("synthetic private error"), 409, "dot_ui_unavailable_or_unverified", ""},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		writeDotProbeError(c, tc.err)
		if recorder.Code != tc.status || recorder.Header().Get("Retry-After") != tc.retry || recorder.Body.String() != `{"error":"`+tc.code+`"}` {
			t.Fatalf("invalid classification %d %s", recorder.Code, recorder.Body.String())
		}
	}
}
