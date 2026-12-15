package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Reject unsupported content before local compatibility conversion, file resolution
// or billing. Only bound accounts are subject to the Agent V1 contract.
func (s *OpenAIGatewayService) checkAgentContent(ctx context.Context, c *gin.Context, account *Account, body []byte) error {
	if s == nil || s.browserAgentService == nil || account == nil {
		return nil
	}
	bound, err := s.browserAgentService.HasBinding(ctx, account.ID)
	if err != nil {
		writeChatGPTWebClientError(c, http.StatusServiceUnavailable, "Browser Agent binding unavailable")
		return err
	}
	if bound && !agentTextOnly(body) {
		const message = "Browser Agent v1 accepts text only. Files, images, audio, video and tools are unsupported."
		writeChatGPTWebClientError(c, http.StatusBadRequest, message)
		return errors.New(strings.TrimSuffix(message, "."))
	}
	return nil
}

func agentTextOnly(body []byte) bool {
	// Walk tokens so duplicate JSON fields cannot hide an unsupported part.
	d := json.NewDecoder(bytes.NewReader(body))
	nodes := 0
	var walk func(int) bool
	walk = func(depth int) bool {
		nodes++
		if depth > 64 || nodes > 100000 {
			return false
		}
		token, err := d.Token()
		if err != nil {
			return false
		}
		switch token {
		case json.Delim('['):
			for d.More() {
				if !walk(depth + 1) {
					return false
				}
			}
		case json.Delim('{'):
			seen := make(map[string]bool)
			for d.More() {
				field, err := d.Token()
				key, ok := field.(string)
				if err != nil || !ok {
					return false
				}
				key = strings.ToLower(key)
				if seen[key] {
					return false
				}
				seen[key] = true
				switch key {
				case "tools", "functions", "tool_calls", "attachments":
					var entries []json.RawMessage
					if d.Decode(&entries) != nil || len(entries) != 0 {
						return false
					}
				case "response_format", "text":
					// Schema metadata is validated by the compatibility parser.
					var raw json.RawMessage
					if d.Decode(&raw) != nil {
						return false
					}
				case "function_call", "tool_choice", "tool_call_id", "parallel_tool_calls", "file", "files", "file_id", "file_data", "image_url", "image", "images", "audio", "video", "input_audio", "modalities":
					return false
				case "type", "role":
					value, err := d.Token()
					if err != nil {
						return false
					}
					if strings.EqualFold(key, "role") {
						switch value {
						case "system", "developer", "user", "assistant":
						default:
							return false
						}
					} else {
						switch value {
						case "text", "message", "input_text", "output_text", "json_object", "json_schema":
						default:
							return false
						}
					}
				default:
					if !walk(depth + 1) {
						return false
					}
				}
			}
		default:
			return true
		}
		_, err = d.Token()
		return err == nil
	}
	return json.Valid(body) && walk(0)
}
