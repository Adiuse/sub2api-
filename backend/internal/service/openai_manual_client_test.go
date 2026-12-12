//go:build unit

package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

func TestManualOpenAIClientConfiguration(t *testing.T) {
	ua := "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)"
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Extra:       map[string]any{"openai_manual_client_ua": ua, "openai_session_id": "unchanged"},
		Credentials: map[string]any{"user_agent": "original", "access_token": "test-only"}}
	if got := a.GetOpenAIUserAgent(); got != ua {
		t.Fatalf("manual UA not selected: %q", got)
	}
	if got := a.manualOpenAIClientVersion(); got != "0.144.0" {
		t.Fatalf("manual version = %q", got)
	}
	for _, bad := range []string{"", "bad\r\nheader", "unrecognized/0.144.0 (Linux 6.8; x86_64)"} {
		a.Extra["openai_manual_client_ua"] = bad
		if got := a.GetOpenAIUserAgent(); got != "original" {
			t.Fatalf("fallback not preserved for %q: %q", bad, got)
		}
		if a.manualOpenAIClientVersion() != "" {
			t.Fatal("invalid UA gave a manual version")
		}
	}
	if a.GetOpenAISessionID() != "unchanged" || a.GetCredential("access_token") != "test-only" {
		t.Fatal("unrelated account data changed")
	}
	a.Extra["openai_manual_client_ua"] = ua
	a.Type = AccountTypeAPIKey
	if a.GetOpenAIUserAgent() != "original" || a.manualOpenAIClientVersion() != "" {
		t.Fatal("non-OAuth account changed")
	}
}

func TestManualOpenAIClientOutboundIdentity(t *testing.T) {
	canonical := resolveCodexOutboundIdentity("")
	version := "0.144.0"
	if canonical.version == version {
		version = "0.144.1"
	}
	ua := "codex_cli_rs/" + version + " (Linux 6.8; x86_64)"
	identity := resolveCodexOutboundIdentity(ua, version)
	if identity.version != version || !strings.Contains(identity.userAgent, "(Linux 6.8; x86_64)") || identity.originator == "" {
		t.Fatalf("unexpected identity: %+v", identity)
	}
	if got := resolveCodexOutboundIdentity("", version); got != canonical {
		t.Fatal("empty override changed canonical identity")
	}
	if got := resolveCodexOutboundIdentity(ua, "0.145.0"); got != resolveCodexOutboundIdentity(ua) {
		t.Fatal("mismatched override changed identity")
	}
	if got := resolveCodexOutboundIdentity(ua, "0.1.0"); got != resolveCodexOutboundIdentity(ua) {
		t.Fatal("incompatible version changed identity")
	}
	h := make(http.Header)
	h.Set("originator", "test")
	if codexIdentityEnforcement.Load() {
		enforceCodexIdentityHeadersWithUA(h, ua, version)
		if h.Get("User-Agent") != identity.userAgent || h.Get("Version") != identity.version || h.Get("Originator") != identity.originator {
			t.Fatal("outbound headers inconsistent")
		}
	}
	empty := make(http.Header)
	enforceCodexIdentityHeadersWithUA(empty, ua, version)
	if len(empty) != 0 {
		t.Fatal("compatibility path without originator was altered")
	}
}

func TestManualOpenAIClientLatestProfileUsesCanonicalVersion(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	profile := map[string]any{
		"mode":              "manual",
		"client":            "codex_cli_rs",
		"clientVersionMode": "latest",
		"os":                "Mac OS X",
		"osVersion":         "14.0",
		"architecture":      "arm64",
		"terminal":          "iTerm",
	}
	a := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey:     profile,
			manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
			"openai_session_id":     "unchanged",
		},
		Credentials: map[string]any{"user_agent": "original", "access_token": "test-only"},
	}

	const wantUA = "codex_cli_rs/0.200.1 (Mac OS X 14.0; arm64) iTerm"
	if got := a.GetOpenAIUserAgent(); got != wantUA {
		t.Fatalf("server-managed User-Agent = %q, want %q", got, wantUA)
	}
	if got := a.manualOpenAIClientVersion(); got != "0.200.1" {
		t.Fatalf("server-managed version = %q, want 0.200.1", got)
	}
	identity := resolveCodexOutboundIdentity(a.GetOpenAIUserAgent(), a.manualOpenAIClientVersion())
	if identity.userAgent != wantUA || identity.version != "0.200.1" || identity.originator != "codex_cli_rs" {
		t.Fatalf("outbound identity is not aligned: %+v", identity)
	}
	if a.GetOpenAISessionID() != "unchanged" || a.GetCredential("access_token") != "test-only" {
		t.Fatal("device profile changed unrelated session or credential data")
	}
}

