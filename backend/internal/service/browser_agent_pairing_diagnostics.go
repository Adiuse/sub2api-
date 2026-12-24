package service

import (
	"crypto/subtle"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
)

const browserAgentPairingTTL = 15 * time.Minute

// Only an exact matching bearer code may receive a more specific diagnostic.
// Never expose profile names, timestamps, account IDs, hashes or raw errors.
func browserAgentPairingRejection(now, expiresAt time.Time, failedAttempts int, profile, requested string, storedHash, suppliedHash []byte, settingsMatch bool) string {
	switch {
	case len(storedHash) != 32 || len(suppliedHash) != 32 || subtle.ConstantTimeCompare(storedHash, suppliedHash) != 1:
		return chatgptbrowseragent.ReasonPairingInvalid
	case !now.Before(expiresAt):
		return chatgptbrowseragent.ReasonPairingExpired
	case failedAttempts >= 5:
		return chatgptbrowseragent.ReasonPairingLocked
	case profile != requested:
		return chatgptbrowseragent.ReasonPairingProfileMismatch
	case !settingsMatch:
		return chatgptbrowseragent.ReasonPairingSettingsMismatch
	default:
		return ""
	}
}
