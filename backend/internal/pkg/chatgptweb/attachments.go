package chatgptweb

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	_ "golang.org/x/image/webp"
)

const MaxAttachmentBytes = 25 << 20
const MaxAttachments = 10

// Attachment is an inline, validated user attachment. No upstream file IDs
// or remote URLs are accepted from the caller.
type Attachment struct {
	Name, MIMEType string
	Data           []byte
	Width, Height  int
}

func ParseAttachment(ctx context.Context, dataURL, name string, picture bool) (Attachment, error) {
	var a Attachment
	prefix, encoded, ok := strings.Cut(dataURL, ",")
	if !ok || !strings.HasPrefix(prefix, "data:") || !strings.HasSuffix(prefix, ";base64") {
		return a, errors.New("web attachments require inline base64 data URLs")
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64")
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(MaxAttachmentBytes) {
		return a, errors.New("web attachment exceeds size limit")
	}
	if err := httputil.ReserveRequestBodyMemory(ctx, int64(base64.StdEncoding.DecodedLen(len(encoded)))); err != nil {
		return a, err
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > MaxAttachmentBytes {
		return a, errors.New("invalid Web attachment data")
	}
	a = Attachment{Name: name, MIMEType: mime, Data: data}
	if err := a.validate(ctx, picture); err != nil {
		return Attachment{}, err
	}
	return a, nil
}

func (a *Attachment) validate(ctx context.Context, picture bool) error {
	media, params, err := mime.ParseMediaType(a.MIMEType)
	if err != nil || media != a.MIMEType || len(params) != 0 {
		return errors.New("invalid Web attachment MIME type")
	}
	if len(a.Data) == 0 || len(a.Data) > MaxAttachmentBytes {
		return errors.New("invalid Web attachment size")
	}
	if picture {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(a.Data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
			return errors.New("invalid or oversized Web image")
		}
		mimes := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}
		if mimes[format] != a.MIMEType || mimes[format] == "" {
			return errors.New("web image MIME mismatch")
		}
		decodeCtx, release := httputil.WithRequestBodyMemoryScope(ctx)
		defer release()
		if err = httputil.ReserveRequestBodyMemory(decodeCtx, int64(cfg.Width)*int64(cfg.Height)*8); err != nil {
			return err
		}
		img, decoded, err := image.Decode(bytes.NewReader(a.Data))
		if err != nil || decoded != format || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
			return errors.New("corrupt Web image")
		}
		a.Width, a.Height = cfg.Width, cfg.Height
		if a.Name == "" {
			a.Name = "image." + format
		}
	} else {
		if !httputil.IsInlineTextMediaType(a.MIMEType) || !utf8.Valid(a.Data) || bytes.ContainsRune(a.Data, 0) {
			return errors.New("web file attachments require a supported UTF-8 text media type")
		}
		if a.Name == "" {
			a.Name = "attachment.txt"
		}
	}
	if len(a.Name) > 255 || strings.ContainsAny(a.Name, "/\\\r\n\x00") {
		return errors.New("invalid Web attachment filename")
	}
	return nil
}

// ValidateMessages checks the whole request before performing any uploads.
func ValidateMessages(ctx context.Context, messages []Message) error {
	total, count := 0, 0
	lastUser := -1
	for i := range messages {
		if messages[i].Role == "user" {
			lastUser = i
		}
	}
	for i := range messages {
		m := &messages[i]
		for j := range m.Attachments {
			a := &m.Attachments[j]
			count++
			total += len(a.Data)
			if i != lastUser || i != len(messages)-1 || m.Role != "user" || count > MaxAttachments || total > MaxAttachmentBytes {
				return errors.New("web attachments require the final user message and at most 10 files / 25 MiB")
			}
			if err := a.validate(ctx, strings.HasPrefix(a.MIMEType, "image/")); err != nil {
				return err
			}
		}
		if len(m.Parts) > 0 {
			seen := map[int]bool{}
			var text strings.Builder
			for _, part := range m.Parts {
				if part.ImageIndex == -1 {
					_, _ = text.WriteString(part.Text)
					continue
				}
				if part.ImageIndex < 0 || part.ImageIndex >= len(m.Attachments) || m.Attachments[part.ImageIndex].Width <= 0 || seen[part.ImageIndex] || part.Text != "" {
					return errors.New("invalid Web image part order")
				}
				seen[part.ImageIndex] = true
			}
			for j, a := range m.Attachments {
				if a.Width > 0 && !seen[j] {
					return errors.New("missing Web image part")
				}
			}
			if text.String() != m.Content {
				return errors.New("inconsistent Web text parts")
			}
		}
	}
	return nil
}

// AttachmentTurnError prevents retry/failover after an upload may have begun.
type AttachmentTurnError struct{ Err error }

