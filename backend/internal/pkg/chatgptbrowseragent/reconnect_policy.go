package chatgptbrowseragent

import (
	"errors"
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
	open                       bool
}

func normalizeReconnectConfig(config *RemoteConfig) error {
	if config.ReconnectMin == 0 {
		config.ReconnectMin = time.Second
	}
	if config.ReconnectMax == 0 {
		config.ReconnectMax = 30 * time.Second
	}
	if config.ReconnectFailureBudget == 0 {
		config.ReconnectFailureBudget = defaultFailureBudget
	}
	if config.ReconnectCooldown == 0 {
		config.ReconnectCooldown = defaultCooldown
	}
	if config.ReconnectMin <= 0 || config.ReconnectMax < config.ReconnectMin ||
		config.ReconnectMax > 2*time.Minute || config.ReconnectFailureBudget < 1 ||
		config.ReconnectFailureBudget > 1000 || config.ReconnectCooldown <= 0 ||
		config.ReconnectCooldown > 10*time.Minute {
		return errors.New("invalid browser agent reconnect policy")
	}
	return nil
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
	p.open = false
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
	if base >= p.maximum-base {
		p.next = p.maximum
	} else {
		p.next = base * 2
	}
	if err.Code == CodeRateLimited && err.RetryAfter == 0 {
		delay = max(delay, p.maximum)
	}
	circuit := p.open || p.failures >= p.budget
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
	p.open = circuit
	return max(delay, err.RetryAfter), circuit
}
