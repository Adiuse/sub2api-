//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// This exercises an installed OpenCode binary and a real file. The upstream
// model and browser socket peer are fixtures: this is NOT live ChatGPT evidence.
func TestBrowserAgentOpenCodeClient(t *testing.T) {
	if os.Getenv("TEST_OPENCODE_CLIENT") != "1" {
		t.Skip("set TEST_OPENCODE_CLIENT=1 with OpenCode v2 installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	marker := "file-" + newChatGPTWebID()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(marker), 0600))
	opened := make(chan *websocket.Conn, 1)
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up websocket.Upgrader
		conn, err := up.Upgrade(w, r, nil)
		if err == nil {
			opened <- conn
		}
	}))
	defer ws.Close()
	client, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(ws.URL, "http"), nil)
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	session := &browserAgentSession{conn: <-opened, accountID: 42, agentID: "fixture", profileID: "test", closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame)}
	defer session.close()
	session.ready.Store(true)
	session.lastBeat.Store(time.Now().UnixNano())
	svc := &OpenAIGatewayService{browserAgentService: &BrowserAgentService{sessions: map[int64]*browserAgentSession{42: session}}}
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent}
	observed := make(chan struct{}, 1)
	go func() {
		for {
			var frame browserAgentFrame
			if client.ReadJSON(&frame) != nil {
				return
			}
			data := `{"models":[{"slug":"fixture"}]}`
			if frame.OperationID == string(chatgptbrowseragent.OperationConversationCreate) {
				raw, err := base64.StdEncoding.DecodeString(frame.BodyBase64)
				if err != nil {
					return
				}
				text := "Fixture title"
				if strings.Contains(string(raw), "Allowed functions") {
					text = `{"type":"function_call","calls":[{"name":"read","arguments":{"path":"sample.txt"}}]}`
					if strings.Contains(string(raw), marker) && strings.Contains(string(raw), "function_call_output") {
						text = fmt.Sprintf(`{"type":"message","content":%q}`, marker)
						select {
						case observed <- struct{}{}:
						default:
						}
					}
				}
				data = webLocalFixture(text)
			}
			for _, reply := range []browserAgentFrame{{Type: "response", EventType: "headers", Status: 200}, {Type: "response", EventType: "chunk", Data: data}, {Type: "result"}} {
				reply.RequestID = frame.RequestID
				session.deliver(reply)
			}
		}
	}()
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
		if err != nil {
			c.Status(413)
			return
		}
		pinned := WithBrowserAgentPolicy(c.Request.Context(), BrowserAgentPolicy{42, true})
		if _, err = svc.ForwardChatGPTWeb(pinned, c, account, raw, ""); err != nil {
			t.Errorf("client request rejected: %v", err)
			if !c.Writer.Written() {
				c.Status(502)
			}
		}
	})
	api := httptest.NewServer(router)
	defer api.Close()
	cfg := gin.H{"model": "fixture/coder", "providers": gin.H{"fixture": gin.H{
		"package":  "@opencode/ai/providers/openai-compatible",
		"settings": gin.H{"apiKey": "fixture", "baseURL": api.URL + "/v1"},
		"models":   gin.H{"coder": gin.H{"modelID": "fixture"}},
	}}}
	b, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "opencode.json"), b, 0600))
	cmd := exec.CommandContext(ctx, "opencode", "--standalone", "run", "--model", "fixture/coder", "Read sample.txt and return its contents.")
	cmd.Dir = dir
	// No inherited provider keys, session, CLI auth, or user configuration.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_CONFIG_HOME=" + dir + "/config", "XDG_DATA_HOME=" + dir + "/data", "XDG_CACHE_HOME=" + dir + "/cache", "XDG_STATE_HOME=" + dir + "/state", "NO_PROXY=127.0.0.1,localhost"}
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), marker)
	require.Len(t, observed, 1, "model fixture did not receive the file via tool result")
}
