//go:build unit

package handler

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLocalJSONNoDuplicateKeys(t *testing.T) {
	for _, raw := range []string{
		`{"model":"gpt","input":[{"role":"user","content":"hello"}]}`,
		`{"metadata":{"a":1,"b":{"c":2}}}`,
	} {
		require.True(t, localJSONNoDuplicateKeys([]byte(raw)), raw)
	}
	for _, raw := range []string{
		`{"model":"first","model":"second"}`,
		`{"input":[{"role":"user","ROLE":"assistant"}]}`,
		`{"metadata":{"a":1,"A":2}}`,
		`[]`,
		`{"valid":true}{}`,
	} {
		require.False(t, localJSONNoDuplicateKeys([]byte(raw)), raw)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"metadata":{"a":1,"A":2}}`))
	var request struct {
		Metadata map[string]any `json:"metadata"`
	}
	require.ErrorIs(t, localDecode(c, &request), localopenai.ErrInvalid)
}

func TestLocalDecodeMetadataBoundary(t *testing.T) {
	body := "{}" + strings.Repeat(" ", localopenai.MaxMetadataBytes-2)
	for _, suffix := range []string{"", " ", " {}"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body+suffix))
		var value struct{}
		if suffix == "" {
			require.NoError(t, localDecode(c, &value))
		} else {
			require.ErrorIs(t, localDecode(c, &value), localopenai.ErrInvalid)
		}
	}
}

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
	_, err = localMessageHistory([]json.RawMessage{json.RawMessage(`{"role":"user","content":[{"type":"input_file"}]}`)})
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
	out, ct, err := prepareVariation(context.Background(), body, contentType)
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
	defer func() { _ = file.Close() }()
	header := make([]byte, 8)
	_, err = io.ReadFull(file, header)
	require.NoError(t, err)
	require.Equal(t, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, header)

	for _, fields := range [][][2]string{
		{{"model", "allowed"}, {"model", "forbidden"}},
		{{"model", "gpt-image-1"}, {"prompt", "override"}},
		{{"model", "gpt-image-1"}, {"n", "11"}},
		{{"model", "gpt-image-1"}, {"response_format", "url"}},
		{{"model", "gpt-image-1"}, {"size", "9999x9999"}},
	} {
		body, contentType := variationRequest(t, fields)
		_, _, err := prepareVariation(context.Background(), body, contentType)
		require.Error(t, err)
	}

	invalidBody, invalidContentType := variationRequestWithImage(t, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, [][2]string{{"model", "gpt-image-1"}})
	_, _, err = prepareVariation(context.Background(), invalidBody, invalidContentType)
	require.Error(t, err)
}

func TestImageVariationRequiresExplicitModelForGroupAllowlist(t *testing.T) {
	body, contentType := variationRequest(t, nil)
	_, _, err := prepareVariation(context.Background(), body, contentType)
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
				edit := httptest.NewRequest(http.MethodPost, testCase.want, bytes.NewReader(rewritten))
				edit.Header.Set("Content-Type", c.GetHeader("Content-Type"))
				require.NoError(t, edit.ParseMultipartForm(1<<20))
				t.Cleanup(func() { _ = edit.MultipartForm.RemoveAll() })
				require.Equal(t, variationPrompt, edit.FormValue("prompt"))
				require.Equal(t, "gpt-image-1", edit.FormValue("model"))
				require.Len(t, edit.MultipartForm.File["image"], 1)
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

func TestLocalUploadOptionalIntegrityAndFileExpiry(t *testing.T) {
	require.NoError(t, validateUploadMD5([]byte("abc"), "900150983cd24fb0d6963f7d28e17f72"))
	require.NoError(t, validateUploadMD5([]byte("abc"), ""))
	require.ErrorIs(t, validateUploadMD5([]byte("abc"), "bad"), localopenai.ErrInvalid)
	o, f, err := makeLocalFile("input.jsonl", "batch", []byte("abc"))
	require.NoError(t, err)
	require.NoError(t, applyLocalFileExpiry(&o, &f, nil))
	require.Equal(t, 30*24*time.Hour, o.Expires.Sub(o.Created))
	require.Equal(t, o.Expires.Unix(), *f.ExpiresAt)
	for _, p := range []*localFileExpiry{
		{Anchor: "invalid", Seconds: 3600},
		{Anchor: "created_at", Seconds: 3599},
		{Anchor: "created_at", Seconds: 2592001},
	} {
		require.False(t, validLocalFileExpiry(p))
	}
	require.NoError(t, applyLocalFileExpiry(&o, &f, &localFileExpiry{Anchor: "created_at", Seconds: 3600}))
	require.Equal(t, time.Hour, o.Expires.Sub(o.Created))
}

func TestLocalListIncludesPageBoundaries(t *testing.T) {
	require.Equal(t, gin.H{"object": "list", "data": []json.RawMessage{}, "has_more": false, "first_id": nil, "last_id": nil}, localList(nil, false))
	page := localList([]json.RawMessage{json.RawMessage(`{"id":"a"}`), json.RawMessage(`{"id":"b"}`)}, true)
	require.Equal(t, "a", page["first_id"])
	require.Equal(t, "b", page["last_id"])
	require.Equal(t, true, page["has_more"])
}

func TestImageVariationRejectsTruncatedValidHeader(t *testing.T) {
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	truncated := img.Bytes()[:33]
	_, _, err := image.DecodeConfig(bytes.NewReader(truncated))
	require.NoError(t, err)
	body, contentType := variationRequestWithImage(t, truncated, [][2]string{{"model", "gpt-image-1"}})
	_, _, err = prepareVariation(context.Background(), body, contentType)
	require.ErrorIs(t, err, localopenai.ErrInvalid)
}

func TestLocalConversationStructuredReplayAndIncludes(t *testing.T) {
	original := []json.RawMessage{
		json.RawMessage(`{"role":"user","content":[{"type":"input_image","image_url":"https://example.test/image.png","detail":"auto"},{"type":"input_file","file_id":"file_local_abc"}]}`),
		json.RawMessage(`{"type":"function_call","id":"fc_upstream","call_id":"call_1","name":"lookup","arguments":"{}"}`),
		json.RawMessage(`{"type":"function_call_output","call_id":"call_1","output":"result"}`),
	}
	stored, err := prepareLocalItems(original)
	require.NoError(t, err)
	require.Len(t, stored, 3)
	replay, err := localMessageHistory(stored)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://example.test/image.png","detail":"auto"},{"type":"input_file","file_id":"file_local_abc"}]}`, string(replay[0]))
	require.JSONEq(t, `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}`, string(replay[1]))
	require.JSONEq(t, string(original[2]), string(replay[2]))
	projected, err := localProjectItem(stored[0], nil)
	require.NoError(t, err)
	require.NotContains(t, string(projected), "image_url")
	projected, err = localProjectItem(stored[0], map[string]bool{"message.input_image.image_url": true})
	require.NoError(t, err)
	require.Contains(t, string(projected), "image_url")
	require.NotContains(t, string(replay[1]), "fc_upstream")
}

func TestLocalResponsesAndAttachmentSuccessPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	h := NewLocalOpenAIHandler(localopenai.New(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		groupID := int64(10)
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 7, GroupID: &groupID, Group: &service.Group{Platform: service.PlatformOpenAI}})
		c.Next()
	})
	next := func(c *gin.Context) {
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		require.Contains(t, string(body), "data:text/plain;base64,aGVsbG8=")
		require.NotContains(t, string(body), "file_local_example")
		c.Data(http.StatusOK, "application/json", []byte(`{"id":"resp_test","object":"response","status":"completed","output":[]}`))
	}
	router.POST("/v1/responses", h.WrapResponses(h.ResolveFileReferences(1<<20, next)))
	mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").WithArgs(int64(7), int64(10), "file", "file_local_example", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).
			AddRow("file_local_example", "file", []byte(`{"filename":"input.txt"}`), []byte("hello"), time.Now(), nil))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), "resp_test", int64(10), "response").WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
	mock.ExpectExec("INSERT INTO local_openai_objects").WithArgs("resp_test", int64(7), int64(10), "response", `{"id":"resp_test","object":"response","status":"completed","output":[]}`, []byte{}, sqlmock.AnyArg(), localResponseExpiryMatcher{}, int64(0)).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(`{"model":"gpt-image-1","store":true,"input":[{"role":"user","content":[{"type":"input_file","file_id":"file_local_example"}]}]}`))
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, `{"id":"resp_test","object":"response","status":"completed","output":[]}`, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestImageVariationMultipleOutputsUseEditCount(t *testing.T) {
	body, contentType := variationRequest(t, [][2]string{{"model", "gpt-image-1"}, {"n", "3"}})
	out, ct, err := prepareVariation(context.Background(), body, contentType)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(out))
	req.Header.Set("Content-Type", ct)
	require.NoError(t, req.ParseMultipartForm(1<<20))
	t.Cleanup(func() { _ = req.MultipartForm.RemoveAll() })
	require.Equal(t, "3", req.FormValue("n"))
}

