package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
	"github.com/gin-gonic/gin"
)

// Reject unsupported content before local compatibility conversion, file resolution
// or billing. Only bound accounts are subject to the Agent V1 contract.
type browserAgentBindingContextKey struct{}

func withBrowserAgentBinding(ctx context.Context, accountID int64) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, browserAgentBindingContextKey{}, accountID)
}

func browserAgentBindingFromContext(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	accountID, ok := ctx.Value(browserAgentBindingContextKey{}).(int64)
	return accountID, ok && accountID > 0
}

func (s *OpenAIGatewayService) checkAgentContent(ctx context.Context, c *gin.Context, account *Account, body []byte) (context.Context, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	policy, pinned := browserAgentPolicy(ctx)
	if pinned && (s == nil || s.browserAgentService == nil || account == nil || account.ID != policy.AccountID) {
		writeChatGPTWebClientError(c, http.StatusServiceUnavailable, "Pinned Browser Agent unavailable")
		return ctx, false, errors.New("pinned Browser Agent unavailable")
	}
	if s == nil || s.browserAgentService == nil || account == nil {
		return ctx, false, nil
	}
	// A mandatory pin has no OAuth branch. Execute checks session availability
	// again immediately before dispatch (and after model discovery).
	if !pinned {
		bound, err := s.browserAgentService.HasBinding(ctx, account.ID)
		if err != nil {
			writeChatGPTWebClientError(c, http.StatusServiceUnavailable, "Browser Agent binding unavailable")
			return ctx, false, err
		}
		if !bound {
			return ctx, false, nil
		}
	}
	ctx = withBrowserAgentBinding(ctx, account.ID)
	if pinned {
		s.browserAgentService.mu.RLock()
		session := s.browserAgentService.sessions[account.ID]
		s.browserAgentService.mu.RUnlock()
		ctx = context.WithValue(ctx, browserAgentSessionKey{}, session)
	}
	if pinned && policy.LocalTools {
		// Chat/Responses decode the public envelope with the typed local Web
		// adapters before browserTurn validates the actual downstream payload.
		if !strictjson.Object(body) {
			writeChatGPTWebClientError(c, http.StatusBadRequest, "Invalid or ambiguous Browser Agent request")
			return ctx, true, errors.New("invalid Browser Agent request")
		}
		return ctx, true, nil
	}
	allowed := agentTextOnly(body)
	if !allowed && chatgptbrowseragent.MediaEnabled() {
		allowed = agentContentAllowed(body, true)
	}
	if !allowed {
		message := "Browser Agent v1 accepts text only. Files, images, audio, video and tools are unsupported."
		if chatgptbrowseragent.MediaEnabled() {
			message = "Browser Agent accepts text, inline PNG/JPEG and plain text attachments only."
		}
		writeChatGPTWebClientError(c, http.StatusBadRequest, message)
		return ctx, true, errors.New(strings.TrimSuffix(message, "."))
	}
	return ctx, true, nil
}

func agentTextOnly(body []byte) bool {
	return agentContentAllowed(body, false)
}

func agentContentAllowed(body []byte, media bool) bool {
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
				case "file", "file_data", "image_url":
					if !media || !walk(depth+1) {
						return false
					}
				case "function_call", "tool_choice", "tool_call_id", "parallel_tool_calls", "files", "file_id", "image", "images", "audio", "video", "input_audio", "modalities":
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
						case "image_url", "input_image", "input_file", "file":
							if !media {
								return false
							}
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
	return strictjson.Object(body) && walk(0)
}
