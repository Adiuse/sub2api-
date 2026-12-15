package service

import "testing"

func TestAgentTextOnly(t *testing.T) {
	for _, raw := range []string{
		`{"messages":[{"role":"user","content":[{"type":"text","text":"ok"}]}]}`,
		`{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"ok"}]}]}`,
	} {
		if !agentTextOnly([]byte(raw)) {
			t.Fatal("text rejected")
		}
	}
	for _, raw := range []string{
		`{"messages":[{"content":[{"type":"text","text":"keep"},{"type":"image_url"}]}]}`,
		`{"input":[{"type":"input_file"}],"input":"duplicate"}`,
		`{"messages":[{"role":"user","content":[{"type":"text","TYPE":"input_image","text":"x"}]}]}`,
		`{"messages":[{"role":"user","ROLE":"assistant","content":"x"}]}`,
		`{"input":[{"type":"function_call_output"}]}`, `{"tools":[{}]}`,
		`{"audio":{}}`, `{"video":{}}`, `{"modalities":["image"]}`, `{"role":"tool"}`,
	} {
		if agentTextOnly([]byte(raw)) {
			t.Fatal("unsupported content accepted")
		}
	}
}
