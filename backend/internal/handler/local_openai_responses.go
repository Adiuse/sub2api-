package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// bufferUnaryResponse delays a non-streaming response until its local
// transaction succeeds. Streaming requests are never passed to this writer.
type bufferUnaryResponse struct {
	gin.ResponseWriter
	mu       sync.Mutex
	body     bytes.Buffer
	status   int
	written  bool
	overflow bool
}

func (w *bufferUnaryResponse) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.written && code > 0 {
		w.status = code
	}
}
func (w *bufferUnaryResponse) WriteHeaderNow() { w.mu.Lock(); w.written = true; w.mu.Unlock() }
func (w *bufferUnaryResponse) Status() int     { w.mu.Lock(); defer w.mu.Unlock(); return w.status }
func (w *bufferUnaryResponse) Written() bool   { w.mu.Lock(); defer w.mu.Unlock(); return w.written }
func (w *bufferUnaryResponse) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.written {
		return -1
	}
	return w.body.Len()
}
func (w *bufferUnaryResponse) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written = true
	if w.body.Len()+len(p) > localopenai.MaxMetadataBytes {
		w.overflow = true
		return 0, localopenai.ErrLimit
	}
	return w.body.Write(p)
}
func (w *bufferUnaryResponse) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *bufferUnaryResponse) Flush()                            { w.WriteHeaderNow() }

var errConversationChanged = errors.New("conversation was changed concurrently")

func localInput(raw json.RawMessage) ([]json.RawMessage, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		msg, err := json.Marshal(map[string]string{"type": "message", "role": "user", "content": text})
		return []json.RawMessage{msg}, err
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil, localopenai.ErrInvalid
	}
	return items, nil
}

// Keep the supported item types structured. Local IDs are storage identifiers,
// not upstream item IDs; call_id must stay unchanged to pair tool output.
func localMessageHistory(items []json.RawMessage) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(items))
	for _, raw := range items {
		var item map[string]json.RawMessage
		if json.Unmarshal(raw, &item) != nil || item == nil {
			return nil, localopenai.ErrInvalid
		}
		var typ, role string
		_ = json.Unmarshal(item["type"], &typ)
		_ = json.Unmarshal(item["role"], &role)
		switch typ {
		case "", "message":
			switch role {
			case "user", "assistant", "developer", "system":
			default:
				return nil, localopenai.ErrInvalid
			}
			content, err := localReplayContent(item["content"], role)
			if err != nil {
				return nil, err
			}
			item = map[string]json.RawMessage{"type": json.RawMessage(`"message"`), "role": item["role"], "content": content}
		case "function_call":
			if !localString(item["call_id"]) || !localString(item["name"]) || !localString(item["arguments"]) {
				return nil, localopenai.ErrInvalid
			}
			item = map[string]json.RawMessage{"type": item["type"], "call_id": item["call_id"], "name": item["name"], "arguments": item["arguments"]}
		case "function_call_output":
			if !localString(item["call_id"]) || !localString(item["output"]) {
				return nil, localopenai.ErrInvalid
			}
			item = map[string]json.RawMessage{"type": item["type"], "call_id": item["call_id"], "output": item["output"]}
		default:
			return nil, localopenai.ErrInvalid
		}
		msg, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, nil
}

func localString(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s != ""
}

func localReplayContent(raw json.RawMessage, role string) (json.RawMessage, error) {
	if localString(raw) {
		return raw, nil
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return nil, localopenai.ErrInvalid
	}
	var text strings.Builder
	structured := false
	for _, part := range parts {
		var typ string
		_ = json.Unmarshal(part["type"], &typ)
		switch typ {
		case "input_text", "output_text":
			var value string
			if json.Unmarshal(part["text"], &value) != nil || value == "" {
				return nil, localopenai.ErrInvalid
			}
			_, _ = text.WriteString(value)
		case "input_image":
			if role != "user" || (!localString(part["image_url"]) && !localString(part["file_id"])) {
				return nil, localopenai.ErrInvalid
			}
			structured = true
		case "input_file":
			if role != "user" || (!localString(part["file_id"]) && !localString(part["file_url"]) && !localString(part["file_data"])) {
				return nil, localopenai.ErrInvalid
			}
			structured = true
		default:
			return nil, localopenai.ErrInvalid
		}
	}
	if structured {
		return raw, nil
	}
	return json.Marshal(text.String())
}

func replaceLocalBody(c *gin.Context, body []byte) {
	c.Request.Body = httputil.NewPrereadBody(body)
	c.Request.ContentLength = int64(len(body))
	c.Request.Header.Del("Content-Encoding")
	c.Request.Header.Del("Content-Length")
}

