package chatgptbrowseragent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	_ "image/jpeg" // Register the two raster formats allowed by the media contract.
	_ "image/png"
	"net/http"
	"unicode/utf8"
)

// V2 file and image input use a separate opt-in operation. Reserved output
// identifiers are never advertised as supported browser endpoints.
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
	if ctx == nil || m.Scope != expected || expected.Account <= 0 || expected.Agent == "" || expected.Request == "" ||
		!profileNamePattern.MatchString(expected.Profile) || m.Size <= 0 || m.Size > maxMediaBytes ||
		len(data) != m.Size || emit == nil {
		return errors.New("invalid media scope or size")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	buf := append([]byte(nil), data...)
	defer clear(buf)
	if m.Operation == FileUploadV2 && m.MIME == "text/plain" {
		if sha256.Sum256(buf) != m.Digest || !utf8.Valid(buf) || bytes.IndexByte(buf, 0) >= 0 {
			return errors.New("invalid UTF-8 media attachment")
		}
	} else if sha256.Sum256(buf) != m.Digest || http.DetectContentType(buf) != m.MIME {
		return errors.New("media digest or MIME mismatch")
	}
	raster := m.MIME == "image/png" || m.MIME == "image/jpeg"
	switch {
	case m.Operation == FileUploadV2 && (m.MIME == "application/pdf" || m.MIME == "text/plain"):
	case (m.Operation == ImageInputV2 || m.Operation == ImageOutputV2) && raster:
		// Check dimensions before allocating pixels. A signature and a matching
		// digest alone cannot distinguish a truncated image from a complete one.
		cfg, format, err := image.DecodeConfig(bytes.NewReader(buf))
		if err != nil || "image/"+format != m.MIME || cfg.Width < 1 || cfg.Height < 1 ||
			cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
			return errors.New("invalid or oversized media image")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		decoded, actual, err := image.Decode(bytes.NewReader(buf))
		if err != nil || actual != format || decoded.Bounds().Dx() != cfg.Width || decoded.Bounds().Dy() != cfg.Height {
			return errors.New("incomplete media image")
		}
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
