//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const webFunctionSchema = `{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"],"additionalProperties":false}`
const webFunctionEnvelope = `{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":2}}]}`

func webLocalFixture(text string) string {
	payload, _ := json.Marshal(map[string]any{"message": map[string]any{"id": "msg-1", "author": map[string]string{"role": "assistant"}, "content": map[string]any{"parts": []string{text}}}})
	return "data: " + string(payload) + "\n\ndata: [DONE]\n\n"
}

func TestChatGPTWebLocalCompatibilityContracts(t *testing.T) {
	req := `{"model":"gpt-5.6","input":"lookup","tools":[{"type":"function","name":"lookup","parameters":` + webFunctionSchema + `}],"tool_choice":{"type":"function","name":"lookup"}}`
	parsed, err := parseChatGPTWebResponses([]byte(req))
	require.NoError(t, err)
	p := parsed.compatibility
	require.True(t, p.active())
	require.Contains(t, p.prepare(parsed.messages)[0].Content, "Allowed functions")
	result, err := p.parse("gpt-5.6", webFunctionEnvelope)
	require.NoError(t, err)
	require.Equal(t, "tool_calls", result.finish)
	require.Len(t, result.calls, 1)
	require.Equal(t, `{"count":2}`, result.calls[0].Function.Arguments)
	for _, bad := range []string{
		`{"type":"message","content":"not a tool"}`,
		`{"Type":"function_call","calls":[{"name":"lookup","arguments":{"count":2}}]}`,
		`{"type":"message","TYPE":"function_call","calls":[{"name":"lookup","arguments":{"count":2}}]}`,
		`{"type":"function_call","calls":[{"Name":"lookup","arguments":{"count":2}}]}`,
		`{"type":"function_call","calls":[{"name":"other","arguments":{"count":2}}]}`,
		`{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":"2"}}]}`,
		`{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":2,"count":3}}]}`,
		`{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":2,"extra":true}}]}`,
		`{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":1e10000000}}]}`,
		`{"type":"function_call","calls":[{"name":"lookup","arguments":{"count":2.000000000000000001}}]}`,
	} {
		_, err := p.parse("gpt-5.6", bad)
		require.Error(t, err, bad)
	}

	for _, bad := range []string{
		`"tools":[{"type":"function","name":"lookup","execution":"server"}]`,
		`"tools":[{"type":"mcp","name":"lookup"}]`,
		`"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","unknown":true}}]`,
		`"tools":[{"type":"function","name":"lookup","parameters":{"$ref":"https://example.test/s"}}]`,
		`"tool_choice":"required"`,
		`"temperature":0.5`,
	} {
		require.Error(t, ValidateChatGPTWebResponses([]byte(`{"model":"gpt-5.6","input":"q",`+bad+`}`)), bad)
	}
}

func TestChatGPTWebLocalJSONAndLimits(t *testing.T) {
	parsed, err := parseChatGPTWebResponses([]byte(`{"model":"gpt-5.6","input":"json","text":{"format":{"type":"json_schema","name":"answer","schema":` + webFunctionSchema + `}}}`))
	require.NoError(t, err)
	r, err := parsed.compatibility.parse("gpt-5.6", `{"count":2}`)
	require.NoError(t, err)
	require.Equal(t, `{"count":2}`, r.text)
	for _, bad := range []string{`{"count":"2"}`, `{}`, `{"count":1,"count":2}`, `[1]`, `{"count":2} extra`} {
		_, err := parsed.compatibility.parse("gpt-5.6", bad)
		require.Error(t, err, bad)
	}
	body := []byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":"q"}],"stop":["END"],"max_tokens":5}`)
	var request chatGPTWebChatRequest
	require.NoError(t, json.Unmarshal(body, &request))
	_, p, err := parseWebLocalChat(context.Background(), body, request)
	require.NoError(t, err)
	r, err = p.parse("gpt-5.6", "hello END discarded")
	require.NoError(t, err)
	require.Equal(t, "hello ", r.text)
	r, err = p.parse("gpt-5.6", "one two three four five six seven eight")
	require.NoError(t, err)
	require.Equal(t, "length", r.finish)
	require.NotContains(t, r.text, "eight")
}

func TestChatGPTWebLocalFunctionHistory(t *testing.T) {
	body := []byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":"lookup"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"result"}]}`)
	var request chatGPTWebChatRequest
	require.NoError(t, json.Unmarshal(body, &request))
	m, _, err := parseWebLocalChat(context.Background(), body, request)
	require.NoError(t, err)
	require.Len(t, m, 3)
	require.Equal(t, "assistant", m[1].Role)
	require.Contains(t, m[1].Content, "call_1")
	require.Equal(t, "user", m[2].Role)
	require.Contains(t, m[2].Content, "result")
	for _, bad := range []string{
		strings.Replace(string(body), `"tool_call_id":"call_1"`, `"tool_call_id":"wrong"`, 1),
		strings.Replace(string(body), `"role":"user","content":"lookup"`, `"role":"user","content":[{"type":"audio","data":"x"},{"type":"text","text":"lookup"}]`, 1),
	} {
		require.NoError(t, json.Unmarshal([]byte(bad), &request))
		_, _, err := parseWebLocalChat(context.Background(), []byte(bad), request)
		require.Error(t, err)
	}
}

