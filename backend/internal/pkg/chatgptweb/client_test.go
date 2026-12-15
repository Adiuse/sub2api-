package chatgptweb

import (
	"errors"
	"strings"
	"testing"
)

func TestParseLimitedSSEEnforcesTotalResponseLimit(t *testing.T) {
	valid := "data: [DONE]\n\n"
	if err := parseLimitedSSE(strings.NewReader(valid), func(Event) error { return nil }); err != nil {
		t.Fatalf("valid small stream rejected: %v", err)
	}
	oversized := strings.Repeat(":\n", maxStreamResponseBytes/2+1)
	if err := parseLimitedSSE(strings.NewReader(oversized), func(Event) error { return nil }); !errors.Is(err, errStreamResponseTooLarge) {
		t.Fatalf("oversized stream was not rejected: %v", err)
	}
}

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

func TestParseSSERequiresExplicitTerminalAndRejectsErrors(t *testing.T) {
	const text = "data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"partial\"]}}}\n\n"
	for _, tt := range []struct {
		name, suffix string
		ok           bool
	}{
		{"null payload", "data: null\n\ndata: [DONE]\n\n", false},
		{"duplicate error", "data: {\"error\":{},\"error\":null}\n\ndata: [DONE]\n\n", false},
		{"truncated", "", false},
		{"error event", "event: error\ndata: {\"message\":\"private upstream detail\"}\n\ndata: [DONE]\n\n", false},
		{"error envelope", "data: {\"error\":{\"message\":\"private upstream detail\"}}\n\ndata: [DONE]\n\n", false},
		{"error type", "data: {\"type\":\"error\"}\n\n", false},
		{"no data error", "event: error\n\n", false},
		{"terminal", "data: [DONE]", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var ended bool
			var out strings.Builder
			err := parseSSE(strings.NewReader(text+tt.suffix), func(e Event) error {
				ended = ended || e.Done
				_, _ = out.WriteString(e.Text)
				return nil
			})
			if (err == nil) != tt.ok || ended != tt.ok || out.String() != "partial" {
				t.Fatalf("error=%v, terminal=%t, text=%q", err, ended, out.String())
			}
			if err != nil && strings.Contains(err.Error(), "private upstream detail") {
				t.Fatal("upstream error detail leaked")
			}
		})
	}
}

func TestWebModelCatalogLimitAndAmbiguity(t *testing.T) {
	const raw = `{"models":[{"slug":"fixture"}]}`
	exact := raw + strings.Repeat(" ", (4<<20)-len(raw))
	if models, err := parseModels([]byte(exact)); err != nil || len(models) != 1 {
		t.Fatal("catalog at limit rejected")
	}
	for _, body := range []string{exact + " ", `{"models":[],"models":[{"slug":"fixture"}]}`} {
		if _, err := parseModels([]byte(body)); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}

func TestWebUpstreamErrorPreservesStatusWithoutDiagnostics(t *testing.T) {
	err := upstreamError(401, []byte(`{"error":{"message":"private prompt"}}`))
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || upstream.StatusCode != 401 || upstream.Message != "" || strings.Contains(err.Error(), "private") {
		t.Fatal("provider details leaked or status lost")
	}
}

func TestBrowserBridgeAppliesCumulativeStreamLimit(t *testing.T) {
	block := ":" + strings.Repeat("a", 65534) + "\n"
	stream := strings.Repeat(block, maxStreamResponseBytes/len(block)) + "data: [DONE]\n\n"
	done := false
	err := ParseStream(strings.NewReader(stream), func(e Event) error {
		done = e.Done
		return nil
	})
	if !errors.Is(err, errStreamResponseTooLarge) || done {
		t.Fatal("oversized stream produced success")
	}
}