func TestManualOpenAIClientLatestProfileRejectsUnknownValuesWithoutLegacyFallback(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	a := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "latest",
				"os":                "Windows",
				"osVersion":         "11",
				"architecture":      "arm64",
				"terminal":          "WindowsTerminal",
			},
			manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
		},
		Credentials: map[string]any{"user_agent": "original"},
	}

	if got := a.GetOpenAIUserAgent(); got != "original" {
		t.Fatalf("unsupported latest profile used a stale override: %q", got)
	}
	if got := a.manualOpenAIClientVersion(); got != "" {
		t.Fatalf("unsupported latest profile returned a version: %q", got)
	}
}

func TestManualOpenAIClientLatestWindows11ProfileUsesCanonicalVersion(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	a := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "latest",
				"os":                "Windows",
				"osVersion":         "11",
				"architecture":      "x86_64",
				"terminal":          "WindowsTerminal",
			},
			manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
		},
		Credentials: map[string]any{"user_agent": "original"},
	}

	const want = "codex_cli_rs/0.200.1 (Windows 11; x86_64) WindowsTerminal"
	if got := a.GetOpenAIUserAgent(); got != want {
		t.Fatalf("Windows 11 profile User-Agent = %q, want %q", got, want)
	}
	if got := a.manualOpenAIClientVersion(); got != "0.200.1" {
		t.Fatalf("Windows 11 profile version = %q, want 0.200.1", got)
	}
}

func TestOpenAICodexDeviceProfilesReturnsVerifiedTuplesAndDefensiveCopy(t *testing.T) {
	profiles := OpenAICodexDeviceProfiles()
	want := map[string]bool{
		"Ubuntu|22.4.0|x86_64|xterm-256color": true,
		"Windows|11|x86_64|WindowsTerminal":    true,
		"Mac OS X|14.0|arm64|iTerm":            true,
		"Ubuntu|22.4.0|x86_64|screen":          true,
		"Linux|6.8|x86_64|":                    true,
	}
	if len(profiles) != len(want) {
		t.Fatalf("supported device catalogue has %d entries, want %d", len(profiles), len(want))
	}
	for _, profile := range profiles {
		key := profile.OS + "|" + profile.OSVersion + "|" + profile.Architecture + "|" + profile.Terminal
		if !want[key] {
			t.Errorf("unexpected device profile without a matching project fixture: %q", key)
		}
		delete(want, key)
	}
	for missing := range want {
		t.Errorf("missing verified project fixture profile: %q", missing)
	}
	profiles[0].OS = "mutated"
	if OpenAICodexDeviceProfiles()[0].OS == "mutated" {
		t.Fatal("device profile catalogue exposed its mutable backing slice")
	}
}

func TestManualOpenAIClientPinnedBelowMinimumUsesCanonicalVersion(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	const oldUA = "codex_cli_rs/0.100.0 (Linux 6.8; x86_64)"
	a := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "pinned",
			},
			manualOpenAIClientUAKey: oldUA,
		},
		Credentials: map[string]any{"user_agent": "original"},
	}
	if got := a.GetOpenAIUserAgent(); got != oldUA {
		t.Fatalf("legacy profile should remain readable, got %q", got)
	}
	if got := a.manualOpenAIClientVersion(); got != "" {
		t.Fatalf("below-minimum version must not be selected, got %q", got)
	}
	identity := resolveCodexOutboundIdentity(a.GetOpenAIUserAgent(), a.manualOpenAIClientVersion())
	if identity.version != "0.200.1" || identity.userAgent != "codex_cli_rs/0.200.1 (Linux 6.8; x86_64)" {
		t.Fatalf("below-minimum legacy version escaped the canonical resolver: %+v", identity)
	}
}

