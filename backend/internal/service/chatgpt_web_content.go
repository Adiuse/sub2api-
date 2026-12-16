package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
)

func decodeWebPart(raw []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target)
}

func parseWebMessage(ctx context.Context, role string, raw json.RawMessage) (chatgptweb.Message, error) {
	m := chatgptweb.Message{Role: role}
	var t *string
	if json.Unmarshal(raw, &t) == nil && t != nil {
		m.Content = *t
		return m, nil
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return m, errors.New("invalid Web message content")
	}
	var text strings.Builder
	var order []chatgptweb.MessagePart
	hasImage := false
	total := 0
	for _, raw := range parts {
		var typ struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &typ) != nil {
			return m, errors.New("invalid Web content part")
		}
		switch typ.Type {
		case "text", "input_text", "output_text":
			var p struct {
				Type string  `json:"type"`
				Text *string `json:"text"`
			}
			// Stored output_text includes annotations/logprobs. They do not
			// modify the assistant text used for replay.
			if typ.Type == "output_text" {
				if json.Unmarshal(raw, &p) != nil {
					return m, errors.New("invalid Web text")
				}
			} else if decodeWebPart(raw, &p) != nil {
				return m, errors.New("invalid Web text")
			}
			if p.Text == nil {
				return m, errors.New("web text is required")
			}
			_, _ = text.WriteString(*p.Text)
			order = append(order, chatgptweb.MessagePart{Text: *p.Text, ImageIndex: -1})
		case "image_url", "input_image", "file", "input_file":
			if policy, pinned := browserAgentPolicy(ctx); pinned && policy.LocalTools && !chatgptbrowseragent.MediaEnabled() {
				return m, errors.New("browser media is disabled")
			}
			if role != "user" || len(m.Attachments) >= chatgptweb.MaxAttachments {
				return m, errors.New("web attachments must belong to user messages")
			}
			var data, name, detail string
			picture := typ.Type == "image_url" || typ.Type == "input_image"
			switch typ.Type {
			case "image_url":
				var p struct {
					Type  string `json:"type"`
					Image struct {
						URL    string `json:"url"`
						Detail string `json:"detail"`
					} `json:"image_url"`
				}
				if decodeWebPart(raw, &p) != nil {
					return m, errors.New("invalid Web image_url")
				}
				data, detail = p.Image.URL, p.Image.Detail
			case "input_image":
				var p struct {
					Type   string `json:"type"`
					URL    string `json:"image_url"`
					Detail string `json:"detail"`
				}
				if decodeWebPart(raw, &p) != nil {
					return m, errors.New("invalid Web input_image")
				}
				data, detail = p.URL, p.Detail
			case "file":
				var p struct {
					Type string `json:"type"`
					File struct {
						Name string `json:"filename"`
						Data string `json:"file_data"`
					} `json:"file"`
				}
				if decodeWebPart(raw, &p) != nil {
					return m, errors.New("invalid Web file")
				}
				data, name = p.File.Data, p.File.Name
			case "input_file":
				var p struct {
					Type string `json:"type"`
					Name string `json:"filename"`
					Data string `json:"file_data"`
				}
				if decodeWebPart(raw, &p) != nil {
					return m, errors.New("invalid Web input_file")
				}
				data, name = p.Data, p.Name
			}
			if detail != "" && detail != "auto" {
				return m, errors.New("web image detail controls are unsupported")
			}
			a, err := chatgptweb.ParseAttachment(ctx, data, name, picture)
			if err != nil {
				return m, err
			}
			total += len(a.Data)
			if total > chatgptweb.MaxAttachmentBytes {
				return m, errors.New("web attachments exceed total byte limit")
			}
			if picture {
				hasImage = true
				order = append(order, chatgptweb.MessagePart{ImageIndex: len(m.Attachments)})
			}
			m.Attachments = append(m.Attachments, a)
		default:
			return m, fmt.Errorf("unsupported Web content part %q", typ.Type)
		}
	}
	m.Content = text.String()
	if hasImage {
		m.Parts = order
	}
	return m, nil
}

func webTextFormat(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	var obj struct {
		Type string `json:"type"`
	}
	return decodeWebPart(raw, &obj) == nil && obj.Type == "text"
}
