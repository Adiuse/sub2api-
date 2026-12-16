//go:build unit

package handler

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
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

type localResponseExpiryMatcher struct{}

func (localResponseExpiryMatcher) Match(v driver.Value) bool {
	expiry, ok := v.(time.Time)
	if !ok {
		return false
	}
	delta := time.Until(expiry) - 30*24*time.Hour
	return delta > -time.Minute && delta < time.Minute
}

const localStoredResponse = `{"id":"resp_storage","object":"response","status":"completed","output":[]}`
const localResponseDeltaFrame = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"delta\":\"hi\"}\n\n"
const localResponseTerminalFrame = "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":2,\"response\":" + localStoredResponse + "}\n\n"
const localResponseDoneFrame = "data: [DONE]\n\n"

func localStorageTestRouter(t *testing.T) (*gin.Engine, *LocalOpenAIHandler, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	r := gin.New()
	r.Use(func(c *gin.Context) {
		groupID := int64(10)
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 7, GroupID: &groupID, Group: &service.Group{Platform: service.PlatformOpenAI}})
		c.Next()
	})
	return r, NewLocalOpenAIHandler(localopenai.New(db)), mock
}

func expectLocalResponseStorage(mock sqlmock.Sqlmock, persistError error) {
	expectLocalResponseStorageWithContent(mock, persistError, 0, []byte{})
}

func expectLocalResponseStorageWithContent(mock sqlmock.Sqlmock, persistError error, account int64, content driver.Value) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), "resp_storage", int64(10), "response").
		WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
	insert := mock.ExpectExec("INSERT INTO local_openai_objects").
		WithArgs("resp_storage", int64(7), int64(10), "response", localStoredResponse, content, sqlmock.AnyArg(), localResponseExpiryMatcher{}, account)
	if persistError == nil {
		insert.WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
	} else {
		insert.WillReturnError(persistError)
		mock.ExpectRollback()
	}
}