func (e *AttachmentTurnError) Error() string {
	return "ChatGPT Web attachment turn failed: " + e.Err.Error()
}

var safeFileID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var safeBlobHost = regexp.MustCompile(`^[a-z0-9]{3,24}\.blob\.core\.windows\.net$`)

func (c *Client) uploadAttachments(ctx context.Context, messages []Message, payload map[string]any) error {
	wire, ok := payload["messages"].([]map[string]any)
	if !ok || len(wire) != len(messages) {
		return errors.New("invalid attachment message list")
	}
	for i, m := range messages {
		if len(m.Attachments) == 0 {
			continue
		}
		var metadata []map[string]any
		parts := []any{}
		images := map[int]any{}
		for index, a := range m.Attachments {
			id, err := c.uploadAttachment(ctx, a)
			if err != nil {
				return err
			}
			metadata = append(metadata, map[string]any{"id": id, "name": a.Name, "size": len(a.Data), "mime_type": a.MIMEType})
			if a.Width > 0 {
				pointer := map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "file-service://" + id, "size_bytes": len(a.Data), "width": a.Width, "height": a.Height, "fovea": nil, "metadata": map[string]any{"dalle": nil, "gizmo": nil}}
				images[index] = pointer
				parts = append(parts, pointer)
			}
		}
		fields, ok := wire[i]["metadata"].(map[string]any)
		if !ok || fields == nil {
			return errors.New("missing attachment metadata")
		}
		fields["attachments"] = metadata
		if len(parts) > 0 {
			if len(m.Parts) > 0 {
				parts = parts[:0]
				for _, part := range m.Parts {
					if part.ImageIndex == -1 {
						parts = append(parts, part.Text)
					} else {
						parts = append(parts, images[part.ImageIndex])
					}
				}
			} else {
				parts = append(parts, m.Content)
			}
			wire[i]["content"] = map[string]any{"content_type": "multimodal_text", "parts": parts}
		}
	}
	return nil
}

func (c *Client) uploadAttachment(ctx context.Context, a Attachment) (string, error) {
	var created struct {
		FileID string `json:"file_id"`
		ID     string `json:"id"`
		URL    string `json:"upload_url"`
	}
	body, err := json.Marshal(map[string]any{"file_name": a.Name, "file_size": len(a.Data), "use_case": "multimodal"})
	if err != nil {
		return "", err
	}
	if err = c.attachmentJSON(ctx, http.MethodPost, "/backend-api/files", body, &created); err != nil {
		return "", err
	}
	id := created.FileID
	if id == "" {
		id = created.ID
	}
	u, err := url.Parse(created.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !safeBlobHost.MatchString(u.Hostname()) || (u.Port() != "" && u.Port() != "443") || u.Path == "" || !safeFileID.MatchString(id) {
		return "", errors.New("invalid Web attachment upload destination")
	}
	// The signed URL is a separate origin. Never send OAuth/account headers,
	// cookies, or a signed URL in a returned error.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(a.Data))
	if err != nil {
		return "", errors.New("invalid Web blob request")
	}
	req.Header.Set("Content-Type", a.MIMEType)
	req.Header.Set("x-ms-blob-type", "BlockBlob")
	resp, err := c.upstream.Do(req, c.proxyURL, c.accountID, c.accountConcurrency)
	if err != nil || resp == nil || resp.Body == nil {
		return "", errors.New("web blob upload failed")
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("web blob upload HTTP %d", resp.StatusCode)
	}
	var state struct {
		Status string `json:"status"`
	}
	if err = c.attachmentJSON(ctx, http.MethodPost, "/backend-api/files/"+id+"/uploaded", []byte("{}"), &state); err != nil {
		return "", err
	}
	pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		switch strings.ToLower(state.Status) {
		case "success", "processed", "ready", "complete", "completed":
			return id, nil
		case "processing", "pending", "queued", "uploaded":
			select {
			case <-pollCtx.Done():
				return "", pollCtx.Err()
			case <-time.After(750 * time.Millisecond):
			}
			state.Status = ""
			if err = c.attachmentJSON(pollCtx, http.MethodGet, "/backend-api/files/"+id, nil, &state); err != nil {
				return "", err
			}
		default:
			return "", errors.New("web attachment processing failed or returned unknown status")
		}
	}
}

func (c *Client) attachmentJSON(ctx context.Context, method, path string, body []byte, out any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := c.newRequest(ctx, method, c.baseURL+path, reader, "application/json")
	if err != nil {
		return errors.New("invalid Web attachment API request")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.upstream.Do(req, c.proxyURL, c.accountID, c.accountConcurrency)
	if err != nil || resp == nil || resp.Body == nil {
		return errors.New("web attachment API request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("web attachment API HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, out) != nil {
		return errors.New("invalid Web attachment API response")
	}
	return nil
}
