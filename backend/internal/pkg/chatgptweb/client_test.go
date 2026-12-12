package chatgptweb

import (
	"strings"
	"testing"
)

func TestParseModelsFiltersUnavailableAndDeduplicates(t *testing.T) {
	body := []byte("{\"models\":[{\"slug\":\"gpt-5.6\",\"title\":\"GPT 5.6\"},{\"slug\":\"gpt-5.6\",\"title\":\"duplicate\"},{\"slug\":\"hidden-model\",\"enabled\":false},{\"slug\":\"internal-model\",\"internal\":true}]}")
	models, err := parseModels(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "gpt-5.6" || models[0].Name != "GPT 5.6" {
		t.Fatalf("unexpected model catalog: %#v", models)
	}
}

func TestParseSSEReconstructsAssistantDelta(t *testing.T) {
	input := strings.Join([]string{
		"event: delta",
		"data: {\"p\":\"\",\"o\":\"add\",\"v\":{\"conversation_id\":\"conv-1\",\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"content_type\":\"text\",\"parts\":[\"Hello\"]},\"metadata\":{\"model_slug\":\"gpt-5.6\"}}}}",
		"",
		"event: delta",
		"data: {\"p\":\"/message/content/parts/0\",\"o\":\"append\",\"v\":\" world\"}",
		"",
		"data: [DONE]",
		"",
	}, "\n")
	var output strings.Builder
	var final Event
	err := parseSSE(strings.NewReader(input), func(event Event) error {
		_, _ = output.WriteString(event.Text)
		if event.Done {
			final = event
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != "Hello world" {
		t.Fatalf("unexpected output %q", got)
	}
	if !final.Done || final.ConversationID != "conv-1" || final.MessageID != "msg-1" || final.Model != "gpt-5.6" {
		t.Fatalf("unexpected terminal metadata: %#v", final)
	}
}

func TestParseSSERejectsRewrittenPartialSnapshot(t *testing.T) {
	input := strings.Join([]string{
		"data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"first\"]}}}",
		"",
		"data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"changed\"]}}}",
		"",
	}, "\n")
	err := parseSSE(strings.NewReader(input), func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "replaced assistant text") {
		t.Fatalf("expected snapshot replacement error, got %v", err)
	}
}

func TestParseModelsRejectsMalformedJSON(t *testing.T) {
	_, err := parseModels([]byte("{"))
	if err == nil {
		t.Fatal("expected malformed catalog error")
	}
}