func TestLocalStoredResponseDefaultAllowsGatewaySizedInput(t *testing.T) {
	r, h, mock := localStorageTestRouter(t)
	expectLocalResponseStorage(mock, nil)
	r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		require.Greater(t, len(body), localopenai.MaxMetadataBytes)
		c.Data(http.StatusOK, "application/json", []byte(localStoredResponse))
	}))
	w := httptest.NewRecorder()
	body := `{"model":"gpt-test","input":"` + strings.Repeat("x", localopenai.MaxMetadataBytes+1) + `"}`
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, localStoredResponse, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBrowserStoredCallContinuation(t *testing.T) {
	const call = `{"type":"function_call","call_id":"call_1","name":"read","arguments":"{}"}`
	const request = `{"model":"fixture","store":false,"previous_response_id":"resp_parent","input":[{"type":"function_call_output","call_id":"call_1","output":"fixture data"}]}`
	for _, account := range []int64{42, 43} {
		r, h, mock := localStorageTestRouter(t)
		replay := browserResponseInput{AccountID: 42, Items: []json.RawMessage{json.RawMessage(`{"role":"user","content":"read"}`), json.RawMessage(call)}}
		content, err := json.Marshal(replay)
		require.NoError(t, err)
		mock.ExpectQuery("SELECT id, kind, metadata, content").WithArgs(int64(7), int64(10), "response", "resp_parent", account).WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).AddRow("resp_parent", "response", []byte(`{}`), content, time.Now(), nil))
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(service.WithBrowserAgentPolicy(c.Request.Context(), service.BrowserAgentPolicy{AccountID: account, LocalTools: true}))
			c.Next()
		})
		r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
			require.Equal(t, int64(42), account, "wrong account dispatched")
			body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
			require.NoError(t, err)
			require.NotContains(t, string(body), "previous_response_id")
			require.Contains(t, string(body), "fixture data")
			require.NoError(t, service.ValidateChatGPTWebResponses(body))
			c.Status(200)
		}))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(request)))
		if account == 42 {
			require.Equal(t, 200, w.Code)
		} else {
			require.Equal(t, 404, w.Code)
		}
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestBrowserStoredInputPrivateAndAtomic(t *testing.T) {
	r, h, mock := localStorageTestRouter(t)
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(service.WithBrowserAgentPolicy(c.Request.Context(), service.BrowserAgentPolicy{AccountID: 42, LocalTools: true}))
		c.Next()
	})
	expectLocalResponseStorageWithContent(mock, nil, 42, []byte(`{"account_id":42,"items":[{"content":"private fixture input","role":"user","type":"message"}]}`))
	r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) { c.Data(200, "application/json", []byte(localStoredResponse)) }))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"fixture","input":"private fixture input"}`)))
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, localStoredResponse, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBrowserStoredParentAdvancedWhileGenerating(t *testing.T) {
	r, h, mock := localStorageTestRouter(t)
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(service.WithBrowserAgentPolicy(c.Request.Context(), service.BrowserAgentPolicy{AccountID: 42, LocalTools: true}))
		c.Next()
	})
	expectParent := func(child string) {
		content, err := json.Marshal(browserResponseInput{AccountID: 42, Items: []json.RawMessage{json.RawMessage(`{"role":"user","content":"first"}`)}, ChildID: child})
		require.NoError(t, err)
		mock.ExpectQuery("SELECT id, kind, metadata, content").WithArgs(int64(7), int64(10), "response", "resp_parent", int64(42)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).
				AddRow("resp_parent", "response", []byte(`{}`), content, time.Now(), nil))
	}
	expectParent("")
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).WillReturnResult(sqlmock.NewResult(0, 0))
	expectParent("resp_concurrent")
	mock.ExpectRollback()
	r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
		c.Data(200, "application/json", []byte(localStoredResponse))
	}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"fixture","previous_response_id":"resp_parent","input":"next"}`)))
	require.Equal(t, http.StatusConflict, w.Code)
	require.NotContains(t, w.Body.String(), "resp_storage")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLocalStoredResponseStreamTerminalAfterCommit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		persistError error
	}{
		{"commit", nil},
		{"rollback", errors.New("database unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, h, mock := localStorageTestRouter(t)
			expectLocalResponseStorage(mock, tc.persistError)
			w := httptest.NewRecorder()
			r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
				c.Header("Content-Type", "text/event-stream")
				_, err := c.Writer.WriteString(localResponseDeltaFrame)
				require.NoError(t, err)
				require.Equal(t, localResponseDeltaFrame, w.Body.String())
				// Split a terminal frame across writes.
				_, err = c.Writer.WriteString(localResponseTerminalFrame[:27])
				require.NoError(t, err)
				_, err = c.Writer.WriteString(localResponseTerminalFrame[27:] + localResponseDoneFrame)
				require.NoError(t, err)
				require.Equal(t, localResponseDeltaFrame, w.Body.String())
			}))
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hi","stream":true}`)))
			require.Equal(t, http.StatusOK, w.Code)
			if tc.persistError == nil {
				require.Equal(t, localResponseDeltaFrame+localResponseTerminalFrame+localResponseDoneFrame, w.Body.String())
			} else {
				require.Contains(t, w.Body.String(), `"code":"local_persistence_failed"`)
				require.NotContains(t, w.Body.String(), "response.completed")
				require.NotContains(t, w.Body.String(), "[DONE]")
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestLocalStoredResponseStreamRejectsInvalidTerminalSequences(t *testing.T) {
	const lateError = "event: error\ndata: {\"type\":\"error\",\"code\":\"upstream_failure\"}\n\n"
	for _, tc := range []struct{ name, frames, want string }{
		{"duplicate done", localResponseTerminalFrame + localResponseDoneFrame + localResponseDoneFrame, "invalid_terminal_sequence"},
		{"ambiguous error label", strings.Replace(localResponseTerminalFrame, "event: response.completed", "event: error", 1), "invalid_terminal_sequence"},
		{"duplicate status", strings.Replace(localResponseTerminalFrame, `"status":`, `"status":"failed","status":`, 1), "invalid_terminal_sequence"},
		{"repeated sequence", localResponseDeltaFrame + localResponseDeltaFrame + localResponseTerminalFrame, "invalid_terminal_sequence"},
		{"decreasing sequence", localResponseDeltaFrame + strings.Replace(localResponseTerminalFrame, `"sequence_number":2`, `"sequence_number":0`, 1), "invalid_terminal_sequence"},
		{"invalid delta", "event: response.output_text.delta\ndata: {broken}\n\n" + localResponseTerminalFrame, "invalid_terminal_sequence"},
		{"missing terminal", localResponseDeltaFrame, "missing_terminal_event"},
		{"premature done marker", localResponseDeltaFrame + localResponseDoneFrame, "invalid_terminal_sequence"},
		{"truncated terminal", strings.TrimSuffix(localResponseTerminalFrame, "\n\n"), "invalid_terminal_sequence"},
		{"late error", localResponseTerminalFrame + lateError, "upstream_failure"},
		{"early error", lateError + localResponseTerminalFrame, "upstream_failure"},
		{"terminal labeled as delta", strings.Replace(localResponseTerminalFrame, "event: response.completed", "event: response.output_text.delta", 1), "invalid_terminal_sequence"},
		{"delta after terminal", localResponseTerminalFrame + localResponseDeltaFrame, "invalid_terminal_sequence"},
		{"duplicate terminal", localResponseTerminalFrame + localResponseTerminalFrame, "invalid_terminal_sequence"},
		{"mismatched response status", strings.Replace(localResponseTerminalFrame, `"status":"completed"`, `"status":"failed"`, 1), "invalid_terminal_response"},
		{"mismatched envelope type", strings.Replace(localResponseTerminalFrame, `"type":"response.completed"`, `"type":"response.failed"`, 1), "invalid_terminal_sequence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, h, mock := localStorageTestRouter(t)
			r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
				c.Header("Content-Type", "text/event-stream")
				_, _ = c.Writer.WriteString(tc.frames)
			}))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hi","stream":true}`)))
			require.Contains(t, w.Body.String(), tc.want)
			require.NotContains(t, w.Body.String(), "response.completed")
			require.NotContains(t, w.Body.String(), "[DONE]")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestLocalStoredResponseStreamHTTPErrorAndStoreFalsePreserved(t *testing.T) {
	t.Run("HTTP error", func(t *testing.T) {
		r, h, mock := localStorageTestRouter(t)
		body := bytes.Repeat([]byte("x"), maxResponseSSEFrameBytes+1)
		r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
			c.Data(http.StatusBadRequest, "application/json", body)
		}))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hi","stream":true}`)))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.True(t, bytes.Equal(body, w.Body.Bytes()))
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("store false", func(t *testing.T) {
		r, h, mock := localStorageTestRouter(t)
		r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			_, err := c.Writer.WriteString(localResponseTerminalFrame)
			require.NoError(t, err)
		}))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hi","stream":true,"store":false}`)))
		require.Equal(t, localResponseTerminalFrame, w.Body.String())
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

