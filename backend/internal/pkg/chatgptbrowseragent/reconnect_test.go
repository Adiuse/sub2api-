package chatgptbrowseragent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRemoteRecoveryAndRevocation(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credential := remoteCredential{
		AgentID: "device", ProfileID: "work", AgentToken: "fixture-token", DeviceID: "fixture",
		PublicKey:  base64.RawURLEncoding.EncodeToString(pub),
		PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
	}
	dir := t.TempDir()
	if err := saveRemoteCredential("", dir, credential); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	var rateLimitedAt atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = socket.Close() }()
		var hello remoteFrame
		if err := socket.ReadJSON(&hello); err != nil || hello.PairingCode != "" || hello.AgentToken != "fixture-token" {
			t.Error("device credential not reused")
			return
		}
		step := attempts.Add(1)
		frame := remoteFrame{Protocol: BindingProtocol, AgentID: "device", AccountID: 42, ProfileID: "work", Nonce: "nonce", ExpiresAt: time.Now().Add(time.Minute).Unix()}
		if step == 1 {
			return // network interruption
		}
		if step == 2 {
			_ = socket.WriteJSON(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: "retryable"})
			return
		}
		frame.Type = "agent_challenge"
		if err := socket.WriteJSON(frame); err != nil {
			t.Error(err)
			return
		}
		var proof remoteFrame
		if err := socket.ReadJSON(&proof); err != nil || proof.Type != "agent_proof" {
			t.Error("missing device proof")
			return
		}
		if step == 3 {
			rateLimitedAt.Store(time.Now().UnixNano())
			_ = socket.WriteJSON(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeRateLimited, RetryAfterMS: 50})
			return
		}
		if step == 4 && time.Since(time.Unix(0, rateLimitedAt.Load())) < 50*time.Millisecond {
			t.Error("reconnect attempted before Retry-After")
		}
		frame.Type = "welcome"
		if err := socket.WriteJSON(frame); err != nil {
			t.Error(err)
			return
		}
		switch step {
		case 4:
			return // restart after authentication
		case 5:
			frame.Type, frame.ErrorCode = "error", "retryable"
		case 6:
			frame.Type, frame.ErrorCode = "error", "future_code"
		default:
			frame.Type = "revoke"
		}
		if err := socket.WriteJSON(frame); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	agent := &Agent{config: Config{Profile: "work"}, deviceID: "fixture", profileDir: dir, done: make(chan struct{})}
	remote := RemoteConfig{GatewayURL: "ws" + strings.TrimPrefix(server.URL, "http"), ReconnectMin: time.Millisecond, ReconnectMax: 10 * time.Millisecond, ReconnectCooldown: 10 * time.Millisecond}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err = runRemoteReconnectLoop(ctx, agent, remote, &credential, true)
	if !errors.Is(err, errRemoteCredentialRejected) || attempts.Load() != 7 || credential != (remoteCredential{}) {
		t.Fatalf("unexpected reconnect outcome after %d attempts: %v", attempts.Load(), err)
	}
	if _, err := os.Stat(defaultRemoteTokenFile(dir, "work")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("revocation retained the local credential")
	}
}
