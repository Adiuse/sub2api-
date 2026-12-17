package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
)

func browserTurn(ctx context.Context, model string, messages []chatgptweb.Message) (chatgptbrowseragent.OperationID, []byte, error) {
	plain := append([]chatgptweb.Message(nil), messages...)
	media := false
	for i, msg := range plain {
		if len(msg.Attachments) > 0 || len(msg.Parts) > 0 {
			media = true
			plain[i].Attachments = nil
			plain[i].Parts = nil
		}
	}
	payload, err := chatgptweb.BuildConversationPayload(model, plain, "UTC", 0)
	if err != nil {
		return "", nil, err
	}
	raw, err := json.Marshal(payload)
	if err == nil {
		err = chatgptbrowseragent.ValidateConversationPayload(raw)
	}
	if err != nil || !media {
		return chatgptbrowseragent.OperationConversationCreate, raw, err
	}
	if !chatgptbrowseragent.MediaEnabled() {
		return "", nil, errors.New("browser media is disabled")
	}
	if err := chatgptweb.ValidateMessages(ctx, messages); err != nil {
		return "", nil, err
	}
	last := messages[len(messages)-1]
	turn := chatgptbrowseragent.MediaTurn{Model: model, Payload: raw}
	total := 0
	for _, file := range last.Attachments {
		op := chatgptbrowseragent.FileUploadV2
		switch file.MIMEType {
		case "image/jpeg", "image/png":
			op = chatgptbrowseragent.ImageInputV2
		case "text/plain":
		default:
			return "", nil, errors.New("unsupported Browser Agent attachment media type")
		}
		total += len(file.Data)
		if total > 8<<20 {
			return "", nil, errors.New("browser agent attachment limit exceeded")
		}
		turn.Files = append(turn.Files, chatgptbrowseragent.MediaFile{
			Name: file.Name, Data: file.Data,
			Manifest: chatgptbrowseragent.MediaManifest{
				Operation: op, MIME: file.MIMEType, Size: len(file.Data), Digest: sha256.Sum256(file.Data),
			},
		})
	}
	if len(turn.Files) == 0 {
		return "", nil, errors.New("missing Browser Agent attachments")
	}
	for _, part := range last.Parts {
		turn.Parts = append(turn.Parts, chatgptbrowseragent.MediaPart{Index: part.ImageIndex, Text: part.Text})
	}
	if len(last.Parts) == 0 {
		for i, file := range turn.Files {
			if file.Manifest.Operation == chatgptbrowseragent.ImageInputV2 {
				turn.Parts = append(turn.Parts, chatgptbrowseragent.MediaPart{Index: i})
			}
		}
		if len(turn.Parts) > 0 {
			turn.Parts = append(turn.Parts, chatgptbrowseragent.MediaPart{Index: -1, Text: last.Content})
		}
	}
	raw, err = json.Marshal(turn)
	return chatgptbrowseragent.MultimodalV2, raw, err
}
