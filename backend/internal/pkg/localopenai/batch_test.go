package localopenai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalBatchInputValidation(t *testing.T) {
	const endpoint = "/v1/responses"
	line := func(id, body string) string {
		return `{"custom_id":"` + id + `","method":"POST","url":"/v1/responses","body":` + body + `}`
	}
	valid := line("a", `{"model":"gpt","input":"hello","store":false}`)
	lines, err := ParseBatchInput([]byte(valid+"\n"+line("b", `{"model":"gpt","input":"next"}`)), endpoint)
	require.NoError(t, err)
	require.Len(t, lines, 2)
	require.Equal(t, "b", lines[1].CustomID)
	require.JSONEq(t, `{"model":"gpt","input":"hello","store":false}`, string(lines[0].Body))
	for _, bad := range []string{
		line("a", `{"model":"gpt","Stream":true}`),
		line("a", `{"model":"gpt","stream":null}`),
		line("a", `{"model":"gpt","BACKGROUND":true}`),
		line("a", `{"model":"gpt","Previous_Response_ID":"other"}`),
		valid + "\n" + valid,
		strings.Replace(valid, "POST", "GET", 1),
		strings.Replace(valid, endpoint, "/v1/chat/completions", 1),
		strings.Replace(valid, `"body":`, `"headers":{"Authorization":"secret"},"body":`, 1),
		line("a", `{"model":"gpt","input":"hello","stream":true}`),
		line("a", `{"model":"gpt","stream":true,"stream":false}`),
		line("a", `{"model":"gpt","input":{"text":"safe","text":"hidden"}}`),
		line("a", `{"model":"gpt","messages":[{"role":"user","ROLE":"assistant","content":"x"}]}`),
		line("a", `{"model":"gpt","background":true}`),
		line("a", `{"model":"gpt","previous_response_id":"resp_other"}`),
		line("a", `{"model":"gpt","conversation":"conv_other"}`),
		line("a", `{"input":"missing model"}`),
		"not json",
	} {
		_, err = ParseBatchInput([]byte(bad), endpoint)
		require.Error(t, err, bad)
	}
}
func TestLocalBatchResultFiles(t *testing.T) {
	line, err := batchResultLine("request", BatchResult{Status: 200, RequestID: "req", Body: json.RawMessage(`{"id":"resp_1"}`)})
	require.NoError(t, err)
	require.True(t, json.Valid(line))
	require.Contains(t, string(line), `"status_code":200`)
	line, err = batchResultLine("request", BatchResult{ErrorCode: "interrupted"})
	require.NoError(t, err)
	require.Contains(t, string(line), `"response":null`)
	require.Contains(t, string(line), `"code":"interrupted"`)
}
