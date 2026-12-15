package chatgptweb

import (
	"testing"
)

func TestBuildConversationPayloadForBrowserAgent(t *testing.T) {
	payload, err := BuildConversationPayload("gpt-4o", []Message{
		{Role: "user", Content: "hello"},
	}, "UTC", 0)
	if err != nil {
		t.Fatalf("BuildConversationPayload: %v", err)
	}
	if payload["model"] != "gpt-4o" || payload["action"] != "next" || payload["history_and_training_disabled"] != true {
		t.Fatalf("unexpected Browser Agent conversation payload: %#v", payload)
	}
}

func TestBuildConversationPayloadRequiresMessagesAndModel(t *testing.T) {
	if _, err := BuildConversationPayload("", []Message{{Role: "user", Content: "hello"}}, "UTC", 0); err == nil {
		t.Fatal("empty model was accepted")
	}
	if _, err := BuildConversationPayload("gpt-4o", nil, "UTC", 0); err == nil {
		t.Fatal("empty messages were accepted")
	}
}
