//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestBrowserAgentLocalToolsPolicy(t *testing.T) {
	account := &Account{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent}
	svc := &OpenAIGatewayService{browserAgentService: &BrowserAgentService{}}
	for _, tc := range []struct {
		name    string
		id      int64
		enabled bool
		body    string
		status  int
	}{
		{"disabled", 71, false, `{"tools":[{}]}`, 400},
		{"wrong account", 72, true, `{}`, 503},
		{"ambiguous", 71, true, `{"tools":[],"TOOLS":[]}`, 400},
		{"offline", 71, true, `{"model":"fixture","input":"hello"}`, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithBrowserAgentPolicy(t.Context(), BrowserAgentPolicy{tc.id, tc.enabled})
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
			_, err := svc.ForwardChatGPTWebResponses(ctx, c, account, []byte(tc.body), "")
			require.Error(t, err)
			require.Equal(t, tc.status, w.Code)
			if tc.name == "offline" {
				var retry *UpstreamFailoverError
				require.NotErrorAs(t, err, &retry)
			}
		})
	}
}

func TestBrowserAgentParallelResults(t *testing.T) {
	body := `{"model":"fixture","input":"test","tools":[{"type":"function","name":"read"}],"parallel_tool_calls":true}`
	input, err := parseChatGPTWebResponses([]byte(body))
	require.NoError(t, err)
	envelope := `{"type":"function_call","calls":[{"name":"read","arguments":{}},{"name":"read","arguments":{}}]}`
	result, err := input.compatibility.parse("fixture", envelope)
	require.NoError(t, err)
	require.Len(t, result.calls, 2)
	first, second := result.calls[0].ID, result.calls[1].ID
	require.NotEqual(t, first, second)
	items := []gin.H{
		{"type": "function_call", "call_id": first, "name": "read", "arguments": "{}"},
		{"type": "function_call", "call_id": second, "name": "read", "arguments": "{}"},
		{"type": "function_call_output", "call_id": second, "output": "permission denied"},
		{"type": "function_call_output", "call_id": first, "output": "allowed"},
	}
	parse := func(history []gin.H) error {
		b, err := json.Marshal(gin.H{"model": "fixture", "input": history})
		require.NoError(t, err)
		_, err = parseChatGPTWebResponses(b)
		return err
	}
	require.NoError(t, parse(items))
	require.Error(t, parse(items[:3]))
	require.Error(t, parse(append(items, items[3])))
	input, err = parseChatGPTWebResponses([]byte(strings.Replace(body, ":true", ":false", 1)))
	require.NoError(t, err)
	_, err = input.compatibility.parse("fixture", envelope)
	require.Error(t, err)
}

func TestBrowserAgentLocalToolsErrorAfterQueueHeartbeat(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx := WithBrowserAgentPolicy(c.Request.Context(), BrowserAgentPolicy{AccountID: 42, LocalTools: true})
	c.Header("Content-Type", "text/event-stream")
	_, err := c.Writer.WriteString(": waiting\n\n")
	require.NoError(t, err)
	require.ErrorIs(t, finishWebDispatchError(ctx, c, errBrowserAgentBusy), errBrowserAgentBusy)
	require.Contains(t, w.Body.String(), "event: error\n")
	require.Contains(t, w.Body.String(), `"type":"error"`)
	require.Contains(t, w.Body.String(), `"sequence_number":0`)
	require.NotContains(t, w.Body.String(), "response.completed")
}

func TestBrowserAgentToolsCaptureConnectionBeforeConversion(t *testing.T) {
	first := &browserAgentSession{accountID: 42}
	agent := &BrowserAgentService{sessions: map[int64]*browserAgentSession{42: first}}
	svc := &OpenAIGatewayService{browserAgentService: agent}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := WithBrowserAgentPolicy(t.Context(), BrowserAgentPolicy{AccountID: 42, LocalTools: true})
	ctx, _, err := svc.checkAgentContent(ctx, c, &Account{ID: 42}, []byte(`{"input":"test"}`))
	require.NoError(t, err)
	agent.sessions[42] = &browserAgentSession{accountID: 42}
	err = agent.Execute(ctx, 42, chatgptbrowseragent.OperationModelsList, nil, func(chatgptbrowseragent.ResponseEvent) error { return nil })
	require.ErrorContains(t, err, "session changed")
}

func TestBrowserAgentToolsUnavailableAccountDoesNotUseHealthyPeer(t *testing.T) {
	ctx := WithBrowserAgentPolicy(t.Context(), BrowserAgentPolicy{AccountID: 42, LocalTools: true})
	other := &Account{ID: 99, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Status: StatusActive, Schedulable: true}
	peer := &browserAgentSession{accountID: 99}
	peer.ready.Store(true)
	peer.lastBeat.Store(time.Now().UnixNano())
	svc := &OpenAIGatewayService{browserAgentService: &BrowserAgentService{sessions: map[int64]*browserAgentSession{99: peer}}}
	scheduler := &defaultOpenAIAccountScheduler{service: svc}
	allowed, reason := scheduler.isAccountRequestCompatibleReason(ctx, other, OpenAIAccountScheduleRequest{RequiredCapability: OpenAIEndpointCapabilityChatGPTWeb})
	require.False(t, allowed)
	require.Equal(t, "browser_agent_account_pin", reason)
	require.Equal(t, reason, openAICompatibleAccountEligibilityFailureReasonBeforeProfit(ctx, other, PlatformOpenAI, "fixture", false, OpenAIEndpointCapabilityChatGPTWeb))
	missing := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent}
	_, err := svc.FetchChatGPTWebModels(ctx, missing)
	require.Error(t, err)
	_, err = svc.FetchChatGPTWebModels(ctx, other)
	require.Error(t, err)
	require.Empty(t, peer.pending)
}