func TestLocalResponseImageReferenceResolution(t *testing.T) {
	var pngData bytes.Buffer
	require.NoError(t, png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	for _, tc := range []struct {
		name, part string
		content    []byte
		notFound   bool
		status     int
	}{
		{"owned image", `{"type":"input_image","file_id":"file_local_image","detail":"high"}`, pngData.Bytes(), false, 200},
		{"escaped local id", `{"type":"input_image","file_id":"file\u005flocal_image","detail":"high"}`, pngData.Bytes(), false, 200},
		{"conflicting image url", `{"type":"input_image","file_id":"file_local_image","image_url":"https://example.org/image.png"}`, nil, false, 400},
		{"non-image file", `{"type":"input_image","file_id":"file_local_image"}`, []byte("not an image"), false, 400},
		{"not owned", `{"type":"input_image","file_id":"file_local_image"}`, nil, true, 404},
		{"external image id", `{"type":"input_image","file_id":"file_external"}`, nil, false, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			h := NewLocalOpenAIHandler(localopenai.New(db))
			router := gin.New()
			router.Use(func(c *gin.Context) {
				groupID := int64(10)
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 7, GroupID: &groupID, Group: &service.Group{Platform: service.PlatformOpenAI}})
				c.Next()
			})
			if tc.content != nil || tc.notFound {
				rows := sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"})
				if !tc.notFound {
					rows.AddRow("file_local_image", "file", []byte(`{"filename":"image.png"}`), tc.content, time.Now(), nil)
				}
				mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").
					WithArgs(int64(7), int64(10), "file", "file_local_image", int64(0)).WillReturnRows(rows)
			}
			called := false
			router.POST("/v1/responses", h.ResolveFileReferences(1<<20, func(c *gin.Context) {
				called = true
				body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				if tc.content != nil {
					require.Contains(t, string(body), "data:image/png;base64,")
					require.Contains(t, string(body), `"detail":"high"`)
					require.NotContains(t, string(body), "file_id")
					require.NotContains(t, string(body), "file_data")
					moderation := service.ExtractContentModerationInput(service.ContentModerationProtocolOpenAIResponses, body)
					require.Len(t, moderation.Images, 1)
					require.Contains(t, moderation.Images[0], "data:image/png;base64,")
				} else {
					require.Contains(t, string(body), "file_external")
				}
				c.Status(200)
			}))
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(`{"model":"gpt-5.6","input":[{"role":"user","content":[`+tc.part+`]}]}`))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.status == 200, called)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestLocalConversationIncludeProjectionForCreatedItems(t *testing.T) {
	raw := json.RawMessage(`{"id":"msg_test","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok","logprobs":[{"token":"ok"}]},{"type":"input_image","image_url":"https://example.org/image.png"}]}`)
	defaultProjection, err := localProjectItem(raw, nil)
	require.NoError(t, err)
	require.NotContains(t, string(defaultProjection), "logprobs")
	require.NotContains(t, string(defaultProjection), "image_url")
	full, err := localProjectItem(raw, map[string]bool{"message.input_image.image_url": true, "message.output_text.logprobs": true})
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(full))
	require.Contains(t, string(raw), "logprobs")
	// Unsupported selectors must be rejected before an owner mutation.
	h := NewLocalOpenAIHandler(nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/conversations/conv/items?include=unsupported", bytes.NewBufferString(`{"items":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}]}`))
	h.createItems(c)
	require.Equal(t, 400, w.Code, w.Body.String())

	for _, query := range []string{"", "?include=message.input_image.image_url"} {
		t.Run(query, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			h := NewLocalOpenAIHandler(localopenai.New(db))
			now := time.Now()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").
				WithArgs(int64(7), int64(10), "conversation", "conv_local_test", int64(0)).
				WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).
					AddRow("conv_local_test", "conversation", []byte(`{"id":"conv_local_test","object":"conversation","created_at":1,"metadata":{},"items":[]}`), []byte{}, now, nil))
			mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), "conv_local_test", int64(10), "conversation").
				WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
			mock.ExpectExec("INSERT INTO local_openai_objects").
				WithArgs("conv_local_test", int64(7), int64(10), "conversation", sqlmock.AnyArg(), []byte{}, now, nil, int64(0)).
				WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()
			router := gin.New()
			router.Use(func(c *gin.Context) {
				groupID := int64(10)
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 7, GroupID: &groupID})
				c.Next()
			})
			router.POST("/v1/conversations/:id/items", h.createItems)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/conversations/conv_local_test/items"+query,
				bytes.NewBufferString(`{"items":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://example.org/image.png"}]}]}`))
			router.ServeHTTP(w, req)
			require.Equal(t, 200, w.Code, w.Body.String())
			if query == "" {
				require.NotContains(t, w.Body.String(), "image_url")
			} else {
				require.Contains(t, w.Body.String(), "https://example.org/image.png")
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

type localJSONTextMatcher struct {
	contains []string
	excludes []string
}

func (m localJSONTextMatcher) Match(value driver.Value) bool {
	got, ok := value.(string)
	if !ok {
		return false
	}
	for _, want := range m.contains {
		if !strings.Contains(got, want) {
			return false
		}
	}
	for _, unwanted := range m.excludes {
		if strings.Contains(got, unwanted) {
			return false
		}
	}
	return true
}

func TestLocalConversationImageReferenceResolvedBeforeUpstreamAndNotPersistedExpanded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var pngData bytes.Buffer
	require.NoError(t, png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))))

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	h := NewLocalOpenAIHandler(localopenai.New(db))
	groupID := int64(10)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
			ID: 7, GroupID: &groupID, Group: &service.Group{Platform: service.PlatformOpenAI},
		})
		c.Next()
	})

	created := time.Now().UTC()
	conversationMetadata := []byte(`{"id":"conv_local_image","object":"conversation","created_at":1,"metadata":{},"items":[{"id":"msg_local_image","type":"message","role":"user","content":[{"type":"input_image","file_id":"file_local_image","detail":"high"}]}]}`)
	conversationRows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).
			AddRow("conv_local_image", "conversation", conversationMetadata, []byte{}, created, nil)
	}
	mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").
		WithArgs(int64(7), int64(10), "conversation", "conv_local_image", int64(0)).
		WillReturnRows(conversationRows())
	mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").
		WithArgs(int64(7), int64(10), "file", "file_local_image", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).
			AddRow("file_local_image", "file", []byte(`{"filename":"image.png"}`), pngData.Bytes(), created, nil))

	response := []byte(`{"id":"resp_conv_image","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"image received"}]}]}`)
	router.POST("/v1/responses", h.WrapResponses(h.ResolveFileReferences(1<<20, func(c *gin.Context) {
		body, readErr := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, readErr)
		require.Contains(t, string(body), `"image_url":"data:image/png;base64,`)
		require.Contains(t, string(body), `"detail":"high"`)
		require.Contains(t, string(body), "describe this image")
		require.NotContains(t, string(body), "file_id")
		require.NotContains(t, string(body), "file_local_image")
		c.Data(http.StatusOK, "application/json", response)
	})))

	// A successful response appends the new user turn and assistant output.
	// The persisted conversation must retain the local file reference, never
	// the expanded base64 payload that was sent only to the upstream request.
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM api_keys").
		WithArgs(int64(7), int64(10)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("DELETE FROM local_openai_objects").
		WithArgs(int64(7), int64(10)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").
		WithArgs(int64(7), int64(10), "conversation", "conv_local_image", int64(0)).
		WillReturnRows(conversationRows())
	mock.ExpectQuery("SELECT COALESCE").
		WithArgs(int64(7), "conv_local_image", int64(10), "conversation").
		WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
	mock.ExpectExec("INSERT INTO local_openai_objects").
		WithArgs("conv_local_image", int64(7), int64(10), "conversation",
			localJSONTextMatcher{
				contains: []string{`"file_id":"file_local_image"`, "describe this image", "image received"},
				excludes: []string{"data:image/png;base64,"},
			},
			[]byte{}, created, nil, int64(0)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	request := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(
		`{"model":"gpt-5.6","store":false,"conversation":"conv_local_image","input":"describe this image"}`))
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, string(response), w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

type localFileExpiryArgument struct{ seconds int64 }

func (m localFileExpiryArgument) Match(value driver.Value) bool {
	expiry, ok := value.(time.Time)
	if !ok {
		return false
	}
	delta := time.Until(expiry) - time.Duration(m.seconds)*time.Second
	return delta > -time.Minute && delta < time.Minute
}

func TestLocalFilesCreateExpiryContract(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fields  [][2]string
		seconds int64
		status  int
	}{
		{"custom", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "created_at"}, {"expires_after[seconds]", "3600"}}, 3600, 200},
		{"batch default", [][2]string{{"purpose", "batch"}}, 2592000, 200},
		{"ordinary without expiry", [][2]string{{"purpose", "user_data"}}, 0, 200},
		{"missing seconds", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "created_at"}}, 0, 400},
		{"duplicate seconds", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "created_at"}, {"expires_after[seconds]", "3600"}, {"expires_after[seconds]", "7200"}}, 0, 400},
		{"invalid anchor", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "now"}, {"expires_after[seconds]", "3600"}}, 0, 400},
		{"too short", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "created_at"}, {"expires_after[seconds]", "3599"}}, 0, 400},
		{"too long", [][2]string{{"purpose", "user_data"}, {"expires_after[anchor]", "created_at"}, {"expires_after[seconds]", "2592001"}}, 0, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, h, mock := localStorageTestRouter(t)
			r.POST("/v1/files", h.createFile)
			if tc.status == 200 {
				mock.ExpectBegin()
				mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
				mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).WillReturnResult(sqlmock.NewResult(0, 0))
				mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), sqlmock.AnyArg(), int64(10), "file").WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
				var expiry driver.Value
				if tc.seconds > 0 {
					expiry = localFileExpiryArgument{tc.seconds}
				}
				mock.ExpectExec("INSERT INTO local_openai_objects").WithArgs(sqlmock.AnyArg(), int64(7), int64(10), "file", sqlmock.AnyArg(), []byte("hello"), sqlmock.AnyArg(), expiry, int64(0)).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			}
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("file", "input.txt")
			require.NoError(t, err)
			_, err = part.Write([]byte("hello"))
			require.NoError(t, err)
			for _, f := range tc.fields {
				require.NoError(t, form.WriteField(f[0], f[1]))
			}
			require.NoError(t, form.Close())
			req := httptest.NewRequest(http.MethodPost, "/v1/files", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == 200 {
				var result localFile
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, tc.fields[0][1], result.Purpose)
				if tc.seconds == 0 {
					require.Nil(t, result.ExpiresAt)
				} else {
					require.NotNil(t, result.ExpiresAt)
					require.Equal(t, result.CreatedAt+tc.seconds, *result.ExpiresAt)
				}
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// Local file IDs are scoped to the grouped key before any provider receives
// bytes; actual native conversion and Web upload are tested independently.
func TestLocalNativeAndWebAttachmentReference(t *testing.T) {
	for _, platform := range []string{service.PlatformAnthropic, service.PlatformGemini, service.PlatformOpenAI, service.PlatformGrok} {
		t.Run(platform, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			h := NewLocalOpenAIHandler(localopenai.New(db))
			r := gin.New()
			r.Use(func(c *gin.Context) {
				group := int64(10)
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 7, GroupID: &group, Group: &service.Group{Platform: platform}})
				c.Next()
			})
			r.POST("/v1/responses", h.ResolveFileReferences(1<<20, func(c *gin.Context) {
				body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				require.Contains(t, string(body), "data:text/plain;base64,aGVsbG8=")
				require.NotContains(t, string(body), "file_local_example")
				if platform == service.PlatformAnthropic || platform == service.PlatformGemini {
					require.Equal(t, platform, c.GetString(localNativeAttachmentPlatformKey))
				}
				c.Status(200)
			}))
			if platform != service.PlatformGrok {
				mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").WithArgs(int64(7), int64(10), "file", "file_local_example", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).AddRow("file_local_example", "file", []byte(`{"filename":"input.txt"}`), []byte("hello"), time.Now(), nil))
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"model","input":[{"role":"user","content":[{"type":"input_file","file_id":"file_local_example"}]}]}`))
			if platform == service.PlatformOpenAI {
				req.Header.Set("X-ChatGPT-Web-Transport", "true")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if platform == service.PlatformGrok {
				require.Equal(t, 400, w.Code)
			} else {
				require.Equal(t, 200, w.Code, w.Body.String())
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
