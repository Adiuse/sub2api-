package service

import (
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

// openAIClientIdentityAdapter owns one verified upstream client identity
// contract. Profiles are validated and converted by their adapter; callers do
// not assemble arbitrary outbound headers from frontend-provided strings.
type openAIClientIdentityAdapter interface {
	clientType() string
	validateProfile(profile map[string]any) error
	validatePinnedUserAgent(profile map[string]any, userAgent string) error
	buildProfileUserAgent(profile map[string]any) (string, error)
	resolveOutboundIdentity(candidateUA string, explicitAccountVersion ...string) codexOutboundIdentity
}

type codexCLIIdentityAdapter struct{}

func (codexCLIIdentityAdapter) clientType() string {
	return openai.CodexCLIOriginator
}

func (a codexCLIIdentityAdapter) validateProfile(profile map[string]any) error {
	client := registeredDeviceProfileString(profile, "client")
	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	if client != a.clientType() ||
		!isSupportedOpenAICodexDeviceProfile(osName, osVersion, architecture, terminal) {
		return errors.New("unsupported Codex CLI client/device profile")
	}
	return nil
}

func (a codexCLIIdentityAdapter) validatePinnedUserAgent(profile map[string]any, userAgent string) error {
	client := registeredDeviceProfileString(profile, "client")
	originator, _, ok := openai.PairCodexClientIdentity(userAgent)
	if !ok {
		return errors.New("legacy User-Agent is not a supported Codex identity")
	}
	if client != "" && (client != a.clientType() || originator != client) {
		return errors.New("legacy User-Agent client does not match the saved profile")
	}

	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	hasDeviceTuple := osName != "" || osVersion != "" || architecture != "" || terminal != ""
	version := NormalizeCodexClientVersion(openai.CodexUserAgentVersion(userAgent))
	if version == "" {
		return errors.New("legacy User-Agent has an invalid client version")
	}
	if savedVersion := registeredDeviceProfileString(profile, "clientVersion"); savedVersion != "" &&
		NormalizeCodexClientVersion(savedVersion) != version {
		return errors.New("legacy User-Agent version does not match the saved pinned version")
	}
	if !hasDeviceTuple {
		return nil
	}
	if err := a.validateProfile(profile); err != nil {
		return err
	}
	expected := a.clientType() + "/" + version + " (" + osName + " " + osVersion + "; " + architecture + ")"
	if terminal != "" {
		expected += " " + terminal
	}
	if userAgent != expected {
		return errors.New("legacy User-Agent does not match the saved client/device profile")
	}
	return nil
}

func (a codexCLIIdentityAdapter) buildProfileUserAgent(profile map[string]any) (string, error) {
	if err := a.validateProfile(profile); err != nil {
		return "", err
	}
	version := NormalizeCodexClientVersion(CodexCanonicalClientVersion())
	if version == "" || CompareVersions(version, codexUpstreamMinVersion) < 0 {
		return "", errors.New("the effective Codex client version is unavailable or unsupported")
	}

	osName := registeredDeviceProfileString(profile, "os")
	osVersion := registeredDeviceProfileString(profile, "osVersion")
	architecture := registeredDeviceProfileString(profile, "architecture")
	terminal := registeredDeviceProfileString(profile, "terminal")
	ua := a.clientType() + "/" + version + " (" + osName + " " + osVersion + "; " + architecture + ")"
	if terminal != "" {
		ua += " " + terminal
	}
	if _, _, valid := openai.PairCodexClientIdentity(ua); !valid {
		return "", errors.New("generated Codex CLI User-Agent is not a supported identity")
	}
	return ua, nil
}

func (codexCLIIdentityAdapter) resolveOutboundIdentity(candidateUA string, explicitAccountVersion ...string) codexOutboundIdentity {
	return resolveCodexOutboundIdentityCore(candidateUA, explicitAccountVersion...)
}

var openAIClientIdentityAdapters = map[string]openAIClientIdentityAdapter{
	openai.CodexCLIOriginator: codexCLIIdentityAdapter{},
}

func openAIClientIdentityAdapterFor(clientType string) (openAIClientIdentityAdapter, bool) {
	adapter, ok := openAIClientIdentityAdapters[clientType]
	return adapter, ok
}

func resolveOpenAICodexOutboundIdentity(candidateUA string, explicitAccountVersion ...string) codexOutboundIdentity {
	adapter, ok := openAIClientIdentityAdapterFor(openai.CodexCLIOriginator)
	if !ok {
		// The Codex adapter is the only enabled OAuth inference adapter in this phase.
		return resolveCodexOutboundIdentityCore(candidateUA, explicitAccountVersion...)
	}
	return adapter.resolveOutboundIdentity(candidateUA, explicitAccountVersion...)
}
