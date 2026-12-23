//go:build unit

package routes

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayLocalOpenAIRoutesAndVariationPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	group := allowlistGroup(service.PlatformOpenAI, true, "approved-model")
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: &handler.OpenAIGatewayHandler{},
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
		LocalOpenAI:   handler.NewLocalOpenAIHandler(localopenai.New(db)),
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
	for _, path := range []string{"/v1/files", "/v1/responses/resp_test", "/v1/conversations/conv_local_test/items", "/v1/batches", "/v1/batches/batch_local_test"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}
	for _, path := range []string{"/v1/batches", "/v1/batches/batch_local_test/cancel", "/v1/sub2api/long-context/batches", "/v1/uploads/upload_local_test/parts"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
		require.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}
	// Both local generation hooks must execute before the upstream handler.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/v1/responses", `{"model":"approved-model","conversation":"conv_local_test","previous_response_id":"resp_conflict","input":"hi","stream":true}`},
		{"/responses", `{"model":"approved-model","conversation":"conv_local_test","previous_response_id":"resp_conflict","input":"hi","stream":true}`},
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
	// Streaming conversations are now supported. Both Gateway aliases must
	// reach the scoped lookup, rather than the former blanket 400 rejection.
	for _, path := range []string{"/v1/responses", "/responses"} {
		// Native account-pin isolation is part of the production lookup
		// introduced on main; an unpinned key must use the exact zero pin.
		mock.ExpectQuery(`SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects .*browser_account_id=\$5`).
			WithArgs(int64(1), int64(1), "conversation", "conv_local_test", int64(0)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}))
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"approved-model","conversation":"conv_local_test","input":"hi","stream":true}`))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, path+": "+rec.Body.String())
		require.Contains(t, rec.Body.String(), "Object not found")
	}
	require.NoError(t, mock.ExpectationsWereMet())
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
