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
	forbiddenMarker := "denied-" + newChatGPTWebID()
	mcpMarker := "mcp-" + newChatGPTWebID()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(marker), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "denied.txt"), []byte(forbiddenMarker), 0600))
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
	permissionDenied := make(chan struct{}, 1)
	children := make(chan struct{}, 1)
	const leftTask = "Independent fixture task LEFT_813"
	const rightTask = "Independent fixture task RIGHT_472"
	go func() {
		var firstChild browserAgentFrame
		var firstWasLeft bool
		reply := func(frame browserAgentFrame, data string) {
			for _, event := range []browserAgentFrame{{Type: "response", EventType: "headers", Status: 200}, {Type: "response", EventType: "chunk", Data: data}, {Type: "result"}} {
				event.RequestID = frame.RequestID
				session.deliver(event)
			}
		}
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
				transcript := string(raw)
				text := "Fixture title"
				if strings.Contains(transcript, "Allowed functions") {
					left, right := strings.Contains(transcript, leftTask), strings.Contains(transcript, rightTask)
					switch {
					case left != right:
						// Each child has its own transcript. Hold the first until
						// the second request is actually in flight on the same socket.
						if firstChild.RequestID == "" {
							firstChild = frame
							firstWasLeft = left
							continue
						}
						if firstWasLeft == left || frame.AccountID != 42 || firstChild.AccountID != frame.AccountID {
							t.Error("overlapping child turns must be independent and pinned to account 42")
						}
						childText := webLocalFixture(`{"type":"message","content":"Task completed"}`)
						reply(firstChild, childText)
						reply(frame, childText)
						select {
						case children <- struct{}{}:
						default:
						}
						continue
					case left && right:
						text = fmt.Sprintf(`{"type":"message","content":%q}`, marker)
					case strings.Contains(transcript, marker) && strings.Contains(transcript, mcpMarker) && strings.Contains(transcript, "function_call_output"):
						text = fmt.Sprintf(`{"type":"function_call","calls":[{"name":"subagent","arguments":{"agent":"general","description":"Run left fixture","prompt":%q}},{"name":"subagent","arguments":{"agent":"general","description":"Run right fixture","prompt":%q}}]}`, leftTask, rightTask)
						select {
						case observed <- struct{}{}:
						default:
						}
					default:
						text = `{"type":"function_call","calls":[{"name":"read","arguments":{"path":"sample.txt"}},{"name":"read","arguments":{"path":"denied.txt"}},{"name":"fixture_lookup","arguments":{"key":"fixture"}}]}`
					}
				}
				data = webLocalFixture(text)
			}
			reply(frame, data)
		}
	}()
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer fixture" || c.GetHeader("X-ChatGPT-Web-Transport") != "true" || c.GetHeader("X-ChatGPT-Web-Models") != "true" {
			c.Status(http.StatusUnauthorized)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
		if err != nil {
			c.Status(413)
			return
		}
		if strings.Contains(string(raw), forbiddenMarker) {
			t.Error("denied file reached the model")
			c.Status(400)
			return
		}
		var request chatGPTWebChatRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			c.Status(400)
			return
		}
		var blockedID string
		for _, m := range request.Messages {
			for _, call := range m.ToolCalls {
				if call.Function.Name == "read" && strings.Contains(call.Function.Arguments, "denied.txt") {
					blockedID = call.ID
				}
			}
			if blockedID != "" && m.Role == "tool" && m.ToolCallID == blockedID {
				result := strings.ToLower(string(m.Content))
				if strings.Contains(result, "permission") || strings.Contains(result, "rule") || strings.Contains(result, "denied") {
					select {
					case permissionDenied <- struct{}{}:
					default:
					}
				}
			}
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
		"settings": gin.H{"apiKey": "{env:SUB2API_KEY}", "baseURL": api.URL + "/v1"},
		"headers":  gin.H{"X-ChatGPT-Web-Transport": "true", "X-ChatGPT-Web-Models": "true"},
		"models":   gin.H{"coder": gin.H{"modelID": "fixture"}},
	}}}
	script, err := filepath.Abs("testdata/opencode_mcp_fixture.py")
	require.NoError(t, err)
	cfg["mcp"] = gin.H{"servers": gin.H{"fixture": gin.H{
		"type": "local", "protocol": "legacy", "codemode": false,
		"command": []string{"python3", script}, "environment": gin.H{"FIXTURE_RESULT": mcpMarker},
	}}}
	cfg["permissions"] = []gin.H{
		{"action": "read", "resource": "sample.txt", "effect": "allow"},
		{"action": "read", "resource": "denied.txt", "effect": "deny"},
		{"action": "subagent", "resource": "general", "effect": "allow"},
		{"action": "fixture_lookup", "resource": "*", "effect": "allow"},
	}
	b, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "opencode.json"), b, 0600))
	cmd := exec.CommandContext(ctx, "opencode", "--standalone", "run", "--model", "fixture/coder", "Read sample.txt and return its contents.")
	cmd.Dir = dir
	// No inherited provider keys, session, CLI auth, or user configuration.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_CONFIG_HOME=" + dir + "/config", "XDG_DATA_HOME=" + dir + "/data", "XDG_CACHE_HOME=" + dir + "/cache", "XDG_STATE_HOME=" + dir + "/state", "NO_PROXY=127.0.0.1,localhost"}
	cmd.Env = append(cmd.Env, "SUB2API_KEY=fixture")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), marker)
	require.Len(t, observed, 1, "model fixture did not receive the file via tool result")
	require.Len(t, permissionDenied, 1, "OpenCode did not return the permission error under the original tool call ID")
	select {
	case <-children:
	case <-ctx.Done():
		t.Fatal("two independent child sessions did not reach the gateway concurrently")
	}
}
