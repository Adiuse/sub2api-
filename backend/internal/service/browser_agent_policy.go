package service

import "context"

// BrowserAgentPolicy is installed by API key authentication, never from a
// caller-supplied account or session ID. Keep the pin even with tools disabled.
type BrowserAgentPolicy struct {
	AccountID  int64
	LocalTools bool
}

type browserAgentPolicyKey struct{}

func WithBrowserAgentPolicy(ctx context.Context, policy BrowserAgentPolicy) context.Context {
	return context.WithValue(ctx, browserAgentPolicyKey{}, policy)
}

func browserAgentPolicy(ctx context.Context) (BrowserAgentPolicy, bool) {
	if ctx == nil {
		return BrowserAgentPolicy{}, false
	}
	policy, ok := ctx.Value(browserAgentPolicyKey{}).(BrowserAgentPolicy)
	return policy, ok
}
