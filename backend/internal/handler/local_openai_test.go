//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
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

func variationRequestWithImage(t *testing.T, imageBytes []byte, fields [][2]string) ([]byte, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	p, err := w.CreateFormFile("image", "test.png")
	require.NoError(t, err)
	_, err = p.Write(imageBytes)
	require.NoError(t, err)
	for _, kv := range fields {
		require.NoError(t, w.WriteField(kv[0], kv[1]))
	}
	require.NoError(t, w.Close())
	return b.Bytes(), w.FormDataContentType()
}

func variationRequest(t *testing.T, fields [][2]string) ([]byte, string) {
	t.Helper()
	var imageBytes bytes.Buffer
	require.NoError(t, png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	return variationRequestWithImage(t, imageBytes.Bytes(), fields)
}

func TestImageVariationAdaptsToEdit(t *testing.T) {
	body, contentType := variationRequest(t, [][2]string{
		{"model", "gpt-image-1"},
		{"n", "1"},
		{"response_format", "b64_json"},
		{"size", "1024x1024"},
	})
	out, ct, err := prepareVariation(body, contentType)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(out))
	r.Header.Set("Content-Type", ct)
	require.NoError(t, r.ParseMultipartForm(1<<20))
	t.Cleanup(func() { _ = r.MultipartForm.RemoveAll() })
	require.Equal(t, "gpt-image-1", r.FormValue("model"))
	require.Equal(t, variationPrompt, r.FormValue("prompt"))
	require.Equal(t, "1024x1024", r.FormValue("size"))
	require.Len(t, r.MultipartForm.File["image"], 1)
	file, err := r.MultipartForm.File["image"][0].Open()
	require.NoError(t, err)
	defer file.Close()
	header := make([]byte, 8)
	_, err = io.ReadFull(file, header)
	require.NoError(t, err)
	require.Equal(t, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, header)

	for _, fields := range [][][2]string{
		{{"model", "allowed"}, {"model", "forbidden"}},
		{{"model", "gpt-image-1"}, {"prompt", "override"}},
		{{"model", "gpt-image-1"}, {"n", "2"}},
		{{"model", "gpt-image-1"}, {"response_format", "url"}},
		{{"model", "gpt-image-1"}, {"size", "9999x9999"}},
	} {
		body, contentType := variationRequest(t, fields)
		_, _, err := prepareVariation(body, contentType)
		require.Error(t, err)
	}

	invalidBody, invalidContentType := variationRequestWithImage(t, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, [][2]string{{"model", "gpt-image-1"}})
	_, _, err = prepareVariation(invalidBody, invalidContentType)
	require.Error(t, err)
}

func TestImageVariationRequiresExplicitModelForGroupAllowlist(t *testing.T) {
	body, contentType := variationRequest(t, nil)
	_, _, err := prepareVariation(body, contentType)
	require.Error(t, err)
}

func TestPrepareImageVariationMiddlewareRewritesEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		route string
		want  string
	}{
		{route: "/v1/images/variations", want: "/v1/images/edits"},
		{route: "/images/variations", want: "/images/edits"},
	} {
		t.Run(testCase.route, func(t *testing.T) {
			body, contentType := variationRequest(t, [][2]string{{"model", "gpt-image-1"}})
			router := gin.New()
			router.POST(testCase.route, PrepareImageVariation, func(c *gin.Context) {
				require.Equal(t, testCase.want, c.Request.URL.Path)
				require.Equal(t, EndpointImagesEdits, c.GetString(ctxKeyInboundEndpoint))
				rewritten, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				_, _, err = prepareVariation(rewritten, c.GetHeader("Content-Type"))
				require.NoError(t, err)
				c.Status(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodPost, testCase.route, bytes.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
		})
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
