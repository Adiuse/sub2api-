package chatgptbrowseragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

// MediaTurn is internal to the authenticated WSS transport. No path, URL,
// provider file ID, cookie or client-selected HTTP header belongs here.
type MediaTurn struct {
	Model   string          `json:"model"`
	Payload json.RawMessage `json:"payload"`
	Files   []MediaFile     `json:"files"`
	Parts   []MediaPart     `json:"parts,omitempty"`
}

type MediaFile struct {
	Width    int           `json:"width,omitempty"`
	Height   int           `json:"height,omitempty"`
	Name     string        `json:"name"`
	Manifest MediaManifest `json:"manifest"`
	Data     []byte        `json:"data"`
}

type MediaPart struct {
	Index int    `json:"index"`
	Text  string `json:"text,omitempty"`
}

func MediaEnabled() bool {
	return os.Getenv("BROWSER_AGENT_MEDIA_V2") == "true"
}

var errMediaTurn = errors.New("invalid or disabled Browser Agent media turn")

func decodeTurn(raw []byte) (*MediaTurn, error) {
	if !MediaEnabled() || len(raw) > maxRequestBodyBytes || !strictjson.Object(raw) {
		return nil, errMediaTurn
	}
	var turn MediaTurn
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&turn) != nil || len(turn.Files) == 0 || len(turn.Files) > 10 || len(turn.Parts) > 1024 {
		return nil, errMediaTurn
	}
	return &turn, nil
}

// BindMediaTurn runs only after the Gateway has allocated its own operation ID.
func BindMediaTurn(raw []byte, scope MediaScope) ([]byte, error) {
	turn, err := decodeTurn(raw)
	if err != nil {
		return nil, err
	}
	for i := range turn.Files {
		if turn.Files[i].Manifest.Scope != (MediaScope{}) {
			return nil, errMediaTurn
		}
		turn.Files[i].Manifest.Scope = scope
	}
	bound, err := json.Marshal(turn)
	if err != nil || len(bound) > maxRequestBodyBytes {
		return nil, errMediaTurn
	}
	return bound, nil
}

func validateMediaTurn(ctx context.Context, raw []byte, expected MediaScope) (*MediaTurn, error) {
	turn, err := decodeTurn(raw)
	if err != nil || !isCanonicalUUID(expected.Request) || validateConversationPayload(turn.Payload) != nil {
		return nil, errMediaTurn
	}
	var payload conversationPayload
	if json.Unmarshal(turn.Payload, &payload) != nil || payload.Model != turn.Model || len(payload.Messages) == 0 {
		return nil, errMediaTurn
	}
	last := payload.Messages[len(payload.Messages)-1]
	if last.Author.Role != "user" || len(last.Content.Parts) != 1 {
		return nil, errMediaTurn
	}
	total := 0
	images := make(map[int]bool)
	for i, file := range turn.Files {
		total += len(file.Data)
		m := file.Manifest
		if total > maxMediaBytes || len(file.Name) > 255 || strings.TrimSpace(file.Name) == "" ||
			file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name, "/\\") || containsForbiddenControl(file.Name) {
			return nil, errMediaTurn
		}
		switch m.Operation {
		case ImageInputV2:
			images[i] = true
		case FileUploadV2:
			if m.MIME != "text/plain" {
				return nil, errMediaTurn
			}
		default:
			return nil, errMediaTurn
		}
		// Copy only validated chunks into the buffer handed to the browser.
		var verified bytes.Buffer
		if err := m.Stream(ctx, expected, file.Data, func(offset int, chunk []byte) error {
			if verified.Len() != offset {
				return errMediaTurn
			}
			_, err := verified.Write(chunk)
			return err
		}); err != nil {
			return nil, err
		}
		if m.Operation == ImageInputV2 {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(verified.Bytes()))
			if err != nil {
				return nil, errMediaTurn
			}
			turn.Files[i].Width, turn.Files[i].Height = cfg.Width, cfg.Height
		} else {
			turn.Files[i].Width, turn.Files[i].Height = 0, 0
		}
		clear(file.Data)
		turn.Files[i].Data = verified.Bytes()
	}
	var text strings.Builder
	for _, part := range turn.Parts {
		if part.Index == -1 {
			_, _ = text.WriteString(part.Text)
		} else if !images[part.Index] || part.Text != "" {
			return nil, errMediaTurn
		} else {
			delete(images, part.Index)
		}
	}
	if len(images) != 0 || (len(turn.Parts) > 0 && text.String() != last.Content.Parts[0]) {
		return nil, errMediaTurn
	}
	return turn, nil
}