// Both store modes must append the conversation atomically. A conflict must
// roll back an otherwise storable response and suppress the terminal event.
func TestLocalStreamingConversationAtomicAppend(t *testing.T) {
	const convID = "conv_local_stream"
	const prior = `{"id":"conv_local_stream","object":"conversation","created_at":1,"metadata":{},"items":[{"id":"msg_local_old","type":"message","role":"user","content":"history"}]}`
	const result = `{"id":"resp_stream_conv","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`
	terminal := "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":2,\"response\":" + result + "}\n\n"
	for _, tc := range []struct {
		name            string
		store, conflict bool
	}{
		{"default storage", true, false},
		{"store false", false, false},
		{"concurrent change rolls back response", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, h, mock := localStorageTestRouter(t)
			created := time.Now().UTC()
			rows := func(meta string) *sqlmock.Rows {
				return sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"}).AddRow(convID, "conversation", []byte(meta), []byte{}, created, nil)
			}
			query := "SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects"
			mock.ExpectQuery(query).WithArgs(int64(7), int64(10), "conversation", convID, int64(0)).WillReturnRows(rows(prior))
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).WillReturnResult(sqlmock.NewResult(0, 0))
			if tc.store {
				mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), "resp_stream_conv", int64(10), "response").WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
				mock.ExpectExec("INSERT INTO local_openai_objects").WithArgs("resp_stream_conv", int64(7), int64(10), "response", result, []byte{}, sqlmock.AnyArg(), localResponseExpiryMatcher{}, int64(0)).WillReturnResult(sqlmock.NewResult(1, 1))
			}
			latest := prior
			if tc.conflict {
				latest = strings.Replace(prior, "history", "changed", 1)
			}
			mock.ExpectQuery(query).WithArgs(int64(7), int64(10), "conversation", convID, int64(0)).WillReturnRows(rows(latest))
			if tc.conflict {
				mock.ExpectRollback()
			} else {
				mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), convID, int64(10), "conversation").WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
				mock.ExpectExec("INSERT INTO local_openai_objects").WithArgs(convID, int64(7), int64(10), "conversation", localConversationAppendMatcher{}, []byte{}, created, nil, int64(0)).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			}
			w := httptest.NewRecorder()
			r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
				body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				require.NotContains(t, string(body), `"conversation"`)
				require.Contains(t, string(body), `"content":"history"`)
				require.Contains(t, string(body), `"content":"new turn"`)
				c.Header("Content-Type", "text/event-stream")
				_, err = c.Writer.WriteString(localResponseDeltaFrame + terminal + localResponseDoneFrame)
				require.NoError(t, err)
				require.Equal(t, localResponseDeltaFrame, w.Body.String())
			}))
			body := `{"model":"gpt-test","conversation":"conv_local_stream","input":"new turn","stream":true}`
			if !tc.store {
				body = strings.Replace(body, `"stream":true`, `"stream":true,"store":false`, 1)
			}
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)))
			if tc.conflict {
				require.Contains(t, w.Body.String(), `"code":"conversation_conflict"`)
				require.NotContains(t, w.Body.String(), "response.completed")
				require.NotContains(t, w.Body.String(), "[DONE]")
			} else {
				require.Equal(t, localResponseDeltaFrame+terminal+localResponseDoneFrame, w.Body.String())
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

type localConversationAppendMatcher struct{}

func (localConversationAppendMatcher) Match(v driver.Value) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	var rec conversationRecord
	if json.Unmarshal([]byte(s), &rec) != nil || len(rec.Items) != 3 {
		return false
	}
	var items []struct {
		ID, Role string
		Content  json.RawMessage
	}
	for _, raw := range rec.Items {
		var item struct {
			ID, Role string
			Content  json.RawMessage
		}
		if json.Unmarshal(raw, &item) != nil {
			return false
		}
		items = append(items, item)
	}
	return items[0].ID == "msg_local_old" && items[0].Role == "user" && string(items[0].Content) == `"history"` &&
		strings.HasPrefix(items[1].ID, "msg_local_") && items[1].Role == "user" && string(items[1].Content) == `"new turn"` &&
		strings.HasPrefix(items[2].ID, "msg_local_") && items[2].Role == "assistant" && strings.Contains(string(items[2].Content), "answer") &&
		items[0].ID != items[1].ID && items[1].ID != items[2].ID
}

