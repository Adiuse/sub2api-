package service

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"testing"
	"time"
)

func TestBrowserAgentPairingTTLAndRejectionReasons(t *testing.T) {
	if browserAgentPairingTTL != 15*time.Minute {
		t.Fatalf("unexpected pairing TTL: %s", browserAgentPairingTTL)
	}
	now := time.Now()
	good := make([]byte, 32)
	bad := append([]byte(nil), good...)
	bad[0] = 1
	for _, tc := range []struct {
		name     string
		supplied []byte
		expiry   time.Time
		attempts int
		profile  string
		match    bool
		want     string
	}{
		{"valid", good, now.Add(browserAgentPairingTTL), 0, "expected", true, ""},
		{"still valid after five minutes", good, now.Add(10 * time.Minute), 0, "expected", true, ""},
		{"exact expiry", good, now, 0, "expected", true, chatgptbrowseragent.ReasonPairingExpired},
		{"expired", good, now.Add(-time.Second), 0, "expected", true, chatgptbrowseragent.ReasonPairingExpired},
		{"locked", good, now.Add(time.Minute), 5, "expected", true, chatgptbrowseragent.ReasonPairingLocked},
		{"wrong profile", good, now.Add(time.Minute), 0, "other", true, chatgptbrowseragent.ReasonPairingProfileMismatch},
		{"wrong settings", good, now.Add(time.Minute), 0, "expected", false, chatgptbrowseragent.ReasonPairingSettingsMismatch},
		{"bad hash masks details", bad, now.Add(-time.Hour), 5, "other", false, chatgptbrowseragent.ReasonPairingInvalid},
		{"malformed hash", nil, now.Add(time.Minute), 0, "expected", true, chatgptbrowseragent.ReasonPairingInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := browserAgentPairingRejection(now, tc.expiry, tc.attempts, "expected", tc.profile, good, tc.supplied, tc.match)
			if got != tc.want {
				t.Fatalf("want %q got %q", tc.want, got)
			}
		})
	}
}
