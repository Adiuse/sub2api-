package service

import (
	"net/http"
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
		// V5 allowed a legacy pinned marker without a saved UA. Such records did
		// not define a manual outbound identity; runtime resolution fell back to
		// the account credential/global policy. Preserve that behavior.
		rawUA, hasSavedUA := extra[manualOpenAIClientUAKey]
		if !hasSavedUA {
			return nil
		}
		if savedUA, ok := rawUA.(string); ok && strings.TrimSpace(savedUA) == "" {
			return nil
		}
		// When a legacy UA exists, validate it and ensure structured fields (if
		// present) describe that same saved identity.
		ua, err := validateLegacyOpenAICodexUserAgent(rawUA)
		if err != nil {
			return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy pinned OpenAI Codex profiles must include a valid saved User-Agent.")
		}
		client := registeredDeviceProfileString(profile, "client")
		hasDeviceTuple := registeredDeviceProfileString(profile, "os") != "" ||
			registeredDeviceProfileString(profile, "osVersion") != "" ||
			registeredDeviceProfileString(profile, "architecture") != "" ||
			registeredDeviceProfileString(profile, "terminal") != ""
		if client != "" {
			adapter, ok := openAIClientIdentityAdapterFor(client)
			if !ok || adapter.validatePinnedUserAgent(profile, ua) != nil {
				return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy pinned User-Agent does not match a supported saved Codex profile.")
			}
		} else if hasDeviceTuple {
			return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy pinned device fields require an explicit supported client type.")
		}
		return nil
	case "latest":
		// Resolve the client-specific schema through the registered adapter.
	default:
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Unsupported OpenAI Codex client-version mode.")
	}

	client := registeredDeviceProfileString(profile, "client")
	adapter, ok := openAIClientIdentityAdapterFor(client)
	if !ok {
		return apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Unsupported OpenAI client type.")
	}
	if err := adapter.validateProfile(profile); err != nil {
		return apperrors.BadRequest(
			"INVALID_OPENAI_DEVICE_PROFILE",
			"Unsupported OpenAI Codex device profile. Select a supported client, operating system, architecture, and terminal combination.",
		)
	}
	return nil
}

func validateLegacyOpenAICodexUserAgent(raw any) (string, error) {
	ua, ok := raw.(string)
	if !ok {
		return "", apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy OpenAI Codex User-Agent must be a string.")
	}
	for _, r := range ua {
		if r < 0x20 || r > 0x7e {
			return "", apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy OpenAI Codex User-Agent contains unsupported characters.")
		}
	}
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return "", apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy OpenAI Codex User-Agent is required.")
	}
	if _, _, ok := openai.PairCodexClientIdentity(ua); !ok ||
		NormalizeCodexClientVersion(openai.CodexUserAgentVersion(ua)) == "" {
		return "", apperrors.BadRequest("INVALID_OPENAI_DEVICE_PROFILE", "Legacy OpenAI Codex User-Agent is not a supported Codex identity.")
	}
	return ua, nil
}

// An administrator-selected manual profile is authoritative for outbound
// client identity; it never replaces the account's authentication or isolation.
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

	client := registeredDeviceProfileString(profile, "client")
	adapter, ok := openAIClientIdentityAdapterFor(client)
	if !ok {
		return "", true
	}
	ua, err := adapter.buildProfileUserAgent(profile)
	if err != nil {
		return "", true
	}
	return ua, true
}

func registeredDeviceProfileString(profile map[string]any, key string) string {
	value, _ := profile[key].(string)
	return strings.TrimSpace(value)
}

// configuredOpenAICodexIdentityUA resolves an explicitly stored per-account
// identity. The bool distinguishes an explicit auto profile (which intentionally
// delegates to the configured automatic identity policy) from no stored profile.
func (a *Account) configuredOpenAICodexIdentityUA() (string, bool, error) {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return "", false, nil
	}
	if _, exists := a.Extra[registeredDeviceKey]; exists {
		if err := validateOpenAICodexDeviceProfileForAccount(a.Platform, a.Type, a.Extra); err != nil {
			return "", true, apperrors.New(http.StatusInternalServerError, "INVALID_STORED_OPENAI_DEVICE_PROFILE", "The stored OpenAI Codex profile is invalid. Update the account profile before retrying.")
		}
		profile, ok := a.Extra[registeredDeviceKey].(map[string]any)
		if !ok {
			return "", true, apperrors.New(http.StatusInternalServerError, "INVALID_STORED_OPENAI_DEVICE_PROFILE", "The stored OpenAI Codex profile is invalid. Update the account profile before retrying.")
		}
		if registeredDeviceProfileString(profile, "mode") == "auto" {
			return "", true, nil
		}
		versionMode := registeredDeviceProfileString(profile, "clientVersionMode")
		if versionMode == "" || versionMode == "pinned" {
			rawUA, hasSavedUA := a.Extra[manualOpenAIClientUAKey]
			if !hasSavedUA {
				return "", false, nil
			}
			if savedUA, ok := rawUA.(string); ok && strings.TrimSpace(savedUA) == "" {
				return "", false, nil
			}
		}
		ua := a.manualOpenAIClientUA()
		if ua == "" {
			return "", true, apperrors.New(http.StatusInternalServerError, "INVALID_STORED_OPENAI_DEVICE_PROFILE", "The stored OpenAI Codex profile could not be resolved. Update the account profile before retrying.")
		}
		return ua, true, nil
	}
	if raw, exists := a.Extra[manualOpenAIClientUAKey]; exists {
		if value, ok := raw.(string); ok && strings.TrimSpace(value) == "" {
			return "", false, nil
		}
		ua, err := validateLegacyOpenAICodexUserAgent(raw)
		if err != nil {
			return "", true, apperrors.New(http.StatusInternalServerError, "INVALID_STORED_OPENAI_DEVICE_PROFILE", "The stored OpenAI Codex User-Agent is invalid. Update the account profile before retrying.")
		}
		return ua, true, nil
	}
	return "", false, nil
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
