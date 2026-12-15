package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
)

// localOpenAIImageMediaType fully decodes a bounded raster image before it is
// converted to a Data URL. DetectContentType alone only sniffs a short prefix
// and would accept truncated files that merely carry a valid image signature.
func localOpenAIImageMediaType(ctx context.Context, data []byte) (string, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 ||
		config.Width > 8192 || config.Height > 8192 ||
		int64(config.Width)*int64(config.Height) > 40_000_000 {
		return "", localopenai.ErrInvalid
	}
	mediaType := ""
	switch format {
	case "png":
		mediaType = "image/png"
	case "jpeg":
		mediaType = "image/jpeg"
	case "gif":
		mediaType = "image/gif"
	case "webp":
		mediaType = "image/webp"
	default:
		return "", localopenai.ErrInvalid
	}

	decodeCtx, release := httputil.WithRequestBodyMemoryScope(ctx)
	if err := httputil.ReserveRequestBodyMemory(decodeCtx, int64(config.Width)*int64(config.Height)*8); err != nil {
		release()
		return "", localopenai.ErrLimit
	}
	decoded, decodedFormat, decodeErr := image.Decode(bytes.NewReader(data))
	release()
	if decodeErr != nil || decoded == nil || decodedFormat != format ||
		decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return "", localopenai.ErrInvalid
	}
	return mediaType, nil
}

// This flag is set only by successful local attachment rewriting, never
// directly by a caller header. The account scheduler filters native capability.
const localFileInputContextKey = "sub2api.local_openai.file_input"
const localNativeAttachmentPlatformKey = "sub2api.local_openai.native_attachment_platform"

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
		if !ok || key == nil || key.Group == nil {
			if strings.TrimSpace(c.GetHeader(localLongContextHeader)) != "" {
				localError(c, localopenai.ErrInvalid)
				return
			}
			next(c)
			return
		}
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			localError(c, localopenai.ErrInvalid)
			return
		}
		if json.Valid(body) && !localJSONNoDuplicateKeys(body) {
			localError(c, localopenai.ErrInvalid)
			return
		}
		platform := key.Group.Platform
		native := platform == service.PlatformAnthropic || platform == service.PlatformGemini
		web := platform == service.PlatformOpenAI && strings.EqualFold(strings.TrimSpace(c.GetHeader("X-ChatGPT-Web-Transport")), "true")
		eligible := native || platform == service.PlatformOpenAI
		if !eligible && c.GetHeader(localLongContextHeader) != "" {
			localError(c, localopenai.ErrInvalid)
			return
		}
		if native && strings.EqualFold(strings.TrimSpace(c.GetHeader("X-ChatGPT-Web-Transport")), "true") {
			localError(c, localopenai.ErrInvalid)
			return
		}
		rewritten, err := localLongAttachment(c, body, maxBodySize)
		if err != nil {
			localError(c, err)
			return
		}
		if !bytes.Equal(body, rewritten) {
			c.Set(localFileInputContextKey, true)
			if native {
				c.Set(localNativeAttachmentPlatformKey, platform)
			}
		}
		body = rewritten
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
			contentField := "content"
			if field == "input" {
				var itemType string
				_ = json.Unmarshal(item["type"], &itemType)
				if itemType == "function_call_output" || itemType == "custom_tool_call_output" {
					contentField = "output"
				}
			}
			var parts []json.RawMessage
			if json.Unmarshal(item[contentField], &parts) != nil {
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
				if !eligible {
					localError(c, localopenai.ErrInvalid)
					return
				}
				if native {
					var role string
					_ = json.Unmarshal(item["role"], &role)
					// The native adapters preserve user content, not arbitrary
					// tool-output attachments. Never let conversion drop one.
					if role != "user" || contentField != "content" || i != len(items)-1 {
						localError(c, localopenai.ErrInvalid)
						return
					}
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
				if meta.Bytes > localopenai.MaxFileBytes {
					localError(c, localopenai.ErrLimit)
					return
				}
				mediaType := ""
				if typ == "input_image" {
					mediaType, err = localOpenAIImageMediaType(c.Request.Context(), o.Content)
					if err != nil {
						localError(c, err)
						return
					}
				} else {
					mediaType, _, _ = strings.Cut(http.DetectContentType(o.Content), ";")
				}
				if native || web {
					if typ != "input_image" {
						// Match the existing inspected-text contract; do not turn
						// arbitrary binary files into model attachments.
						if !utf8.Valid(o.Content) || bytes.ContainsRune(o.Content, 0) {
							localError(c, localopenai.ErrInvalid)
							return
						}
						mediaType = "text/plain"
					}
					if native {
						c.Set(localNativeAttachmentPlatformKey, platform)
					}
				}
				data := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(o.Content)
				if typ == "input_image" {
					file["image_url"], err = json.Marshal(data)
				} else {
					c.Set(localFileInputContextKey, true)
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
				item[contentField], err = json.Marshal(parts)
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
