package handler

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestLocalLongAttachment(t *testing.T) {
	long := strings.Repeat("متن طولانی\n", localLongTextThreshold)
	for _, chat := range []bool{false, true} {
		path, field, typ := "/v1/responses", "input", "input_text"
		if chat {
			path, field, typ = "/v1/chat/completions", "messages", "text"
		}
		r := gin.New()
		r.POST(path, func(c *gin.Context) {
			body, _ := json.Marshal(map[string]any{"model": "gpt", "store": false, field: []any{map[string]any{"role": "system", "content": "system"}, map[string]any{"role": "user", "content": []any{map[string]any{"type": typ, "text": "task"}, map[string]any{"type": typ, "text": long}}}}})
			rewritten, err := localLongAttachment(c, body, 16<<20)
			if err != nil {
				c.Status(400)
				return
			}
			if c.GetHeader(localLongContextHeader) == "" {
				require.Equal(t, body, rewritten)
				c.Status(200)
				return
			}
			require.Equal(t, "system", gjson.GetBytes(rewritten, field+".0.content").String())
			require.Equal(t, "task", gjson.GetBytes(rewritten, field+".1.content.0.text").String())
			prefix := field + ".1.content.2."
			if chat {
				prefix += "file."
			}
			data := gjson.GetBytes(rewritten, prefix+"file_data").String()
			decoded, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(data, "data:text/plain;base64,"))
			require.NoError(t, e)
			require.Equal(t, long, string(decoded))
			c.Status(200)
		})
		for _, mode := range []string{"", "attachment", "invalid"} {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Set(localLongContextHeader, mode)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if mode == "invalid" {
				require.Equal(t, 400, w.Code)
			} else {
				require.Equal(t, 200, w.Code)
			}
		}
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set(localLongContextHeader, "attachment")
		req.Header.Set("X-ChatGPT-Web-Transport", "true")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 400, w.Code)
	}
}
