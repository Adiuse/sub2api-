package service

import (
	"strings"
	"testing"
)

func TestBrowserAgentResponseFrameRequiresExactSessionScope(t *testing.T) {
	session := &browserAgentSession{agentID: "agent-1", accountID: 42, profileID: "work"}
	valid := browserAgentFrame{
		Type: "response", AgentID: "agent-1", AccountID: 42, ProfileID: "work",
		RequestID: "123e4567-e89b-12d3-a456-426614174000", EventType: "headers",
		Status: 200, Headers: map[string]string{"content-type": "text/event-stream"},
	}
	if !browserAgentFrameMatchesSession(valid, session) || !validBrowserAgentRequestFrame(valid) {
		t.Fatal("valid scoped response frame was rejected")
	}
	cases := []struct {
		name   string
		mutate func(*browserAgentFrame)
	}{
		{"wrong agent", func(f *browserAgentFrame) { f.AgentID = "other" }},
		{"wrong account", func(f *browserAgentFrame) { f.AccountID++ }},
		{"wrong profile", func(f *browserAgentFrame) { f.ProfileID = "other" }},
		{"malformed request id", func(f *browserAgentFrame) { f.RequestID = "../bad" }},
		{"unknown response event", func(f *browserAgentFrame) { f.EventType = "redirect" }},
		{"informational response status", func(f *browserAgentFrame) { f.Status = 101 }},
		{"header frame with body", func(f *browserAgentFrame) { f.Data = "unexpected" }},
		{"chunk frame with status", func(f *browserAgentFrame) { f.EventType = "chunk"; f.Status = 200 }},
		{"chunk frame with headers", func(f *browserAgentFrame) {
			f.EventType = "chunk"
			f.Status = 0
			f.Headers = map[string]string{"x": "y"}
		}},
		{"unapproved response header", func(f *browserAgentFrame) { f.Headers = map[string]string{"set-cookie": "secret"} }},
		{"response header injection", func(f *browserAgentFrame) {
			f.Headers = map[string]string{"content-type": "text/plain\r\nSet-Cookie: x"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := valid
			tc.mutate(&frame)
			if browserAgentFrameMatchesSession(frame, session) && validBrowserAgentRequestFrame(frame) {
				t.Fatal("invalid response frame was accepted")
			}
		})
	}
}

func TestBrowserAgentResultFrameRequiresTerminalShape(t *testing.T) {
	valid := browserAgentFrame{
		Type: "result", AgentID: "agent-1", AccountID: 42, ProfileID: "work",
		RequestID: "123e4567-e89b-12d3-a456-426614174000",
	}
	if !validBrowserAgentRequestFrame(valid) {
		t.Fatal("valid result frame rejected")
	}
	valid.Data = "late data"
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("result frame with trailing data accepted")
	}
	valid.Data = ""
	valid.Status = 700
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("result frame with invalid status accepted")
	}
	valid.Status = 0
	valid.ErrorCode = "unrecognized_internal_code"
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("result frame with unknown error code accepted")
	}
	valid.Status = 302
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("redirect status accepted as a terminal success")
	}
	valid.Status = 500
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("upstream failure without an error classification accepted")
	}
	valid.ErrorCode = "unrecognized_code"
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("unknown terminal error code accepted")
	}
	valid.ErrorCode = "rate_limited"
	if !validBrowserAgentRequestFrame(valid) {
		t.Fatal("known terminal error code rejected")
	}
	valid.Error = "bad\r\nmessage"
	if validBrowserAgentRequestFrame(valid) {
		t.Fatal("terminal error with control characters accepted")
	}
}

func TestBrowserAgentControlFramesRequireExactSessionScope(t *testing.T) {
	session := &browserAgentSession{agentID: "agent-1", accountID: 42, profileID: "work"}
	valid := browserAgentFrame{Type: "heartbeat", AgentID: "agent-1", AccountID: 42, ProfileID: "work"}
	if !browserAgentFrameMatchesSession(valid, session) {
		t.Fatal("valid heartbeat scope rejected")
	}
	for _, mutate := range []func(*browserAgentFrame){
		func(f *browserAgentFrame) { f.AgentID = "other" },
		func(f *browserAgentFrame) { f.AccountID++ },
		func(f *browserAgentFrame) { f.ProfileID = "other" },
		func(f *browserAgentFrame) { f.AgentID = "" },
	} {
		frame := valid
		mutate(&frame)
		if browserAgentFrameMatchesSession(frame, session) {
			t.Fatal("unscoped or cross-session heartbeat accepted")
		}
	}
}
func TestBrowserAgentInboundFrameBounds(t *testing.T) {
	valid := browserAgentFrame{
		Type: "identity", ErrorCode: "identity_mismatch", Error: "identity changed",
		Nonce: strings.Repeat("n", 43), Signature: strings.Repeat("s", 88),
		Identity: &browserAgentIdentity{ID: "user-1", Email: "user@example.com", Name: "User"},
	}
	if !validBrowserAgentInboundFrameBounds(valid) {
		t.Fatal("valid identity frame rejected")
	}
	cases := []struct {
		name   string
		mutate func(*browserAgentFrame)
	}{
		{"oversized error code", func(f *browserAgentFrame) { f.ErrorCode = strings.Repeat("x", 65) }},
		{"oversized error", func(f *browserAgentFrame) { f.Error = strings.Repeat("x", 513) }},
		{"oversized nonce", func(f *browserAgentFrame) { f.Nonce = strings.Repeat("x", 65) }},
		{"oversized signature", func(f *browserAgentFrame) { f.Signature = strings.Repeat("x", 129) }},
		{"oversized request ID", func(f *browserAgentFrame) { f.RequestID = strings.Repeat("x", 37) }},
		{"oversized pairing code", func(f *browserAgentFrame) { f.PairingCode = strings.Repeat("x", 129) }},
		{"oversized device token", func(f *browserAgentFrame) { f.AgentToken = strings.Repeat("x", 257) }},
		{"unexpected request body", func(f *browserAgentFrame) { f.BodyBase64 = "unexpected" }},
		{"oversized data", func(f *browserAgentFrame) { f.Data = strings.Repeat("x", (64<<10)+1) }},
		{"too many headers", func(f *browserAgentFrame) {
			f.Headers = map[string]string{"1": "", "2": "", "3": "", "4": "", "5": "", "6": "", "7": "", "8": "", "9": ""}
		}},
		{"oversized identity email", func(f *browserAgentFrame) { f.Identity.Email = strings.Repeat("x", 321) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := valid
			if valid.Identity != nil {
				identity := *valid.Identity
				frame.Identity = &identity
			}
			tc.mutate(&frame)
			if validBrowserAgentInboundFrameBounds(frame) {
				t.Fatal("oversized inbound frame was accepted")
			}
		})
	}
}

