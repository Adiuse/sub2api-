//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLocalUploadAssembly(t *testing.T) {
	u := localUpload{Status: "pending", Bytes: 6, Parts: []localUploadPart{
		{ID: "a", Offset: 0, Bytes: 3}, {ID: "b", Offset: 3, Bytes: 3},
	}}
	got, err := assembleUpload(u, []byte("abc123"), []string{"b", "a"})
	require.NoError(t, err)
	require.Equal(t, []byte("123abc"), got)
	for _, ids := range [][]string{{"a", "a"}, {"a"}, {"a", "other"}, {}} {
		_, err := assembleUpload(u, []byte("abc123"), ids)
		require.ErrorIs(t, err, localopenai.ErrInvalid)
	}
	u.Status = "cancelled"
	_, err = assembleUpload(u, []byte("abc123"), []string{"a", "b"})
	require.ErrorIs(t, err, localopenai.ErrInvalid)
}

func TestLocalConversationPreservesRolesAndRejectsUnsupportedContent(t *testing.T) {
	input := []json.RawMessage{json.RawMessage(`{"role":"developer","content":"rule"}`), json.RawMessage(`{"role":"user","content":[{"type":"input_text","text":"hello"}]}`)}
	history, err := localMessageHistory(input)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.JSONEq(t, `{"type":"message","role":"developer","content":"rule"}`, string(history[0]))
	require.JSONEq(t, `{"type":"message","role":"user","content":"hello"}`, string(history[1]))
	items, err := prepareLocalItems(input)
	require.NoError(t, err)
	require.NotEqual(t, itemID(items[0]), itemID(items[1]))
	require.NotEmpty(t, itemID(items[0]))
	_, err = localMessageHistory([]json.RawMessage{json.RawMessage(`{"type":"function_call","name":"test"}`)})
	require.ErrorIs(t, err, localopenai.ErrInvalid)
	_, err = localMessageHistory([]json.RawMessage{json.RawMessage(`{"role":"user","content":[{"type":"input_file","file_id":"file_local_a"}]}`)})
	require.ErrorIs(t, err, localopenai.ErrInvalid)
}

func TestLocalRoutesRequireAuthenticatedOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewLocalOpenAIHandler(nil).Register(router.Group("/v1"))
	for _, route := range []string{"/v1/files/file_local_a", "/v1/files/file_local_a/content", "/v1/responses/resp_a", "/v1/conversations/conv_local_a/items"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		require.Equal(t, http.StatusUnauthorized, w.Code, route)
	}
}

func variationRequest(t *testing.T, fields [][2]string) ([]byte, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	p, err := w.CreateFormFile("image", "test.png")
	require.NoError(t, err)
	_, err = p.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	require.NoError(t, err)
	for _, kv := range fields {
		require.NoError(t, w.WriteField(kv[0], kv[1]))
	}
	require.NoError(t, w.Close())
	return b.Bytes(), w.FormDataContentType()
}

func TestImageVariationAdaptsToEdit(t *testing.T) {
	body, contentType := variationRequest(t, [][2]string{{"model", "gpt-image-1"}, {"n", "1"}})
	out, ct, err := prepareVariation(body, contentType)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(out))
	r.Header.Set("Content-Type", ct)
	require.NoError(t, r.ParseMultipartForm(1<<20))
	t.Cleanup(func() { _ = r.MultipartForm.RemoveAll() })
	require.Equal(t, "gpt-image-1", r.FormValue("model"))
	require.Equal(t, variationPrompt, r.FormValue("prompt"))
	require.Len(t, r.MultipartForm.File["image"], 1)
	for _, fields := range [][][2]string{
		{{"model", "allowed"}, {"model", "forbidden"}},
		{{"model", "gpt-image-1"}, {"prompt", "override"}},
		{{"model", "gpt-image-1"}, {"n", "2"}},
		{{"response_format", "url"}},
	} {
		body, contentType := variationRequest(t, fields)
		_, _, err := prepareVariation(body, contentType)
		require.Error(t, err)
	}
}

func TestLocalUnaryBufferDoesNotCommitBeforeStorage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	w := &bufferUnaryResponse{ResponseWriter: c.Writer, status: 200}
	w.WriteHeader(201)
	_, err := w.WriteString(`{"id":"resp1"}`)
	require.NoError(t, err)
	require.True(t, w.Written())
	require.Equal(t, 201, w.Status())
	require.Empty(t, rec.Body.Bytes())
	_, err = w.Write(make([]byte, localopenai.MaxMetadataBytes))
	require.ErrorIs(t, err, localopenai.ErrLimit)
	require.True(t, w.overflow)
}
