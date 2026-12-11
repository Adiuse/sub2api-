package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

// An administrator's explicit client configuration is a candidate for the
// existing identity resolver, not a replacement for authentication or isolation.
func (a *Account) manualOpenAIClientUA() string {
	if a == nil || !a.IsOpenAIOAuth() {
		return ""
	}
	raw := a.GetExtraString("openai_manual_client_ua")
	for _, r := range raw {
		if r < 0x20 || r > 0x7e {
			return ""
		}
	}
	ua := strings.TrimSpace(raw)
	if ua == "" {
		return ""
	}
	if _, _, ok := openai.PairCodexClientIdentity(ua); !ok {
		return ""
	}
	if NormalizeCodexClientVersion(openai.CodexUserAgentVersion(ua)) == "" {
		return ""
	}
	return ua
}

func (a *Account) manualOpenAIClientVersion() string {
	ua := a.manualOpenAIClientUA()
	if ua == "" {
		return ""
	}
	version := NormalizeCodexClientVersion(openai.CodexUserAgentVersion(ua))
	if version == "" || CompareVersions(version, codexUpstreamMinVersion) < 0 {
		return ""
	}
	return version
}
