package chatgptbrowseragent

import "testing"

func TestRemoteResponseFramesCarryAuthenticatedSessionScope(t *testing.T) {
	scope := remoteFrame{AgentID: "agent-1", AccountID: 42, ProfileID: "work"}
	frame := remoteScopeFrame(remoteFrame{
		Type: "response", RequestID: "request-1", EventType: "chunk",
	}, scope)
	if frame.AgentID != scope.AgentID || frame.AccountID != scope.AccountID || frame.ProfileID != scope.ProfileID {
		t.Fatalf("response scope was not bound: %#v", frame)
	}
	if frame.RequestID != "request-1" || frame.EventType != "chunk" {
		t.Fatalf("response payload changed while binding scope: %#v", frame)
	}
}
