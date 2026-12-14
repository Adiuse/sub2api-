package chatgptbrowseragent

import (
	"math/rand/v2"
	"time"
)

const (
	defaultFailureBudget = 5
	defaultCooldown      = time.Minute
	stableReadyDuration  = time.Minute
)

type reconnectPolicy struct {
	minimum, maximum, cooldown time.Duration
	budget, failures           int
	next                       time.Duration
}

func newReconnectPolicy(config RemoteConfig) reconnectPolicy {
	return reconnectPolicy{
		minimum: config.ReconnectMin, maximum: config.ReconnectMax,
		cooldown: config.ReconnectCooldown, budget: config.ReconnectFailureBudget,
		next: config.ReconnectMin,
	}
}

func boundedJitter(low, high time.Duration) time.Duration {
	if high <= low {
		return low
	}
	// Non-security-sensitive timing distribution.
	return low + time.Duration(rand.Int64N(int64(high-low)+1)) // #nosec G404 -- reconnect timing only
}

func (p *reconnectPolicy) reset() {
	p.failures = 0
	p.next = p.minimum
}

// failure returns the next delay and whether the circuit is open. The next
// connection attempt after a cooldown is the half-open probe.
func (p *reconnectPolicy) failure(err *ConnectionError, stable bool, jitter func(time.Duration, time.Duration) time.Duration) (time.Duration, bool) {
	if stable {
		p.reset()
	}
	p.failures++
	base := p.next
	low := max(p.minimum, base-base/5)
	high := min(p.maximum, base+base/5)
	delay := min(high, max(low, jitter(low, high)))
	if base >= p.maximum/2 {
		p.next = p.maximum
	} else {
		p.next = base * 2
	}
	circuit := p.failures >= p.budget
	if circuit {
		p.failures = 0
		delay = max(delay, p.cooldown)
	}
	if err.Code == CodeIdentityMismatch || err.Code == CodeInteractionRequired {
		// Keep the browser available for manual interaction. A subsequent
		// connection must pass the normal identity/confirmation gates.
		delay = max(delay, p.cooldown)
		circuit = true
	}
	return max(delay, err.RetryAfter), circuit
}
