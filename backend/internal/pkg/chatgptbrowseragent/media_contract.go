package chatgptbrowseragent

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
)

// V2 is a staging contract. It must not be advertised in the V1 operation
// registry until both peers and the upstream support the requested operation.
const (
	FileUploadV2  OperationID = "v2.file.upload"
	ImageInputV2  OperationID = "v2.image.input"
	ImageOutputV2 OperationID = "v2.image.generate"
	AudioV2       OperationID = "v2.audio"
	VideoV2       OperationID = "v2.video"
	ToolV2        OperationID = "v2.tool"
	MultimodalV2  OperationID = "v2.multimodal"
	maxMediaBytes             = 8 << 20
	maxMediaChunk             = 64 << 10
)

type MediaScope struct {
	Account                 int64
	Agent, Profile, Request string
}

type MediaManifest struct {
	Scope     MediaScope
	Operation OperationID
	MIME      string
	Size      int
	Digest    [32]byte
}

// No paths, URLs or temporary files cross this interface. The input must be
// buffered within the transport limit. The consumer must discard partial streams.
func (m MediaManifest) Stream(ctx context.Context, expected MediaScope, data []byte, emit func(int, []byte) error) error {
	if m.Scope != expected || expected.Account <= 0 || expected.Agent == "" || expected.Request == "" ||
		!profileNamePattern.MatchString(expected.Profile) || m.Size <= 0 || m.Size > maxMediaBytes ||
		len(data) != m.Size || emit == nil {
		return errors.New("invalid media scope or size")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	buf := append([]byte(nil), data...)
	defer clear(buf)
	if sha256.Sum256(buf) != m.Digest || http.DetectContentType(buf) != m.MIME {
		return errors.New("media digest or MIME mismatch")
	}
	image := m.MIME == "image/png" || m.MIME == "image/jpeg"
	switch {
	case m.Operation == FileUploadV2 && m.MIME == "application/pdf":
	case (m.Operation == ImageInputV2 || m.Operation == ImageOutputV2) && image:
	case m.Operation == AudioV2 && m.MIME == "audio/wave":
	case m.Operation == VideoV2 && m.MIME == "video/mp4":
	default:
		return errors.New("unsupported media operation or type")
	}
	for offset := 0; offset < len(buf); offset += maxMediaChunk {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(offset+maxMediaChunk, len(buf))
		if err := emit(offset, buf[offset:end:end]); err != nil {
			return err
		}
	}
	return ctx.Err()
}
