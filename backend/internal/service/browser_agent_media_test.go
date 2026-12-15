package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
)

func TestBrowserMediaChatAndResponses(t *testing.T) {
	for _, raw := range []string{
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","filename":"a.txt","file_data":"data:text/plain;base64,QQ=="}]}]}`,
	} {
		if agentTextOnly([]byte(raw)) || !agentContentAllowed([]byte(raw), true) {
			t.Fatal("media capability not separated from v1")
		}
	}
	for _, raw := range []string{`{"tools":[{}]}`, `{"file_id":"untrusted"}`, `{"type":"input_audio"}`} {
		if agentContentAllowed([]byte(raw), true) {
			t.Fatal("unsupported operation entered media path")
		}
	}
	msg := chatgptweb.Message{Role: "user", Content: "read", Attachments: []chatgptweb.Attachment{
		{Name: "test.txt", MIMEType: "text/plain", Data: []byte("hello")},
	}}
	t.Setenv("BROWSER_AGENT_MEDIA_V2", "true")
	op, body, err := browserTurn(t.Context(), "gpt-test", []chatgptweb.Message{msg})
	if err != nil || op != chatgptbrowseragent.MultimodalV2 || len(body) == 0 {
		t.Fatalf("attachment was not routed: %v", err)
	}
	if _, _, err := browserTurn(t.Context(), "gpt-test", []chatgptweb.Message{msg, msg}); err == nil {
		t.Fatal("history attachment accepted")
	}
	t.Setenv("BROWSER_AGENT_MEDIA_V2", "false")
	if _, _, err := browserTurn(t.Context(), "gpt-test", []chatgptweb.Message{msg}); err == nil {
		t.Fatal("disabled media silently downgraded")
	}
}
