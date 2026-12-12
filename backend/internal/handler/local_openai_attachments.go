package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ResolveFileReferences expands only locally issued file IDs in supported
// OpenAI message content. The existing gateway still selects the provider and
// decides whether that provider accepts inline files.
func (h *LocalOpenAIHandler) ResolveFileReferences(maxBodySize int64, next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.FullPath() {
		case "/v1/responses", "/responses", "/v1/chat/completions", "/chat/completions":
		default:
			next(c)
			return
		}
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
		if !bytes.Contains(body, []byte("file_local_")) && !bytes.Contains(body, []byte("\\u")) {
			next(c)
			return
		}
		var request map[string]json.RawMessage
		if json.Unmarshal(body, &request) != nil || request == nil {
			next(c)
			return
		}
		field := "input"
		if strings.HasSuffix(c.FullPath(), "/chat/completions") {
			field = "messages"
		}
		var items []json.RawMessage
		if json.Unmarshal(request[field], &items) != nil {
			next(c)
			return
		}
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		total := 0
		changed := false
		for i, raw := range items {
			var item map[string]json.RawMessage
			if json.Unmarshal(raw, &item) != nil || item == nil {
				continue
			}
			var parts []json.RawMessage
			if json.Unmarshal(item["content"], &parts) != nil {
				continue
			}
			itemChanged := false
			for j, p := range parts {
				var part map[string]json.RawMessage
				if json.Unmarshal(p, &part) != nil || part == nil {
					continue
				}
				var typ string
				_ = json.Unmarshal(part["type"], &typ)
				var file map[string]json.RawMessage
				switch {
				case field == "input" && (typ == "input_file" || typ == "input_image"):
					file = part
				case field == "messages" && typ == "file":
					if json.Unmarshal(part["file"], &file) != nil || file == nil {
						continue
					}
				default:
					continue
				}
				var id string
				_ = json.Unmarshal(file["file_id"], &id)
				if !strings.HasPrefix(id, "file_local_") {
					continue
				}
				if len(file["file_data"]) != 0 || len(file["file_url"]) != 0 || (typ == "input_image" && len(file["image_url"]) != 0) {
					localError(c, localopenai.ErrInvalid)
					return
				}
				o, err := h.store.Get(c.Request.Context(), owner, "file", id)
				if err != nil {
					localError(c, err)
					return
				}
				total += len(o.Content)
				if total > localopenai.MaxFileBytes || int64(len(body))+int64(base64.StdEncoding.EncodedLen(total)) > maxBodySize {
					localError(c, localopenai.ErrLimit)
					return
				}
				if err = httputil.ReserveRequestBodyMemory(c.Request.Context(), int64(len(o.Content))*4); err != nil {
					localError(c, localopenai.ErrLimit)
					return
				}
				var meta localFile
				if err = json.Unmarshal(o.Metadata, &meta); err != nil {
					localError(c, err)
					return
				}
				mediaType, _, _ := strings.Cut(http.DetectContentType(o.Content), ";")
				data := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(o.Content)
				if typ == "input_image" {
					switch mediaType {
					case "image/png", "image/jpeg", "image/webp", "image/gif":
					default:
						localError(c, localopenai.ErrInvalid)
						return
					}
					file["image_url"], err = json.Marshal(data)
				} else {
					file["file_data"], err = json.Marshal(data)
					if err == nil {
						file["filename"], err = json.Marshal(meta.Filename)
					}
				}
				if err != nil {
					localError(c, err)
					return
				}
				delete(file, "file_id")
				if field == "messages" {
					part["file"], err = json.Marshal(file)
					if err != nil {
						localError(c, err)
						return
					}
				}
				parts[j], err = json.Marshal(part)
				if err != nil {
					localError(c, err)
					return
				}
				itemChanged = true
			}
			if itemChanged {
				item["content"], err = json.Marshal(parts)
				if err != nil {
					localError(c, err)
					return
				}
				items[i], err = json.Marshal(item)
				if err != nil {
					localError(c, err)
					return
				}
				changed = true
			}
		}
		if changed {
			request[field], err = json.Marshal(items)
			if err != nil {
				localError(c, err)
				return
			}
			body, err = json.Marshal(request)
			if err != nil || int64(len(body)) > maxBodySize {
				localError(c, localopenai.ErrLimit)
				return
			}
			replaceLocalBody(c, body)
		}
		next(c)
	}
}
