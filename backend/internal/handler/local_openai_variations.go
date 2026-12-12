package handler

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/gin-gonic/gin"
)

// Adapted from gptweb2api internal/openai/images.go (MIT; see
// docs/third-party/gptweb2api-LICENSE). Variations are implemented through
// the existing image-edit gateway, not an assumed upstream variation API.
const variationPrompt = "Create one high-quality variation of the supplied image. Preserve its main subject and intent while changing composition and visual details."

func prepareVariation(body []byte, contentType string) ([]byte, string, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return nil, "", localopenai.ErrInvalid
	}
	if len(body) > localopenai.MaxFileBytes+(1<<20) {
		return nil, "", localopenai.ErrLimit
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	fields := map[string]string{}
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
		name := part.FormName()
		if part.FileName() != "" {
			if name != "image" || imageCount != 0 {
				return nil, "", localopenai.ErrInvalid
			}
			data, err := io.ReadAll(io.LimitReader(part, localopenai.MaxFileBytes+1))
			if err != nil || len(data) == 0 || len(data) > localopenai.MaxFileBytes {
				return nil, "", localopenai.ErrInvalid
			}
			switch http.DetectContentType(data) {
			case "image/png", "image/jpeg", "image/webp":
			default:
				return nil, "", localopenai.ErrInvalid
			}
			dest, err := writer.CreatePart(part.Header)
			if err != nil {
				return nil, "", err
			}
			if _, err = dest.Write(data); err != nil {
				return nil, "", err
			}
			imageCount++
		} else {
			if name != "model" && name != "n" && name != "response_format" {
				return nil, "", localopenai.ErrInvalid
			}
			if _, ok := fields[name]; ok {
				return nil, "", localopenai.ErrInvalid
			}
			data, err := io.ReadAll(io.LimitReader(part, 257))
			if err != nil || len(data) > 256 {
				return nil, "", localopenai.ErrInvalid
			}
			fields[name] = strings.TrimSpace(string(data))
		}
		if err = part.Close(); err != nil {
			return nil, "", err
		}
	}
	if imageCount != 1 || fields["model"] == "" || (fields["n"] != "" && fields["n"] != "1") || (fields["response_format"] != "" && fields["response_format"] != "b64_json") {
		return nil, "", localopenai.ErrInvalid
	}
	for name, value := range fields {
		if value != "" {
			if err = writer.WriteField(name, value); err != nil {
				return nil, "", err
			}
		}
	}
	if err = writer.WriteField("prompt", variationPrompt); err != nil {
		return nil, "", err
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return out.Bytes(), writer.FormDataContentType(), nil
}

func PrepareImageVariation(c *gin.Context) {
	if c.FullPath() != "/v1/images/variations" {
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
	rewritten, contentType, err := prepareVariation(body, c.GetHeader("Content-Type"))
	if err != nil {
		localError(c, err)
		return
	}
	replaceLocalBody(c, rewritten)
	c.Request.Header.Set("Content-Type", contentType)
	c.Request.URL.Path = "/v1/images/edits"
	c.Request.URL.RawPath = ""
	c.Set(ctxKeyInboundEndpoint, EndpointImagesEdits)
	c.Request.RequestURI = c.Request.URL.RequestURI()
	c.Next()
}
