package chatgptbrowseragent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBrowserAgentWebSocketURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "https gateway", input: "https://gateway.example.test/base", want: "wss://gateway.example.test/base/browser-agent/connect"},
		{name: "loopback development", input: "http://127.0.0.1:8080", want: "ws://127.0.0.1:8080/browser-agent/connect"},
		{name: "localhost development", input: "http://localhost:8080", want: "ws://localhost:8080/browser-agent/connect"},
		{name: "public plaintext rejected", input: "http://gateway.example.test", wantErr: true},
		{name: "public websocket rejected", input: "ws://gateway.example.test", wantErr: true},
		{name: "credentials rejected", input: "https://user:pass@gateway.example.test", wantErr: true},
		{name: "query rejected", input: "https://gateway.example.test?token=secret", wantErr: true},
		{name: "fragment rejected", input: "https://gateway.example.test/#unsafe", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := browserAgentWebSocketURL(test.input)
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error, got URL %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != test.want {
				t.Fatalf("URL = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRemoteCredentialIsPrivateAndProfileScoped(t *testing.T) {
	profileDir := t.TempDir()
	path := filepath.Join(profileDir, "device.json")
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	want := remoteCredential{
		AgentID: "agent-1", AgentToken: "high-entropy-token",
		ProfileID: "work_1", DeviceID: "device-1",
		PublicKey:  base64.RawURLEncoding.EncodeToString(publicKey),
		PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey),
	}
	if err := saveRemoteCredential(path, profileDir, want); err != nil {
		t.Fatalf("saveRemoteCredential: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("credential file mode = %04o, want 0600", info.Mode().Perm())
	}
	got, err := loadRemoteCredential(path, profileDir, "work_1")
	if err != nil {
		t.Fatalf("loadRemoteCredential: %v", err)
	}
	if got != want {
		t.Fatal("credential round trip failed")
	}
	if _, err := loadRemoteCredential(path, profileDir, "another_profile"); err == nil {
		t.Fatal("credential was accepted for a different profile")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRemoteCredential(path, profileDir, "work_1"); runtime.GOOS != "windows" && err == nil {
		t.Fatal("world-readable credential file was accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := eraseRemoteCredential(path, profileDir, &got); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || got != (remoteCredential{}) {
		t.Fatal("revocation retained device material")
	}
}

func TestGenericFetchIsDisabled(t *testing.T) {
	agent := &Agent{}
	err := agent.Fetch(context.Background(), Request{Method: "GET", Path: "/backend-api/models"}, func(ResponseEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "typed Execute") {
		t.Fatalf("Fetch error = %v, want generic tunnel rejection", err)
	}
}

func TestRemoteHandshakeErrorClassification(t *testing.T) {
	terminal := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: "credential_rejected", Error: "device credential rejected"})
	if !errors.Is(terminal, errRemoteCredentialRejected) {
		t.Fatalf("credential rejection should be terminal: %v", terminal)
	}

	transient := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: "retryable", Error: "temporary database failure"})
	if errors.Is(transient, errRemoteCredentialRejected) {
		t.Fatalf("transient handshake failures must remain reconnectable: %v", transient)
	}

	legacy := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, Error: "legacy server rejection"})
	if !errors.Is(legacy, errRemoteUnknown) {
		t.Fatalf("unknown errors must preserve credentials: %v", legacy)
	}
	for _, bad := range []remoteFrame{
		{Type: "error", Protocol: BindingProtocol - 1, ErrorCode: CodeCredentialRejected},
		{Type: "welcome", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected},
	} {
		if got := remoteHandshakeError(bad); errors.Is(got, errRemoteCredentialRejected) || ClassifyConnectionError(got, CodeUnknown).Code != CodeProtocolIncompatible {
			t.Fatalf("protocol-invalid handshake error was not classified as protocol incompatible: %#v", bad)
		}
	}
}

func TestRestoreBoundLaunchSettings(t *testing.T) {
	root := t.TempDir()
	cfg := Config{ConfigRoot: root, Browser: "chrome", Profile: "work"}
	dir, err := ensureProfileDir(root, cfg.Browser, cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	remote := RemoteConfig{GatewayURL: "wss://gateway.invalid/browser-agent/connect"}
	cred := remoteCredential{
		AgentID: "one", AgentToken: "fixture", ProfileID: "work", DeviceID: "device",
		PublicKey: base64.RawURLEncoding.EncodeToString(pub), PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
		Gateway: remote.GatewayURL, Settings: LaunchSettings{Browser: "chrome", Proxy: "http://localhost:9000"},
	}
	if err := saveRemoteCredential("", dir, cred); err != nil {
		t.Fatal(err)
	}
	got, err := restoreProfile(cfg, remote)
	if err != nil || got.Proxy != cred.Settings.Proxy {
		t.Fatal("proxy not restored")
	}
	remote.GatewayURL = "wss://other.invalid/browser-agent/connect"
	if _, err := restoreProfile(cfg, remote); err == nil {
		t.Fatal("cross-gateway credential accepted")
	}
}
