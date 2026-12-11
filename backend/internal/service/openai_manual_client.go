package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

const (
	manualOpenAIClientUAKey = "openai_manual_client_ua"
	registeredDeviceKey     = "local_registered_device_v1"
)

// An administrator's explicit client configuration is a candidate for the
// existing identity resolver, not a replacement for authentication or isolation.
func (a *Account) manualOpenAIClientUA() string {
	if a == nil || !a.IsOpenAIOAuth() {
		return ""
	}
	if ua, handled := a.manualOpenAIClientUAFromProfile(); handled {
		return ua
	}
	raw := a.GetExtraString(manualOpenAIClientUAKey)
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

// manualOpenAIClientUAFromProfile builds the latest-version profile at request
// time. The version comes from the same canonical resolver used for outbound
// headers, so a saved device profile cannot pin a stale User-Agent version.
func (a *Account) manualOpenAIClientUAFromProfile() (string, bool) {
	if a == nil || a.Extra == nil {
		return "", false
	}
	profile, ok := a.Extra[registeredDeviceKey].(map[string]any)
	if !ok {
		return "", false
	}
	mode, _ := profile["mode"].(string)
	versionMode, _ := profile["clientVersionMode"].(string)
	if mode != "manual" || versionMode != "latest" {
		return "", false
	}

	// A latest-version profile is authoritative. If any selected value is
	// unsupported, do not fall back to a possibly stale legacy User-Agent.
	client := registeredDeviceProfileString(profile, "client")
	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	if client != openai.CodexCLIOriginator {
		return "", true
	}
	switch osName + "|" + osVersion {
	case "Ubuntu|22.4.0", "Linux|6.8", "Mac OS X|14.0":
	default:
		return "", true
	}
	switch architecture {
	case "x86_64", "arm64":
	default:
		return "", true
	}
	switch terminal {
	case "", "xterm-256color", "iTerm", "screen":
	default:
		return "", true
	}

	version := NormalizeCodexClientVersion(CodexCanonicalClientVersion())
	if version == "" || CompareVersions(version, codexUpstreamMinVersion) < 0 {
		return "", true
	}
	ua := client + "/" + version + " (" + osName + " " + osVersion + "; " + architecture + ")"
	if terminal != "" {
		ua += " " + terminal
	}
	if _, _, valid := openai.PairCodexClientIdentity(ua); !valid {
		return "", true
	}
	return ua, true
}

func registeredDeviceProfileString(profile map[string]any, key string) string {
	value, _ := profile[key].(string)
	return strings.TrimSpace(value)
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
