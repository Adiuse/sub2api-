//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/stretchr/testify/require"
)

func TestLocalBatchDispatchUsesOrdinaryRouteWithoutCredentials(t *testing.T) {
	claim := localopenai.BatchClaim{Owner: localopenai.Owner{KeyID: 1, GroupID: 2}, Endpoint: "/v1/responses", ClientIP: "192.0.2.1", Deadline: time.Now().Add(time.Minute), Body: json.RawMessage(`{"model":"gpt","input":"hello"}`)}
	calls := 0
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "POST", r.Method)
		require.Equal(t, claim.Endpoint, r.URL.Path)
		require.Equal(t, "192.0.2.1:0", r.RemoteAddr)
		require.Empty(t, r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("X-Forwarded-For"))
		w.Header().Set("X-Client-Request-ID", "req-1")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"response","object":"response","status":"completed","output":[]}`))
	})
	result := dispatchLocalBatch(context.Background(), router, claim)
	require.Equal(t, 1, calls)
	require.Equal(t, 200, result.Status)
	require.Equal(t, "req-1", result.RequestID)
	require.Empty(t, result.ErrorCode)
	claim.Endpoint = "/admin"
	require.Equal(t, "invalid_dispatch", dispatchLocalBatch(context.Background(), router, claim).ErrorCode)
	require.Equal(t, 1, calls)
}
func TestLocalBatchResponseValidationRejectsFalseSuccess(t *testing.T) {
	validResponses := []byte(`{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message"}]}`)
	validChat := []byte(`{"id":"chatcmpl_1","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	require.True(t, validLocalBatchResponse("/v1/responses", http.StatusOK, validResponses))
	require.True(t, validLocalBatchResponse("/v1/chat/completions", http.StatusOK, validChat))
	require.True(t, validLocalBatchResponse("/v1/responses", http.StatusBadRequest, []byte(`{"error":{"message":"bad request"}}`)))

	for _, body := range [][]byte{
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`"ok"`),
		[]byte(`{}`),
		[]byte(`{"id":"resp_1","object":"chat.completion"}`),
		[]byte(`{"id":"one","ID":"two","object":"response"}`),
	} {
		require.False(t, validLocalBatchResponse("/v1/responses", http.StatusOK, body), string(body))
	}
}

func TestLocalBatchDispatchBoundedAndInterrupted(t *testing.T) {
	claim := localopenai.BatchClaim{Owner: localopenai.Owner{KeyID: 1, GroupID: 2}, Endpoint: "/v1/responses", ClientIP: "192.0.2.1", Deadline: time.Now().Add(time.Minute), Body: json.RawMessage(`{"model":"gpt"}`)}
	result := dispatchLocalBatch(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", localopenai.MaxBatchResultBytes+1)))
	}), claim)
	require.Equal(t, "batch_output_limit", result.ErrorCode)
	result = dispatchLocalBatch(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("upstream interrupted") }), claim)
	require.Equal(t, "interrupted", result.ErrorCode)
}

func TestLocalBatchRejectsNonterminalAndMalformedResults(t *testing.T) {
	for _, raw := range []string{
		`{"id":"r","object":"response"}`,
		`{"id":"r","object":"response","status":"failed","output":[]}`,
		`{"id":"r","object":"response","status":"incomplete","output":[]}`,
		`{"id":"r","object":"response","status":"completed","output":[null]}`,
		`{"id":"r","object":"response","status":"completed","output":[],"error":{"message":"failed"}}`,
	} {
		require.False(t, validLocalBatchResponse("/v1/responses", 200, []byte(raw)))
	}
	for _, choices := range []string{`[]`, `null`, `[{}]`, `[{"message":{"role":"assistant"},"finish_reason":null}]`} {
		require.False(t, validLocalBatchResponse("/v1/chat/completions", 200, []byte(`{"id":"c","object":"chat.completion","choices":`+choices+`}`)))
	}
	require.False(t, validLocalBatchResponse("/v1/responses", 500, []byte(`{}`)))
	require.False(t, validLocalBatchResponse("/v1/responses", 302, []byte(`{"error":{}}`)))
}