func TestManualOpenAIClientProfileModePreventsStaleLegacyOverride(t *testing.T) {
	for _, profile := range []map[string]any{
		{"mode": "auto"},
		{"mode": "invalid", "clientVersionMode": "latest"},
		{"mode": "manual", "clientVersionMode": "invalid"},
	} {
		a := &Account{
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
			Extra: map[string]any{
				registeredDeviceKey:     profile,
				manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
			},
			Credentials: map[string]any{"user_agent": "original"},
		}
		if got := a.GetOpenAIUserAgent(); got != "original" {
			t.Fatalf("profile %v resurrected stale legacy override: %q", profile, got)
		}
	}
}

func TestValidateOpenAICodexDeviceProfileForAccount(t *testing.T) {
	valid := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode":              "manual",
			"client":            "codex_cli_rs",
			"clientVersionMode": "latest",
			"os":                "Windows",
			"osVersion":         "11",
			"architecture":      "x86_64",
			"terminal":          "WindowsTerminal",
		},
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, valid); err != nil {
		t.Fatalf("supported Windows 11 profile was rejected: %v", err)
	}

	invalid := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode":              "manual",
			"client":            "codex_cli_rs",
			"clientVersionMode": "latest",
			"os":                "Windows",
			"osVersion":         "11",
			"architecture":      "arm64",
			"terminal":          "WindowsTerminal",
		},
	}
	err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, invalid)
	if err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("unsupported profile should be rejected as HTTP 400, got %v", err)
	}

	unverifiedMacOS := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode":              "manual",
			"client":            "codex_cli_rs",
			"clientVersionMode": "latest",
			"os":                "Mac OS X",
			"osVersion":         "15.1.0",
			"architecture":      "arm64",
			"terminal":          "iTerm.app",
		},
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, unverifiedMacOS); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("unverified macOS profile should be rejected as HTTP 400, got %v", err)
	}

	// Existing automatic and legacy-pinned metadata remains compatible.
	auto := map[string]any{registeredDeviceKey: map[string]any{"mode": "auto"}}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, auto); err != nil {
		t.Fatalf("automatic profile should remain valid: %v", err)
	}
	legacy := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs",
			"os": "Linux", "osVersion": "6.8", "architecture": "x86_64", "terminal": "",
		},
		manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, legacy); err != nil {
		t.Fatalf("legacy pinned profile should remain readable: %v", err)
	}
	mismatchedLegacy := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs",
			"os": "Windows", "osVersion": "11", "architecture": "x86_64", "terminal": "WindowsTerminal",
		},
		manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, mismatchedLegacy); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("mismatched legacy profile and User-Agent should be rejected, got %v", err)
	}
	mismatchedPinnedVersion := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs",
			"clientVersion": "0.145.0", "os": "Linux", "osVersion": "6.8", "architecture": "x86_64", "terminal": "",
		},
		manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, mismatchedPinnedVersion); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("mismatched pinned version and User-Agent should be rejected, got %v", err)
	}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeAPIKey, invalid); err != nil {
		t.Fatalf("device profile should not affect API-key accounts: %v", err)
	}
	malformedMode := map[string]any{registeredDeviceKey: map[string]any{"mode": "unexpected"}}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, malformedMode); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("malformed profile mode should be rejected as HTTP 400, got %v", err)
	}
	missingMode := map[string]any{registeredDeviceKey: map[string]any{"clientVersionMode": "latest"}}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, missingMode); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("missing profile mode should be rejected as HTTP 400, got %v", err)
	}
	malformedObject := map[string]any{registeredDeviceKey: "not-an-object"}
	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, malformedObject); err == nil || apperrors.Code(err) != http.StatusBadRequest {
		t.Fatalf("malformed profile object should be rejected as HTTP 400, got %v", err)
	}
}