func TestLocalConversationCustomToolsAndRefusals(t *testing.T) {
	items := []json.RawMessage{
		json.RawMessage(`{"type":"custom_tool_call","call_id":"call_1","name":"lookup","input":"query"}`),
		json.RawMessage(`{"type":"custom_tool_call_output","call_id":"call_1","output":[{"type":"input_text","text":"result"},{"type":"input_file","file_id":"file_local_abc"}]}`),
		json.RawMessage(`{"type":"function_call_output","call_id":"call_2","output":""}`),
		json.RawMessage(`{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I cannot assist"}]}`),
	}
	stored, err := prepareLocalItems(items)
	require.NoError(t, err)
	replay, err := localMessageHistory(stored)
	require.NoError(t, err)
	for i, raw := range items {
		require.JSONEq(t, string(raw), string(replay[i]))
	}
	for _, raw := range []string{
		`{"type":"custom_tool_call","call_id":"c","name":"tool","input":null}`,
		`{"type":"function_call_output","call_id":"c","output":null}`,
		`{"type":"custom_tool_call_output","call_id":"c","output":[{"type":"input_image"}]}`,
		`{"type":"function_call_output","call_id":"c","output":[{"type":"unknown"}]}`,
		`{"type":"message","role":"user","content":[{"type":"refusal","refusal":"bad"}]}`,
	} {
		_, err := prepareLocalItems([]json.RawMessage{json.RawMessage(raw)})
		require.ErrorIs(t, err, localopenai.ErrInvalid, raw)
	}
}

