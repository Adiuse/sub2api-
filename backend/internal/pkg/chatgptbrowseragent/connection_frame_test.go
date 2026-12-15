package chatgptbrowseragent

import (
	"errors"
	"testing"
)

func TestDecodeConnectionFrameRejectsUnknownAndAmbiguousFields(t *testing.T) {
	valid := `{"type":"heartbeat","agent_id":"agent-1","account_id":42,"profile_id":"work"}`
	var frame remoteFrame
	if err := DecodeConnectionFrame([]byte(valid), &frame); err != nil {
		t.Fatalf("valid known frame rejected: %v", err)
	}
	cases := []struct {
		name string
		body string
	}{
		{"unknown top-level field", `{"type":"heartbeat","unexpected":true}`},
		{"unknown nested field", `{"type":"identity","identity":{"id":"user-1","unexpected":"secret"}}`},
		{"case-folded nested duplicate", `{"type":"identity","identity":{"id":"user-1","ID":"user-2"}}`},
		{"case-folded duplicate", `{"type":"heartbeat","TYPE":"pong"}`},
		{"trailing JSON object", `{"type":"heartbeat"}{}`},
		{"non-object frame", `["heartbeat"]`},
		{"null type", `{"type":null}`},
		{"empty type", `{"type":" "}`},
		{"invalid encoding", "{\"type\":\"heartbeat\",\"agent_id\":\"\xff\"}"},
		{"missing type", `{"agent_id":"agent-1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got remoteFrame
			if err := DecodeConnectionFrame([]byte(tc.body), &got); err == nil {
				t.Fatal("invalid protocol frame was accepted")
			}
		})
	}
}

func TestMalformedConnectionFrameIsTerminalProtocolIncompatibility(t *testing.T) {
	var frame remoteFrame
	err := DecodeConnectionFrame([]byte(`{"type":"heartbeat","unexpected":true}`), &frame)
	var connectionErr *ConnectionError
	if !errors.As(err, &connectionErr) || connectionErr.Code != CodeProtocolIncompatible {
		t.Fatalf("malformed protocol frame was not classified as terminal incompatibility: %v", err)
	}
}

func TestRemoteFrameRequiresNonEmptyType(t *testing.T) {
	if err := validateRemoteFrameType(remoteFrame{Type: "heartbeat"}); err != nil {
		t.Fatalf("valid frame type rejected: %v", err)
	}
	err := validateRemoteFrameType(remoteFrame{})
	var connectionErr *ConnectionError
	if !errors.As(err, &connectionErr) || connectionErr.Code != CodeProtocolIncompatible {
		t.Fatalf("empty frame type was not terminal protocol incompatibility: %v", err)
	}
}