func TestManualOpenAIClientLatestProfileRejectsUnverifiedMacOS15Tuple(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	a := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "latest",
				"os":                "Mac OS X",
				"osVersion":         "15.1.0",
				"architecture":      "arm64",
				"terminal":          "iTerm.app",
			},
			manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)",
		},
		Credentials: map[string]any{"user_agent": "original"},
	}
	if got := a.GetOpenAIUserAgent(); got != "original" {
		t.Fatalf("unverified macOS profile used a stale override: %q", got)
	}
}

func TestNewOpenAIGatewayServiceWiresSettingServiceCodexVersion(t *testing.T) {
	codexCanonicalUAMu.RLock()
	previousResolver := codexCanonicalUAResolver
	codexCanonicalUAMu.RUnlock()
	previousEnforcement := codexIdentityEnforcement.Load()
	t.Cleanup(func() {
		SetCodexCanonicalUserAgentResolver(previousResolver)
		SetCodexIdentityEnforcementEnabled(previousEnforcement)
	})
	settingService := NewSettingService(&codexVersionSettingRepoStub{
		values: map[string]string{
			SettingKeyOpenAICodexClientVersion: "0.200.1",
		},
	}, nil)
	cfg := &config.Config{}

	NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil,
		cfg,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		settingService,
		nil,
	)

	if got := CodexCanonicalClientVersion(); got != "0.200.1" {
		t.Fatalf("gateway canonical version = %q, want SettingService version 0.200.1", got)
	}
	if got := CodexCanonicalUserAgent(); !strings.Contains(got, "/0.200.1 ") {
		t.Fatalf("gateway canonical User-Agent does not use SettingService version: %q", got)
	}
}


func TestStoredCodexManualProfileIsAuthoritativeOverForceCodexCLI(t *testing.T) {
	SetCodexCanonicalUserAgentResolver(func() string {
		return "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	})
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	const wantUA = "codex_cli_rs/0.200.1 (Mac OS X 14.0; arm64) iTerm"
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "latest",
				"os":                "Mac OS X",
				"osVersion":         "14.0",
				"architecture":      "arm64",
				"terminal":          "iTerm",
			},
		},
		Credentials: map[string]any{
			"access_token": "test-only",
			"user_agent":   "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color",
		},
	}

	ua, configured, err := account.configuredOpenAICodexIdentityUA()
	if err != nil || !configured || ua != wantUA {
		t.Fatalf("stored profile resolution = (%q, %v, %v), want (%q, true, nil)", ua, configured, err, wantUA)
	}

	cfg := &config.Config{}
	cfg.Gateway.ForceCodexCLI = true
	gateway := &OpenAIGatewayService{cfg: cfg}
	outboundUA, err := gateway.codexIdentityOverrideUA(account)
	if err != nil || outboundUA != wantUA {
		t.Fatalf("ForceCodexCLI replaced the explicit stored profile: (%q, %v)", outboundUA, err)
	}

	identity := resolveCodexOutboundIdentity(outboundUA, account.manualOpenAIClientVersion())
	if identity.userAgent != wantUA || identity.originator != "codex_cli_rs" || identity.version != "0.200.1" {
		t.Fatalf("outbound identity does not match stored profile: %+v", identity)
	}
}

func TestInvalidStoredCodexManualProfileFailsClosed(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"client":            "codex_cli_rs",
				"clientVersionMode": "latest",
				"os":                "Windows",
				"osVersion":         "11",
				"architecture":      "arm64",
				"terminal":          "WindowsTerminal",
			},
		},
		Credentials: map[string]any{"user_agent": "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"},
	}
	gateway := &OpenAIGatewayService{}

	ua, configured, err := account.configuredOpenAICodexIdentityUA()
	if err == nil || !configured || ua != "" {
		t.Fatalf("invalid stored profile did not fail closed: (%q, %v, %v)", ua, configured, err)
	}
	if _, err := gateway.codexIdentityOverrideUA(account); err == nil {
		t.Fatal("invalid stored profile silently fell back to the credential User-Agent")
	}
}

