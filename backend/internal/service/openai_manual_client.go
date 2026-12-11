package service

import (
	"strings"

	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

const (
	manualOpenAIClientUAKey = "openai_manual_client_ua"
	registeredDeviceKey     = "local_registered_device_v1"
)

// OpenAICodexDeviceProfile is one exact OS/architecture/terminal combination
// already represented by this repository's Codex identity fixtures.
type OpenAICodexDeviceProfile struct {
	ID           string `json:"id"`
	OS           string `json:"os"`
	OSVersion    string `json:"os_version"`
	Architecture string `json:"architecture"`
	Terminal     string `json:"terminal"`
}

// Keep combinations, not independent value lists: independently valid values
// can still form a device fingerprint that the project has never observed.
// The tuples below are drawn from the repository's existing Codex identity,
// request-normalization, version-sync, and manual-client test fixtures.
var supportedOpenAICodexDeviceProfiles = []OpenAICodexDeviceProfile{
	{ID: "ubuntu-22-4-x86_64-xterm", OS: "Ubuntu", OSVersion: "22.4.0", Architecture: "x86_64", Terminal: "xterm-256color"},
	{ID: "windows-11-x86_64-windows-terminal", OS: "Windows", OSVersion: "11", Architecture: "x86_64", Terminal: "WindowsTerminal"},
	{ID: "macos-15-1-arm64-iterm-app", OS: "Mac OS X", OSVersion: "15.1.0", Architecture: "arm64", Terminal: "iTerm.app"},
	{ID: "macos-14-arm64-iterm", OS: "Mac OS X", OSVersion: "14.0", Architecture: "arm64", Terminal: "iTerm"},
	{ID: "ubuntu-22-4-x86_64-screen", OS: "Ubuntu", OSVersion: "22.4.0", Architecture: "x86_64", Terminal: "screen"},
	{ID: "linux-6-8-x86_64-no-terminal", OS: "Linux", OSVersion: "6.8", Architecture: "x86_64", Terminal: ""},
}

// OpenAICodexDeviceProfiles returns a copy of the supported device-profile
// catalogue. The admin UI consumes this same catalogue; it must not invent
// additional combinations on its own.
func OpenAICodexDeviceProfiles() []OpenAICodexDeviceProfile {
	return append([]OpenAICodexDeviceProfile(nil), supportedOpenAICodexDeviceProfiles...)
}

func isSupportedOpenAICodexDeviceProfile(osName, osVersion, architecture, terminal string) bool {
	for _, profile := range supportedOpenAICodexDeviceProfiles {
		if profile.OS == osName &&
			profile.OSVersion == osVersion &&
			profile.Architecture == architecture &&
			profile.Terminal == terminal {
			return true
		}
	}
	return false
}

// validateOpenAICodexDeviceProfileForAccount rejects unsupported new-style
// profiles at the account API boundary. Legacy pinned profiles remain readable.
func validateOpenAICodexDeviceProfileForAccount(platform, accountType string, extra map[string]any) error {
	if platform != PlatformOpenAI || accountType != AccountTypeOAuth || extra == nil {
		return nil
	}
	rawProfile, exists := extra[registeredDeviceKey]
	if !exists {
		return nil
	}
	profile, ok := rawProfile.(map[string]any)
	if !ok {
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "OpenAI device profile must be an object.")
	}
	mode, _ := profile["mode"].(string)
	switch mode {
	case "":
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "OpenAI device profile mode is required.")
	case "auto":
		return nil
	case "manual":
		// Continue to the version-mode validation below.
	default:
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "OpenAI device profile mode must be auto or manual.")
	}
	versionMode, _ := profile["clientVersionMode"].(string)
	switch versionMode {
	case "", "pinned":
		// Legacy versioned User-Agents are kept readable for existing accounts.
		return nil
	case "latest":
		// New profiles must match the backend-owned catalogue.
	default:
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Unsupported OpenAI Codex client-version mode.")
	}

	client := registeredDeviceProfileString(profile, "client")
	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	if client != openai.CodexCLIOriginator ||
		!isSupportedOpenAICodexDeviceProfile(osName, osVersion, architecture, terminal) {
		return apperrors.BadRequest(
			"INVALID_OPENAI_DEVICE_PROFILE",
			"Unsupported OpenAI Codex device profile. Select a supported client, operating system, architecture, and terminal combination.",
		)
	}
	return nil
}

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
	switch mode {
	case "auto":
		// An explicit auto selection must disable any stale legacy override.
		return "", true
	case "manual":
		// Continue below.
	default:
		// A present but malformed profile is authoritative; do not resurrect
		// a legacy User-Agent from a separate field.
		return "", true
	}

	versionMode, _ := profile["clientVersionMode"].(string)
	switch versionMode {
	case "latest":
		// Resolve the current server version for each outbound request.
	case "", "pinned":
		// Old profiles stored the versioned User-Agent in the legacy key.
		return "", false
	default:
		return "", true
	}

	// A latest-version profile is authoritative. If its exact tuple is not in
	// the project catalogue, do not fall back to a stale legacy User-Agent.
	client := registeredDeviceProfileString(profile, "client")
	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	if client != openai.CodexCLIOriginator ||
		!isSupportedOpenAICodexDeviceProfile(osName, osVersion, architecture, terminal) {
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
