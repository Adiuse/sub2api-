//go:build unit

package routes

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayLocalOpenAIRoutesAndVariationPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := allowlistGroup(service.PlatformOpenAI, true, "approved-model")
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: &handler.OpenAIGatewayHandler{},
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
		LocalOpenAI:   handler.NewLocalOpenAIHandler(nil),
	}, servermiddleware.APIKeyAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		groupID := int64(1)
		c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{
			ID: 1, GroupID: &groupID, Group: group,
		})
		c.Next()
	}), nil, nil, nil, nil, nil, &config.Config{Gateway: config.GatewayConfig{
		MaxBodySize: 1024 * 1024, TextMaxBodySize: 1024 * 1024,
	}})
	// The newly registered object GET and DELETE routes must coexist with
	// the existing Responses POST and WebSocket handlers and require auth.
	for _, path := range []string{"/v1/files", "/v1/responses/resp_test", "/v1/conversations/conv_local_test/items"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}
	// Both local generation hooks must execute before the upstream handler.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/v1/responses", `{"model":"approved-model","conversation":"conv_local_test","input":"hi","stream":true}`},
		{"/responses", `{"model":"approved-model","conversation":"conv_local_test","input":"hi","stream":true}`},
		{"/v1/responses", `{"model":"approved-model","input":[{"role":"user","content":[{"type":"input_file","file_id":"file_local_test","file_data":"invalid"}]}]}`},
		{"/responses", `{"model":"approved-model","input":[{"role":"user","content":[{"type":"input_file","file_id":"file_local_test","file_data":"invalid"}]}]}`},
		{"/v1/chat/completions", `{"model":"approved-model","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file_local_test","file_data":"invalid"}}]}]}`},
		{"/chat/completions", `{"model":"approved-model","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file_local_test","file_data":"invalid"}}]}]}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, tc.path+": "+rec.Body.String())
		require.Contains(t, rec.Body.String(), "Invalid local API request")
	}
	for _, path := range []string{"/v1/conversations", "/v1/conversations/conv_local_test/items"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"items":[`+strings.Repeat(`{"role":"user","content":"hi"},`, 20)+`{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, path)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("image", "test.png")
	require.NoError(t, err)
	_, err = part.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	require.NoError(t, err)
	require.NoError(t, form.WriteField("model", "forbidden-model"))
	require.NoError(t, form.Close())
	for _, routePath := range []string{"/v1/images/variations", "/images/variations"} {
		req := httptest.NewRequest(http.MethodPost, routePath, bytes.NewReader(body.Bytes()))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("Content-Type", form.FormDataContentType())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, routePath+": "+rec.Body.String())
		require.Contains(t, rec.Body.String(), "forbidden-model")
	}
}