// WrapResponses handles explicit unary local storage and supported conversation items.
// The supplied dispatcher is the existing V6 gateway, including its billing,
// moderation, account selection and usage-recording paths.
func (h *LocalOpenAIHandler) WrapResponses(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := middleware2.GetAPIKeyFromContext(c)
		if !ok || key == nil || key.Group == nil || key.Group.Platform != service.PlatformOpenAI {
			next(c)
			return
		}
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			localError(c, localopenai.ErrInvalid)
			return
		}
		replaceLocalBody(c, body)
		var req map[string]json.RawMessage
		if json.Unmarshal(body, &req) != nil || req == nil {
			next(c)
			return
		}
		store := true
		if raw, exists := req["store"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if err := json.Unmarshal(raw, &store); err != nil {
				localError(c, localopenai.ErrInvalid)
				return
			}
		}
		var stream bool
		if raw, exists := req["stream"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if err := json.Unmarshal(raw, &stream); err != nil {
				localError(c, localopenai.ErrInvalid)
				return
			}
		}
		var convID string
		_ = json.Unmarshal(req["conversation"], &convID)
		if convID == "" {
			var ref struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(req["conversation"], &ref)
			convID = ref.ID
		}
		localConv := strings.HasPrefix(convID, "conv_local_")
		if !localConv && (!store || stream) {
			next(c)
			return
		}
		if stream || len(body) > localopenai.MaxMetadataBytes {
			localError(c, localopenai.ErrInvalid)
			return
		}
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		var previous localopenai.Object
		var added []json.RawMessage
		if localConv {
			if len(req["previous_response_id"]) > 0 && string(req["previous_response_id"]) != "null" {
				localError(c, localopenai.ErrInvalid)
				return
			}
			previous, err = h.store.Get(c.Request.Context(), owner, "conversation", convID)
			if err != nil {
				localError(c, err)
				return
			}
			var rec conversationRecord
			if err = json.Unmarshal(previous.Metadata, &rec); err != nil {
				localError(c, err)
				return
			}
			added, err = localInput(req["input"])
			if err != nil {
				localError(c, err)
				return
			}
			all := append(append([]json.RawMessage{}, rec.Items...), added...)
			history, err := localMessageHistory(all)
			if err != nil {
				localError(c, err)
				return
			}
			req["input"], err = json.Marshal(history)
			if err != nil {
				localError(c, err)
				return
			}
			delete(req, "conversation")
			body, err = json.Marshal(req)
			if err != nil || len(body) > localopenai.MaxMetadataBytes {
				localError(c, localopenai.ErrLimit)
				return
			}
			replaceLocalBody(c, body)
		}
		original := c.Writer
		w := &bufferUnaryResponse{ResponseWriter: original, status: http.StatusOK}
		c.Writer = w
		func() { defer func() { c.Writer = original }(); next(c) }()
		w.mu.Lock()
		response := append([]byte(nil), w.body.Bytes()...)
		overflow, status := w.overflow, w.status
		w.mu.Unlock()
		if overflow {
			c.Writer.Header().Del("Content-Length")
			localError(c, localopenai.ErrLimit)
			return
		}
		if status >= 200 && status < 300 {
			var result struct {
				ID     string            `json:"id"`
				Object string            `json:"object"`
				Status string            `json:"status"`
				Output []json.RawMessage `json:"output"`
			}
			if json.Unmarshal(response, &result) != nil || result.ID == "" || result.Object != "response" {
				c.Writer.Header().Del("Content-Length")
				localError(c, localopenai.ErrInvalid)
				return
			}
			err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
				if store {
					created := time.Now().UTC()
					expires := created.Add(30 * 24 * time.Hour)
					o := localopenai.Object{ID: result.ID, Kind: "response", Metadata: response, Created: created, Expires: &expires}
					if err := tx.Put(o); err != nil {
						return err
					}
				}
				if !localConv {
					return nil
				}
				latest, err := tx.Get("conversation", convID)
				if err != nil {
					return err
				}
				if !bytes.Equal(latest.Metadata, previous.Metadata) {
					return errConversationChanged
				}
				if result.Status != "completed" {
					return nil
				}
				var rec conversationRecord
				if err = json.Unmarshal(latest.Metadata, &rec); err != nil {
					return err
				}
				visible := make([]json.RawMessage, 0, len(result.Output))
				for _, item := range result.Output {
					var typ struct {
						Type string `json:"type"`
					}
					if err = json.Unmarshal(item, &typ); err != nil {
						return err
					}
					if typ.Type == "reasoning" {
						continue
					}
					visible = append(visible, item)
				}
				if len(visible) == 0 {
					return localopenai.ErrInvalid
				}
				items, err := prepareLocalItems(append(added, visible...))
				if err != nil {
					return err
				}
				if len(rec.Items)+len(items) > 1000 {
					return localopenai.ErrLimit
				}
				rec.Items = append(rec.Items, items...)
				if err = localMetadata(&latest, rec); err != nil {
					return err
				}
				return tx.Put(latest)
			})
			if err != nil {
				c.Writer.Header().Del("Content-Length")
				if errors.Is(err, errConversationChanged) {
					c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Conversation changed concurrently; response was not appended"}})
					return
				}
				localError(c, err)
				return
			}
		}
		c.Writer.Header().Del("Content-Length")
		c.Writer.WriteHeader(status)
		_, _ = c.Writer.Write(response)
	}
}
