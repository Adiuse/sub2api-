package localopenai

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestLocalLongContextMapReduce(t *testing.T) {
	source := []byte(strings.Repeat("متن طولانی\n", 400))
	chunks, err := splitContextText(source, 1024)
	require.NoError(t, err)
	require.Greater(t, len(chunks), 1)
	for _, c := range chunks {
		require.True(t, utf8.Valid(c))
		require.LessOrEqual(t, len(c), 1024)
	}
	require.Equal(t, source, bytes.Join(chunks, nil))
	for _, endpoint := range []string{"/v1/responses", "/v1/chat/completions"} {
		req := LongContextRequest{Model: "model", ChunkTask: "summarize the chunk", AggregateTask: "combine summaries", ChunkBytes: 1024, AggregateBytes: 4096}
		lines, err := buildLongContextLines(source, endpoint, req)
		require.NoError(t, err)
		require.Len(t, lines, len(chunks)+1)
		require.Equal(t, "aggregate", lines[len(lines)-1].CustomID)
		var reducer longReducer
		require.NoError(t, json.Unmarshal(lines[len(lines)-1].Body, &reducer))
		body, err := reduceContextBody(endpoint, reducer, []string{"one", "two"})
		require.NoError(t, err)
		require.Contains(t, string(body), "combine summaries")
		require.True(t, strings.Index(string(body), "one") < strings.Index(string(body), "two"))
		_, err = reduceContextBody(endpoint, reducer, []string{strings.Repeat("x", 4096)})
		require.ErrorIs(t, err, ErrLimit)
	}
}
func TestLocalLongContextRejectsIncompleteOutput(t *testing.T) {
	for _, tc := range []struct {
		endpoint, body string
		valid          bool
	}{
		{"/v1/responses", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"result"}]}]}`, true},
		{"/v1/responses", `{"status":"completed","output":[{"type":"message","status":"incomplete","content":[{"type":"output_text","text":"partial"}]}]}`, false},
		{"/v1/responses", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"partial"},{"type":"refusal"}]}]}`, false},
		{"/v1/responses", `{"status":"completed","output":[{"type":"function_call"},{"type":"message","content":[{"type":"output_text","text":"partial"}]}]}`, false},
		{"/v1/responses", `{"status":"completed","output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"result"}]}]}`, true},
		{"/v1/chat/completions", `{"choices":[{"finish_reason":"stop","message":{"content":"partial","refusal":"denied"}}]}`, false},
		{"/v1/chat/completions", `{"choices":[{"finish_reason":"stop","message":{"content":"partial","tool_calls":[{}]}}]}`, false},
		{"/v1/responses", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"partial"}]}]}`, false},
		{"/v1/chat/completions", `{"choices":[{"finish_reason":"stop","message":{"content":"result"}}]}`, true},
		{"/v1/chat/completions", `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`, false},
	} {
		text, err := chunkResultText(tc.endpoint, []byte(`{"response":{"status_code":200,"body":`+tc.body+`}}`))
		if tc.valid {
			require.NoError(t, err)
			require.Contains(t, text, "result")
		} else {
			require.Error(t, err)
		}
	}
}