func TestChatGPTWebLocalFunctionEndpoints(t *testing.T) {
	for _, endpoint := range []string{"chat", "responses"} {
		for _, stream := range []bool{false, true} {
			t.Run(endpoint+map[bool]string{false: "/unary", true: "/SSE"}[stream], func(t *testing.T) {
				svc, upstream, _, oauth, account := newChatGPTWebRefreshTestService()
				defer oauth.Stop()
				upstream.responseBody = webLocalFixture(webFunctionEnvelope)
				flag := map[bool]string{false: "false", true: "true"}[stream]
				body := `{"model":"gpt-5.6","input":"q","tools":[{"type":"function","name":"lookup","parameters":` + webFunctionSchema + `}],"stream":` + flag + `}`
				if endpoint == "chat" {
					body = `{"model":"gpt-5.6","messages":[{"role":"user","content":"q"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":` + webFunctionSchema + `}}],"stream":` + flag + `}`
				}
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
				var err error
				if endpoint == "chat" {
					_, err = svc.ForwardChatGPTWeb(c.Request.Context(), c, account, []byte(body), "")
				} else {
					_, err = svc.ForwardChatGPTWebResponses(c.Request.Context(), c, account, []byte(body), "")
				}
				require.NoError(t, err)
				require.Equal(t, 1, upstream.calls)
				require.Equal(t, "local", w.Header().Get("X-Sub2API-Web-Compatibility"))
				require.Contains(t, w.Body.String(), "lookup")
				if endpoint != "chat" || !stream {
					require.Contains(t, w.Body.String(), `"usage":null`)
				}
				if endpoint == "chat" {
					require.Contains(t, w.Body.String(), "tool_calls")
					if stream {
						require.Contains(t, w.Body.String(), "data: [DONE]")
					}
				} else {
					require.Contains(t, w.Body.String(), `"type":"function_call"`)
					if stream {
						require.Contains(t, w.Body.String(), "response.function_call_arguments.done")
						require.Contains(t, w.Body.String(), "response.completed")
					}
				}
				require.NotContains(t, w.Body.String(), `"calls":[`)
			})
		}
	}
}

func TestChatGPTWebLocalInvalidOutputNoSuccessOrReplay(t *testing.T) {
	svc, upstream, _, oauth, account := newChatGPTWebRefreshTestService()
	defer oauth.Stop()
	upstream.responseBody = webLocalFixture("not JSON")
	body := []byte(`{"model":"gpt-5.6","input":"q","text":{"format":{"type":"json_object"}},"stream":true}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
	result, err := svc.ForwardChatGPTWebResponses(c.Request.Context(), c, account, body, "")
	require.Error(t, err)
	require.NotNil(t, result)
	require.Equal(t, http.StatusBadGateway, w.Code)
	require.Equal(t, 1, upstream.calls)
	require.NotContains(t, w.Body.String(), "response.completed")
	require.NotContains(t, w.Body.String(), "not JSON")
}

func TestChatGPTWebLocalTypedAndLegacyHistory(t *testing.T) {
	parsed, err := parseChatGPTWebResponses([]byte(`{"model":"gpt-5.6","input":[{"role":"user","content":"q"},{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"first"},{"type":"input_text","text":"second"}]}]}`))
	require.NoError(t, err)
	require.Contains(t, parsed.messages[2].Content, "first")
	require.Contains(t, parsed.messages[2].Content, "second")
	legacy := []byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":"q"},{"role":"assistant","content":null,"function_call":{"name":"lookup","arguments":"{}"}},{"role":"function","name":"lookup","content":"legacy result"}],"functions":[{"name":"lookup"}],"function_call":{"name":"lookup"}}`)
	var chat chatGPTWebChatRequest
	require.NoError(t, json.Unmarshal(legacy, &chat))
	msgs, compat, err := parseWebLocalChat(context.Background(), legacy, chat)
	require.NoError(t, err)
	require.True(t, compat.legacy)
	require.Contains(t, msgs[2].Content, "legacy result")
	r, err := compat.parse("gpt-5.6", `{"type":"function_call","calls":[{"name":"lookup","arguments":{}}]}`)
	require.NoError(t, err)
	require.Len(t, r.calls, 1)
}
