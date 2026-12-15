package handler

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const localLongContextHeader = "X-Sub2API-Long-Context"
const localLongTextThreshold = 64 << 10

// Explicit opt-in only: long user text becomes an inline text file, while
// other roles, short instructions and structured content are left unchanged.
// This changes representation, not the model's actual context window.
func localLongAttachment(c *gin.Context, body []byte, maxBodySize int64) ([]byte, error) {
	mode := strings.TrimSpace(c.GetHeader(localLongContextHeader))
	if mode == "" {
		return body, nil
	}
	if mode != "attachment" {
		return nil, localopenai.ErrInvalid
	}
	var req map[string]json.RawMessage
	if json.Unmarshal(body, &req) != nil || req == nil {
		return nil, localopenai.ErrInvalid
	}
	chat := strings.HasSuffix(c.FullPath(), "/chat/completions")
	field, textType := "input", "input_text"
	if chat {
		field, textType = "messages", "text"
	}
	// The conversation middleware has already validated/reconstructed history.
	// Never silently change storage semantics of an existing local conversation.
	var rawInput string
	if !chat && json.Unmarshal(req[field], &rawInput) == nil && rawInput != "" {
		raw, err := json.Marshal([]any{map[string]any{"role": "user", "content": rawInput}})
		if err != nil {
			return nil, err
		}
		req[field] = raw
	}
	var items []json.RawMessage
	if json.Unmarshal(req[field], &items) != nil || len(items) == 0 {
		return nil, localopenai.ErrInvalid
	}
	total, index := 0, 0
	convert := func(raw json.RawMessage) ([]json.RawMessage, bool, error) {
		var text string
		if json.Unmarshal(raw, &text) != nil || len(text) < localLongTextThreshold {
			return nil, false, nil
		}
		if !utf8.ValidString(text) || len(text) > localopenai.MaxFileBytes-total {
			return nil, false, localopenai.ErrLimit
		}
		total += len(text)
		if int64(len(body))+int64(base64.StdEncoding.EncodedLen(total)) > maxBodySize {
			return nil, false, localopenai.ErrLimit
		}
		if err := httputil.ReserveRequestBodyMemory(c.Request.Context(), int64(len(text))*5); err != nil {
			return nil, false, localopenai.ErrLimit
		}
		index++
		// Keep the original text byte-for-byte in the file. Use a stable name
		// and a user-role explanatory part describing the representation.
		data := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(text))
		file := map[string]any{"filename": "user-input.txt", "file_data": data}
		var attachment any
		if chat {
			attachment = map[string]any{"type": "file", "file": file}
		} else {
			file["type"] = "input_file"
			attachment = file
		}
		note, err := json.Marshal(map[string]any{"type": textType, "text": "The following attached text is the original user input."})
		if err != nil {
			return nil, false, err
		}
		part, err := json.Marshal(attachment)
		if err != nil {
			return nil, false, err
		}
		return []json.RawMessage{note, part}, true, nil
	}
	finalOnly := strings.EqualFold(strings.TrimSpace(c.GetHeader("X-ChatGPT-Web-Transport")), "true")
	if key, ok := middleware2.GetAPIKeyFromContext(c); ok && key != nil && key.Group != nil {
		finalOnly = finalOnly || key.Group.Platform == service.PlatformAnthropic || key.Group.Platform == service.PlatformGemini
	}
	for i, raw := range items {
		if finalOnly && i != len(items)-1 {
			continue
		}
		var item map[string]json.RawMessage
		if json.Unmarshal(raw, &item) != nil || item == nil {
			continue
		}
		var role string
		_ = json.Unmarshal(item["role"], &role)
		if role != "user" {
			continue
		}
		parts, changed, err := convert(item["content"])
		if err != nil {
			return nil, err
		}
		if !changed {
			var original []json.RawMessage
			if json.Unmarshal(item["content"], &original) != nil {
				continue
			}
			parts = make([]json.RawMessage, 0, len(original))
			for _, p := range original {
				var obj map[string]json.RawMessage
				var typ string
				if json.Unmarshal(p, &obj) == nil {
					_ = json.Unmarshal(obj["type"], &typ)
				}
				if typ == textType {
					replacement, converted, e := convert(obj["text"])
					if e != nil {
						return nil, e
					}
					if converted {
						parts = append(parts, replacement...)
						changed = true
						continue
					}
				}
				parts = append(parts, p)
			}
		}
		if changed {
			item["content"], err = json.Marshal(parts)
			if err != nil {
				return nil, err
			}
			items[i], err = json.Marshal(item)
			if err != nil {
				return nil, err
			}
		}
	}
	if index == 0 {
		return body, nil
	}
	var err error
	req[field], err = json.Marshal(items)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if int64(len(encoded)) > maxBodySize {
		return nil, localopenai.ErrLimit
	}
	return encoded, nil
}
