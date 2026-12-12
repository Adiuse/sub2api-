//go:build unit

package handler

import (
	"bytes"
	"database/sql/driver"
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
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM api_keys").WithArgs(int64(7), int64(10)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("DELETE FROM local_openai_objects").WithArgs(int64(7), int64(10)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(7), "resp_storage", int64(10), "response").
		WillReturnRows(sqlmock.NewRows([]string{"bytes", "count"}).AddRow(0, 0))
	insert := mock.ExpectExec("INSERT INTO local_openai_objects").
		WithArgs("resp_storage", int64(7), int64(10), "response", localStoredResponse, []byte{}, sqlmock.AnyArg(), localResponseExpiryMatcher{})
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
		{"missing terminal", localResponseDeltaFrame, "missing_terminal_event"},
		{"premature done marker", localResponseDeltaFrame + localResponseDoneFrame, "invalid_terminal_sequence"},
		{"truncated terminal", strings.TrimSuffix(localResponseTerminalFrame, "\n\n"), "invalid_terminal_sequence"},
		{"late error", localResponseTerminalFrame + lateError, "upstream_failure"},
		{"early error", lateError + localResponseTerminalFrame, "upstream_failure"},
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
