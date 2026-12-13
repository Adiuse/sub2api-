//go:build unit

package service

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatGPTWebResponsesTextContract(t *testing.T) {
	parsed, err := parseChatGPTWebResponses([]byte(`{"model":"gpt-test","instructions":"rule","input":[{"role":"user","content":[{"type":"input_text","text":"question"}]},{"role":"assistant","content":"history"}],"store":false,"stream":true}`))
	require.NoError(t, err)
	require.True(t, parsed.stream)
	require.NoError(t, ValidateChatGPTWebResponses([]byte(`{"model":"gpt-test","input":"q","tools":[],"tool_choice":"none","temperature":1,"top_p":1,"text":{"format":{"type":"text"}}}`)))
	require.Equal(t, []chatgptweb.Message{{Role: "developer", Content: "rule"}, {Role: "user", Content: "question"}, {Role: "assistant", Content: "history"}}, parsed.messages)
	for _, suffix := range []string{`"tools":[{"type":"web_search"}]`, `"temperature":0.2`, `"previous_response_id":"resp_1"`, `"background":true`, `"text":{"format":{"type":"json_schema","name":"bad","schema":{"$ref":"https://example.test/s"}}}`, `"stream":"true"`} {
		require.Error(t, ValidateChatGPTWebResponses([]byte(`{"model":"gpt-test","input":"q",`+suffix+`}`)), suffix)
	}
	for _, input := range []string{`[{"type":"function_call_output","call_id":"c","output":"x"}]`, `[{"role":"assistant","content":"text","tool_calls":[]}]`, `[{"role":"user","content":[{"type":"input_image","image_url":"https://example.test/img.png"}]}]`, `null`} {
		require.Error(t, ValidateChatGPTWebResponses([]byte(`{"model":"gpt-test","input":`+input+`}`)), input)
	}
}

func TestChatGPTWebResponsesUnaryAndStreaming(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "unary", true: "stream"}[stream], func(t *testing.T) {
			svc, upstream, _, oauthService, account := newChatGPTWebRefreshTestService()
			defer oauthService.Stop()
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			body := `{"model":"gpt-5.6","input":"hello","stream":` + map[bool]string{true: "true", false: "false"}[stream] + `}`
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			result, err := svc.ForwardChatGPTWebResponses(c.Request.Context(), c, account, []byte(body), "client-model")
			require.NoError(t, err)
			require.Equal(t, 1, upstream.calls)
			require.Equal(t, "true", w.Header().Get("X-Sub2API-Usage-Estimated"))
			require.Equal(t, "client-model", result.Model)
			require.True(t, strings.HasPrefix(result.ResponseID, "resp_"))
			require.Positive(t, result.Usage.InputTokens)
			var response map[string]any
			if stream {
				frames := strings.Split(strings.TrimSpace(w.Body.String()), "\n\n")
				want := []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done", "response.completed"}
				require.Len(t, frames, len(want))
				for i, frame := range frames {
					lines := strings.SplitN(frame, "\n", 2)
					require.Equal(t, "event: "+want[i], lines[0])
					var envelope map[string]any
					require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &envelope))
					require.Equal(t, float64(i), envelope["sequence_number"])
					if i == len(want)-1 {
						response = envelope["response"].(map[string]any)
					}
				}
			} else {
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			}
			require.Equal(t, result.ResponseID, response["id"])
			require.Equal(t, "completed", response["status"])
			require.Nil(t, response["usage"])
			require.NotEmpty(t, response["sub2api_usage_estimate"])
			require.Equal(t, "response", response["object"])
			require.Equal(t, "client-model", response["model"])
			item := response["output"].([]any)[0].(map[string]any)
			require.Equal(t, "ok", item["content"].([]any)[0].(map[string]any)["text"])
		})
	}
}

func TestChatGPTWebResponsesPartialDoesNotReplayOrComplete(t *testing.T) {
	svc, upstream, _, oauthService, account := newChatGPTWebRefreshTestService()
	defer oauthService.Stop()
	upstream.responseBody = "data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"partial\"]}}}\n\n"
	body := []byte(`{"model":"gpt-5.6","input":"hi","stream":true}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
	result, err := svc.ForwardChatGPTWebResponses(c.Request.Context(), c, account, body, "")
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.NotNil(t, result)
	var failover *UpstreamFailoverError
	require.False(t, errors.As(err, &failover))
	require.Contains(t, w.Body.String(), "response.output_text.delta")
	require.NotContains(t, w.Body.String(), "response.completed")
	require.Equal(t, 1, upstream.calls)
}

func TestChatGPTWebResponsesAttachmentContract(t *testing.T) {
	valid := []byte(`{"model":"model","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_file","filename":"note.txt","file_data":"data:text/plain;base64,aGVsbG8="}]}]}`)
	parsed, err := parseChatGPTWebResponses(valid)
	require.NoError(t, err)
	require.Len(t, parsed.messages, 1)
	require.Len(t, parsed.messages[0].Attachments, 1)
	require.Equal(t, "hello", string(parsed.messages[0].Attachments[0].Data))
	for _, invalid := range []string{
		`{"model":"model","input":[{"role":"user","content":[{"type":"input_file","file_id":"file_external"}]}]}`,
		`{"model":"model","input":[{"role":"user","content":[{"type":"input_file","file_data":"data:text/plain;base64,aGVsbG8="}]},{"role":"user","content":"next"}]}`,
		`{"model":"model","input":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"aA==","format":"wav"}}]}]}`,
	} {
		require.Error(t, ValidateChatGPTWebResponses([]byte(invalid)), invalid)
	}
}
