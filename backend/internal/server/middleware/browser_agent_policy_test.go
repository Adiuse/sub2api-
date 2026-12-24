package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBrowserAgentRouteScope(t *testing.T) {
	for _, tc := range []struct {
		method, route, path string
		allowed             bool
	}{
		{"GET", "/v1/models", "/v1/models", true},
		{"POST", "/v1/chat/completions", "/v1/chat/completions", true},
		{"POST", "/v1/responses", "/v1/responses", true},
		{"GET", "/v1/responses/:id", "/v1/responses/resp_1", true},
		{"POST", "/v1/conversations/:id/items", "/v1/conversations/conv_1/items", true},
		{"GET", "/v1/responses", "/v1/responses", false},
		{"POST", "/v1/responses/*subpath", "/v1/responses/compact", false},
		{"POST", "/v1/messages", "/v1/messages", false},
		{"POST", "/v1/batches", "/v1/batches", false},
		{"GET", "/v1/sub2api/dot/targets", "/v1/sub2api/dot/targets", true},
		{"POST", "/v1/sub2api/dot/probe", "/v1/sub2api/dot/probe", true},
		{"POST", "/v1/sub2api/dot/submit", "/v1/sub2api/dot/submit", false},
		{"GET", "/v1/sub2api/dot/probe", "/v1/sub2api/dot/probe", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			r := gin.New()
			r.Handle(tc.method, tc.route, func(c *gin.Context) {
				require.Equal(t, tc.allowed, browserAgentRouteAllowed(c))
				c.Status(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, http.StatusNoContent, w.Code)
		})
	}
}
