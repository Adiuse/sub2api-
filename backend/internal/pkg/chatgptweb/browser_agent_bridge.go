package chatgptweb

import (
	"errors"
	"io"
	"strings"
)

// BuildConversationPayload returns the bounded text-only ChatGPT Web request
// payload used by the Browser Agent transport. Attachments are intentionally
// excluded from Contract v1 until a separate upload operation is implemented.
func BuildConversationPayload(model string, messages []Message, timezone string, timezoneOffsetMin int) (map[string]any, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, errors.New("ChatGPT Web model is required")
	}
	if len(messages) == 0 || len(messages) > 1000 {
		return nil, errors.New("ChatGPT Web requires between 1 and 1000 messages")
	}
	for _, message := range messages {
		if len(message.Attachments) > 0 || len(message.Parts) > 0 {
			return nil, errors.New("browser agent Contract v1 supports text-only messages")
		}
	}
	return buildConversationPayloadWithTimezone(model, messages, timezone, timezoneOffsetMin), nil
}

// ParseModels exposes the same strict model catalog parser to non-HTTP
// transports, avoiding a second interpretation of upstream model records.
func ParseModels(body []byte) ([]Model, error) {
	return parseModels(body)
}

// ParseStream decodes ChatGPT Web SSE events using the same stateful decoder
// as the direct HTTP transport.
func ParseStream(reader io.Reader, emit func(Event) error) error {
	if reader == nil || emit == nil {
		return errors.New("ChatGPT Web stream reader and callback are required")
	}
	return parseLimitedSSE(reader, emit)
}
