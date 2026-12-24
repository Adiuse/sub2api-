package dotconnector

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func testScope() Scope {
	return Scope{AgentID: "11111111-2222-4333-8444-555555555555", AccountID: 1, AdminID: 2, ProfileID: "test-profile", IdentityHash: [32]byte{1}, IdentityKeyVersion: "1", DotID: "synthetic-owner~synthetic-dot", RoomID: "synthetic-room"}
}
func testDigest(t *testing.T, payload string) [32]byte {
	t.Helper()
	d, err := Digest(bytes.Repeat([]byte{3}, 32), []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func TestScopeAndDigest(t *testing.T) {
	s := testScope()
	if !s.valid() {
		t.Fatal("valid scope rejected")
	}
	for _, mutate := range []func(*Scope){func(s *Scope) { s.AccountID = 0 }, func(s *Scope) { s.AdminID = 0 }, func(s *Scope) { s.ProfileID = "other@profile" }, func(s *Scope) { s.IdentityHash = [32]byte{} }, func(s *Scope) { s.IdentityKeyVersion = "" }, func(s *Scope) { s.RoomID = "" }, func(s *Scope) { s.DotID = "" }, func(s *Scope) { s.AgentID = "notuuid" }} {
		v := s
		mutate(&v)
		if v.valid() {
			t.Fatalf("invalid scope accepted: %+v", v)
		}
	}
	if _, err := Digest([]byte("short"), nil); err == nil {
		t.Fatal("accepted weak key")
	}
	if testDigest(t, "message") == testDigest(t, "other") {
		t.Fatal("different payload digest matched")
	}
	first := testDigest(t, "message")
	second := testDigest(t, "message")
	if first != second {
		t.Fatal("unstable digest")
	}
	if _, _, err := NewJournal(nil).Reserve(context.Background(), s, "request", testDigest(t, "message")); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
}
func TestTransitionsAndReplay(t *testing.T) {
	tests := []struct {
		name    string
		current Record
		obs     Observation
		allow   bool
	}{
		{"intent unknown", Record{State: Intent}, Observation{State: Unknown}, true},
		{"unknown retry forbidden", Record{State: Unknown}, Observation{State: Intent}, false},
		{"unknown reject forbidden", Record{State: Unknown}, Observation{State: Rejected}, false},
		{"intent reject", Record{State: Intent}, Observation{State: Rejected}, true},
		{"intent accepted missing receipt", Record{State: Intent}, Observation{State: Accepted}, false},
		{"unknown reconciled", Record{State: Unknown}, Observation{State: Accepted, MessageID: "m"}, true},
		{"unknown cannot complete", Record{State: Unknown}, Observation{State: Completed, MessageID: "m", EvidenceRef: "r"}, false},
		{"accepted replay", Record{State: Accepted, MessageID: "m"}, Observation{State: Accepted, MessageID: "m"}, true},
		{"receipt swap", Record{State: Accepted, MessageID: "m"}, Observation{State: Accepted, MessageID: "other"}, false},
		{"wrong task", Record{State: Accepted, MessageID: "m", TaskID: "t"}, Observation{State: Completed, MessageID: "m", TaskID: "other", EvidenceRef: "r"}, false},
		{"wrong message", Record{State: Accepted, MessageID: "m"}, Observation{State: Completed, MessageID: "other", EvidenceRef: "r"}, false},
		{"missing completion evidence", Record{State: Accepted, MessageID: "m"}, Observation{State: Completed, MessageID: "m"}, false},
		{"completion", Record{State: Accepted, MessageID: "m", TaskID: "t"}, Observation{State: Completed, MessageID: "m", TaskID: "t", EvidenceRef: "r"}, true},
		{"failure", Record{State: Accepted, MessageID: "m", TaskID: "t"}, Observation{State: Failed, MessageID: "m", TaskID: "t", EvidenceRef: "r"}, true},
		{"completed replay", Record{State: Completed, MessageID: "m", EvidenceRef: "r"}, Observation{State: Completed, MessageID: "m", EvidenceRef: "r"}, true},
		{"completed never downgraded", Record{State: Completed, MessageID: "m", EvidenceRef: "r"}, Observation{State: Accepted, MessageID: "m"}, false},
		{"malformed receipt", Record{State: Intent}, Observation{State: Accepted, MessageID: "\n"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := next(tc.current, tc.obs)
			if (err == nil) != tc.allow {
				t.Fatalf("allow=%v err=%v", tc.allow, err)
			}
		})
	}
}