func TestExplicitAutoCodexProfileUsesAutomaticIdentityPolicy(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{"mode": "auto"},
		},
		Credentials: map[string]any{"user_agent": "credential-codex-ua"},
	}
	gateway := &OpenAIGatewayService{}
	ua, err := gateway.codexIdentityOverrideUA(account)
	if err != nil || ua != "credential-codex-ua" {
		t.Fatalf("auto mode did not use the credential identity: (%q, %v)", ua, err)
	}

	cfg := &config.Config{}
	cfg.Gateway.ForceCodexCLI = true
	gateway.cfg = cfg
	ua, err = gateway.codexIdentityOverrideUA(account)
	if err != nil || ua != "" {
		t.Fatalf("ForceCodexCLI was not applied to explicit auto mode: (%q, %v)", ua, err)
	}
}


func TestLegacyPinnedCodexProfileWithoutSavedUserAgentFallsBackToCredentialIdentity(t *testing.T) {
	const credentialUA = "codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color"
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			registeredDeviceKey: map[string]any{
				"mode":              "manual",
				"clientVersionMode": "pinned",
				"client":            "codex_cli_rs",
			},
		},
		Credentials: map[string]any{"user_agent": credentialUA},
	}

	if err := validateOpenAICodexDeviceProfileForAccount(PlatformOpenAI, AccountTypeOAuth, account.Extra); err != nil {
		t.Fatalf("legacy pinned profile without a saved UA must remain valid: %v", err)
	}
	ua, configured, err := account.configuredOpenAICodexIdentityUA()
	if err != nil || configured || ua != "" {
		t.Fatalf("legacy marker should defer to credential identity: (%q, %v, %v)", ua, configured, err)
	}

	resolved, err := (&OpenAIGatewayService{}).codexIdentityOverrideUA(account)
	if err != nil || resolved != credentialUA {
		t.Fatalf("V5 credential UA fallback was not preserved: (%q, %v)", resolved, err)
	}
}

func TestCodexProfileWritesRejectMalformedOrIncompleteManualIdentity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile map[string]any
		ua      any
	}{
		{"numeric version mode", map[string]any{"mode": "manual", "clientVersionMode": 7}, nil},
		{"null version mode", map[string]any{"mode": "manual", "clientVersionMode": nil}, nil},
		{"unknown client without UA", map[string]any{"mode": "manual", "clientVersionMode": "pinned", "client": "unknown"}, nil},
		{"new incomplete pinned marker", map[string]any{"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs"}, nil},
		{"missing version mode", map[string]any{"mode": "manual", "client": "codex_cli_rs"}, nil},
		{"malformed terminal", map[string]any{"mode": "manual", "clientVersionMode": "latest", "client": "codex_cli_rs", "os": "Linux", "osVersion": "6.8", "architecture": "x86_64", "terminal": 3}, nil},
		{"pinned version mismatch without tuple", map[string]any{"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs", "clientVersion": "0.145.0"}, "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]any{registeredDeviceKey: tc.profile}
			if tc.ua != nil {
				extra[manualOpenAIClientUAKey] = tc.ua
			}
			if err := validateOpenAICodexDeviceProfileForWrite(PlatformOpenAI, AccountTypeOAuth, nil, extra); err == nil || apperrors.Code(err) != http.StatusBadRequest {
				t.Fatalf("malformed profile accepted: %v", err)
			}
		})
	}
	marker := map[string]any{registeredDeviceKey: map[string]any{"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs"}}
	if err := validateOpenAICodexDeviceProfileForWrite(PlatformOpenAI, AccountTypeOAuth, marker, mergeMap(marker, map[string]any{"unrelated": true})); err != nil {
		t.Fatalf("unchanged existing legacy marker rejected: %v", err)
	}
	for _, profile := range []map[string]any{
		{"mode": "manual", "clientVersionMode": 7},
		{"mode": "manual", "clientVersionMode": "pinned", "client": "unknown"},
		{"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs", "os": "Windows"},
	} {
		account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{registeredDeviceKey: profile}}
		if _, _, err := account.configuredOpenAICodexIdentityUA(); err == nil {
			t.Fatalf("invalid stored profile did not fail closed: %v", profile)
		}
	}
}
