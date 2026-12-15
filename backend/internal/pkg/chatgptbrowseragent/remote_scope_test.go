package chatgptbrowseragent

import "testing"

func TestRemoteFramesInheritAuthenticatedSessionScope(t *testing.T) {
	scope := remoteFrame{AgentID: "agent-1", AccountID: 42, ProfileID: "work"}
	tests := []struct {
		name  string
		frame remoteFrame
	}{
		{"response", remoteFrame{Type: "response", RequestID: "request-1", EventType: "chunk"}},
		{"result", remoteFrame{Type: "result", RequestID: "request-1"}},
		{"identity required", remoteFrame{Type: "identity_required", ErrorCode: CodeIdentityMismatch}},
		{"identity unavailable", remoteFrame{Type: "identity_unavailable", Nonce: "nonce"}},
		{"identity received", remoteFrame{Type: "identity_received"}},
		{"heartbeat", remoteFrame{Type: "heartbeat"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			frame := remoteScopeFrame(tc.frame, scope)
			if frame.AgentID != scope.AgentID || frame.AccountID != scope.AccountID || frame.ProfileID != scope.ProfileID {
				t.Fatalf("frame scope was not bound: %#v", frame)
			}
			if frame.Type != tc.frame.Type || frame.RequestID != tc.frame.RequestID || frame.EventType != tc.frame.EventType {
				t.Fatalf("frame payload changed while binding scope: %#v", frame)
			}
		})
	}
}
