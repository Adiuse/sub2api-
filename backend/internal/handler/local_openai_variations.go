package handler

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
)

// Variations are adapted through the existing image-edit gateway. This is an
// explicit edit-based approximation, not a claim that the upstream exposes a
// native image-variations endpoint.
const variationPrompt = "Create high-quality variations of the supplied image. Preserve its main subject and intent while changing composition and visual details."

func prepareVariation(body []byte, contentType string) ([]byte, string, error) {
	return prepareVariationWithBudget(context.Background(), body, contentType)
}

func prepareVariationWithBudget(ctx context.Context, body []byte, contentType string) ([]byte, string, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") || strings.TrimSpace(params["boundary"]) == "" {
		return nil, "", localopenai.ErrInvalid
	}
	if len(body) > localopenai.MaxFileBytes+(1<<20) {
		return nil, "", localopenai.ErrLimit
	}

	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	fields := make(map[string]string, 4)
	var out bytes.Buffer
	writer := multipart.NewWriter(&out)
	imageCount := 0

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", localopenai.ErrInvalid
		}
		name := strings.TrimSpace(part.FormName())
		filename := part.FileName()

		if filename != "" {
			data, readErr := io.ReadAll(io.LimitReader(part, localopenai.MaxFileBytes+1))
			closeErr := part.Close()
			if readErr != nil || closeErr != nil {
				return nil, "", localopenai.ErrInvalid
			}
			if len(data) == 0 {
				return nil, "", localopenai.ErrInvalid
			}
			if len(data) > localopenai.MaxFileBytes {
				return nil, "", localopenai.ErrLimit
			}
			if name != "image" || imageCount != 0 {
				return nil, "", localopenai.ErrInvalid
			}

			config, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
			if decodeErr != nil || config.Width <= 0 || config.Height <= 0 ||
				config.Width > 8192 || config.Height > 8192 ||
				int64(config.Width)*int64(config.Height) > 40_000_000 {
				return nil, "", localopenai.ErrInvalid
			}
			canonicalType := ""
			switch format {
			case "png":
				canonicalType = "image/png"
			case "jpeg":
				canonicalType = "image/jpeg"
			case "webp":
				canonicalType = "image/webp"
			default:
				return nil, "", localopenai.ErrInvalid
			}
			// Charge the worst-case decoded image allocation (16-bit RGBA) before
			// decoding, rather than accounting only for the compressed bytes.
			decodeCtx, release := httputil.WithRequestBodyMemoryScope(ctx)
			if err := httputil.ReserveRequestBodyMemory(decodeCtx, int64(config.Width)*int64(config.Height)*8); err != nil {
				release()
				return nil, "", localopenai.ErrLimit
			}
			decoded, decodedFormat, decodeErr := image.Decode(bytes.NewReader(data))
			release()
			if decodeErr != nil || decodedFormat != format || decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
				return nil, "", localopenai.ErrInvalid
			}
			header := make(textproto.MIMEHeader, len(part.Header))
			for key, values := range part.Header {
				header[key] = append([]string(nil), values...)
			}
			header.Set("Content-Type", canonicalType)
			dest, createErr := writer.CreatePart(header)
			if createErr != nil {
				return nil, "", createErr
			}
			if _, writeErr := dest.Write(data); writeErr != nil {
				return nil, "", writeErr
			}
			imageCount++
			continue
		}

		data, readErr := io.ReadAll(io.LimitReader(part, 257))
		closeErr := part.Close()
		if readErr != nil || closeErr != nil || len(data) > 256 {
			return nil, "", localopenai.ErrInvalid
		}
		if name != "model" && name != "n" && name != "response_format" && name != "size" {
			return nil, "", localopenai.ErrInvalid
		}
		if _, exists := fields[name]; exists {
			return nil, "", localopenai.ErrInvalid
		}
		fields[name] = strings.TrimSpace(string(data))
	}

	if imageCount != 1 {
		return nil, "", localopenai.ErrInvalid
	}
	// Require an explicit model so the group model-allowlist middleware can
	// authorize the exact model before this route is rewritten to image edits.
	if value, exists := fields["model"]; !exists || value == "" {
		return nil, "", localopenai.ErrInvalid
	}
	if value, exists := fields["n"]; exists {
		count, err := strconv.Atoi(value)
		if err != nil || count < 1 || count > 10 {
			return nil, "", localopenai.ErrInvalid
		}
		fields["n"] = strconv.Itoa(count)
	}
	if value, exists := fields["response_format"]; exists && value != "b64_json" {
		return nil, "", localopenai.ErrInvalid
	}
	if value, exists := fields["size"]; exists {
		switch value {
		case "auto", "1024x1024", "1536x1024", "1024x1536":
		default:
			return nil, "", localopenai.ErrInvalid
		}
	}

	for _, name := range []string{"model", "n", "response_format", "size"} {
		if value := fields[name]; value != "" {
			if err := writer.WriteField(name, value); err != nil {
				return nil, "", err
			}
		}
	}
	if err := writer.WriteField("prompt", variationPrompt); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return out.Bytes(), writer.FormDataContentType(), nil
}

func isImageVariationsRoute(routePath string) bool {
	switch strings.TrimSpace(routePath) {
	case "/v1/images/variations", "/images/variations":
		return true
	default:
		return false
	}
}

func PrepareImageVariation(c *gin.Context) {
	if c == nil {
		return
	}
	if c.Request == nil || !isImageVariationsRoute(c.FullPath()) {
		c.Next()
		return
	}
	body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		localError(c, localopenai.ErrInvalid)
		return
	}
	if err = httputil.ReserveRequestBodyMemory(c.Request.Context(), int64(len(body))*3); err != nil {
		localError(c, localopenai.ErrLimit)
		return
	}
	rewritten, contentType, err := prepareVariationWithBudget(c.Request.Context(), body, c.GetHeader("Content-Type"))
	if err != nil {
		localError(c, err)
		return
	}
	replaceLocalBody(c, rewritten)
	c.Request.Header.Set("Content-Type", contentType)
	if strings.HasPrefix(c.FullPath(), "/v1/") {
		c.Request.URL.Path = "/v1/images/edits"
	} else {
		c.Request.URL.Path = "/images/edits"
	}
	c.Request.URL.RawPath = ""
	c.Set(ctxKeyInboundEndpoint, EndpointImagesEdits)
	c.Request.RequestURI = c.Request.URL.RequestURI()
	c.Next()
}