func TestLocalToolOutputFileReferences(t *testing.T) {
	for _, typ := range []string{"function_call_output", "custom_tool_call_output"} {
		for _, owned := range []bool{true, false} {
			t.Run(typ+map[bool]string{true: "/owned", false: "/unowned"}[owned], func(t *testing.T) {
				r, h, mock := localStorageTestRouter(t)
				rows := sqlmock.NewRows([]string{"id", "kind", "metadata", "content", "created_at", "expires_at"})
				if owned {
					rows.AddRow("file_local_abc", "file", []byte(`{"filename":"result.txt"}`), []byte("hello"), time.Now(), nil)
				}
				mock.ExpectQuery("SELECT id, kind, metadata, content, created_at, expires_at FROM local_openai_objects").WithArgs(int64(7), int64(10), "file", "file_local_abc", int64(0)).WillReturnRows(rows)
				called := false
				r.POST("/v1/responses", h.ResolveFileReferences(1<<20, func(c *gin.Context) {
					called = true
					body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
					require.NoError(t, err)
					require.Contains(t, string(body), `"file_data":"data:text/plain;base64,aGVsbG8="`)
					require.NotContains(t, string(body), "file_local_abc")
					c.Status(http.StatusOK)
				}))
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":[{"type":"`+typ+`","call_id":"c","output":[{"type":"input_file","file_id":"file_local_abc"}]}]}`)))
				require.Equal(t, owned, called)
				if owned {
					require.Equal(t, 200, w.Code)
				} else {
					require.Equal(t, 404, w.Code)
				}
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}
}

func TestLocalResponsesRejectAmbiguousInputBeforeDispatch(t *testing.T) {
	for _, raw := range []string{`{"store":`, `{"Store":false}`, `{"Stream":true}`, `{"Conversation":"other"}`, `{"input":[{"x":0,"X":1}]}`} {
		r, h, mock := localStorageTestRouter(t)
		r.POST("/v1/responses", h.WrapResponses(func(*gin.Context) { t.Fatal("invalid request dispatched") }))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw)))
		require.Equal(t, http.StatusBadRequest, w.Code, raw)
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestLocalResponsesRejectAmbiguousUnaryBeforeStorage(t *testing.T) {
	r, h, mock := localStorageTestRouter(t)
	r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
		c.Data(http.StatusOK, "application/json", []byte(`{"id":"one","ID":"two","object":"response","status":"completed","output":[]}`))
	}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt","input":"hello"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.NotContains(t, w.Body.String(), "completed")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStoredStreamRejectsUnexpectedSuccessMedia(t *testing.T) {
	for _, media := range []string{"application/json", "text/event-stream-extra", "application/json; x=text/event-stream"} {
		r, h, mock := localStorageTestRouter(t)
		r.POST("/v1/responses", h.WrapResponses(func(c *gin.Context) {
			c.Header("Content-Type", media)
			_, _ = c.Writer.WriteString(localStoredResponse)
		}))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt","input":"hi","stream":true}`)))
		require.Equal(t, http.StatusBadGateway, w.Code)
		require.NotContains(t, w.Body.String(), "resp_storage")
		require.NoError(t, mock.ExpectationsWereMet())
	}
}
