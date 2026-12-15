package service

import (
	"context"
	"testing"
)

func TestBrowserAgentBindingSnapshotIsAccountScoped(t *testing.T) {
	ctx := withBrowserAgentBinding(context.Background(), 42)
	if got, ok := browserAgentBindingFromContext(ctx); !ok || got != 42 {
		t.Fatalf("binding snapshot not preserved: account=%d ok=%t", got, ok)
	}
	if _, ok := browserAgentBindingFromContext(context.Background()); ok {
		t.Fatal("unbound request unexpectedly has a Browser Agent binding snapshot")
	}
	if _, ok := browserAgentBindingFromContext(withBrowserAgentBinding(context.Background(), 0)); ok {
		t.Fatal("invalid account ID accepted as a binding snapshot")
	}
}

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
		`null`, `[]`, `"input"`, `{"response_format":{"type":"text","type":"json_object"}}`,
		`{"audio":{}}`, `{"video":{}}`, `{"modalities":["image"]}`, `{"role":"tool"}`,
	} {
		if agentTextOnly([]byte(raw)) {
			t.Fatal("unsupported content accepted")
		}
	}
}
