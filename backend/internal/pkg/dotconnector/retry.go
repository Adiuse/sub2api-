package dotconnector

import "time"

// ReadFailure classifies a read-only observation. Only transient failures
// are retryable, and a rate limit is a hold for the same account, never an
// instruction to switch accounts. This helper never retries a write.
type ReadFailure uint8

const (
	Temporary ReadFailure = iota + 1
	RateLimited
	Unauthorized
	InteractionRequired
	Incompatible
)

// ReadRetryDelay returns a conservative delay, or false to stop. The caller
// must persist and enforce the hold before making any more requests. retryAfter
// is not capped (the upstream may impose a longer hold). attempt is 1-based.
func ReadRetryDelay(failure ReadFailure, attempt int, retryAfter, remaining time.Duration) (time.Duration, bool) {
	if attempt < 1 || attempt > 5 || remaining <= 0 || retryAfter < 0 {
		return 0, false
	}
	var start, capDelay time.Duration
	switch failure {
	case Temporary:
		start = 5 * time.Second
		capDelay = 2 * time.Minute
	case RateLimited:
		start = 30 * time.Second
		capDelay = 5 * time.Minute
	default:
		return 0, false
	}
	delay := start
	for i := 1; i < attempt; i++ {
		if delay >= capDelay-delay {
			delay = capDelay
			break
		}
		delay *= 2
	}
	if retryAfter > delay {
		delay = retryAfter
	}
	if delay >= remaining {
		return 0, false
	}
	return delay, true
}