// The peer supplies catalog and model text only. The production gateway
// performs admission, WSS dispatch, SSE parsing, validation and API writing.
func TestBrowserAgentLocalToolsRoundTrip(t *testing.T) {
	for _, endpoint := range []string{"chat", "responses"} {
		for _, streaming := range []bool{false, true} {
			name := endpoint + map[bool]string{true: "/stream", false: "/unary"}[streaming]
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				ctx = WithBrowserAgentPolicy(ctx, BrowserAgentPolicy{42, true})
				opened := make(chan *websocket.Conn, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var upgrader websocket.Upgrader
					conn, err := upgrader.Upgrade(w, r, nil)
					if err == nil {
						opened <- conn
					}
				}))
				defer server.Close()
				client, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
				if resp != nil {
					defer func() { _ = resp.Body.Close() }()
				}
				require.NoError(t, err)
				defer func() { _ = client.Close() }()
				deadline, _ := ctx.Deadline()
				require.NoError(t, client.SetReadDeadline(deadline))
				session := &browserAgentSession{conn: <-opened, accountID: 42, agentID: "fixture", profileID: "test", closed: make(chan struct{}), pending: make(map[string]chan browserAgentFrame)}
				defer session.close()
				session.ready.Store(true)
				session.lastBeat.Store(time.Now().UnixNano())
				svc := &OpenAIGatewayService{browserAgentService: &BrowserAgentService{sessions: map[int64]*browserAgentSession{42: session}}}
				account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent}
				tool := gin.H{"name": "read", "parameters": gin.H{"type": "object", "properties": gin.H{"tools": gin.H{"type": "string"}}, "required": []string{"tools"}}}
				user := gin.H{"role": "user", "content": "read the fixture"}
				request := gin.H{"model": "fixture", "stream": streaming}
				if endpoint == "chat" {
					request["messages"] = []gin.H{user}
					request["tools"] = []gin.H{{"type": "function", "function": tool}}
				} else {
					tool["type"] = "function"
					request["input"] = []gin.H{user}
					request["tools"] = []gin.H{tool}
				}
				turn := func(envelope string) string {
					body, err := json.Marshal(request)
					require.NoError(t, err)
					w := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(w)
					c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
					done := make(chan error, 1)
					go func() {
						var err error
						if endpoint == "chat" {
							_, err = svc.ForwardChatGPTWeb(ctx, c, account, body, "")
						} else {
							_, err = svc.ForwardChatGPTWebResponses(ctx, c, account, body, "")
						}
						done <- err
					}()
					for _, op := range []chatgptbrowseragent.OperationID{chatgptbrowseragent.OperationModelsList, chatgptbrowseragent.OperationConversationCreate} {
						var frame browserAgentFrame
						require.NoError(t, client.ReadJSON(&frame))
						require.Equal(t, string(op), frame.OperationID)
						require.Equal(t, int64(42), frame.AccountID)
						data := `{"models":[{"slug":"fixture"}]}`
						if op == chatgptbrowseragent.OperationConversationCreate {
							raw, err := base64.StdEncoding.DecodeString(frame.BodyBase64)
							require.NoError(t, err)
							var wire map[string]json.RawMessage
							require.NoError(t, json.Unmarshal(raw, &wire))
							require.NotContains(t, wire, "tools")
							require.Contains(t, string(wire["messages"]), "Allowed functions")
							if strings.Contains(envelope, "fixture answer") {
								require.Contains(t, string(wire["messages"]), "fixture result")
							}
							data = webLocalFixture(envelope)
						}
						for _, reply := range []browserAgentFrame{{Type: "response", EventType: "headers", Status: 200}, {Type: "response", EventType: "chunk", Data: data}, {Type: "result"}} {
							reply.RequestID = frame.RequestID
							require.True(t, session.deliver(reply))
						}
					}
					require.NoError(t, <-done)
					require.Equal(t, 200, w.Code)
					require.Equal(t, "local", w.Header().Get("X-Sub2API-Web-Compatibility"))
					return w.Body.String()
				}
				out := turn(`{"type":"function_call","calls":[{"name":"read","arguments":{"tools":"sample.txt"}}]}`)
				id := regexp.MustCompile(`call_[0-9a-f]{32}`).FindString(out)
				require.NotEmpty(t, id)
				args := `{"tools":"sample.txt"}`
				if endpoint == "chat" {
					request["messages"] = []gin.H{user, {"role": "assistant", "content": nil, "tool_calls": []gin.H{{"type": "function", "id": id, "function": gin.H{"name": "read", "arguments": args}}}}, {"role": "tool", "tool_call_id": id, "content": "fixture result"}}
				} else {
					request["input"] = []gin.H{user, {"type": "function_call", "call_id": id, "name": "read", "arguments": args}, {"type": "function_call_output", "call_id": id, "output": "fixture result"}}
				}
				require.Contains(t, turn(`{"type":"message","content":"fixture answer"}`), "fixture answer")
			})
		}
	}
}
