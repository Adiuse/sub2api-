package chatgptbrowseragent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWSSAllErrorStages(t *testing.T) {
	cases := []struct {
		name string
		code string
		want ConnectionErrorCode
		raw  string
	}{
		{name: "credential", code: CodeCredentialRejected, want: CodeCredentialRejected},
		{name: "retryable", code: CodeRetryable, want: CodeRetryable},
		{name: "identity", code: CodeIdentityMismatch, want: CodeIdentityMismatch},
		{name: "interaction", code: CodeInteractionRequired, want: CodeInteractionRequired},
		{name: "protocol", code: CodeProtocolIncompatible, want: CodeProtocolIncompatible},
		{name: "rate", code: CodeRateLimited, want: CodeRateLimited},
		{name: "unknown", code: CodeUnknown, want: CodeUnknown},
		{name: "missing", want: CodeUnknown},
		{name: "future", code: "future_error", want: CodeUnknown},
		{name: "malformed", raw: `{"type":"error","error_code":`, want: CodeProtocolIncompatible},
		{name: "duplicate", raw: `{"type":"error","error_code":"retryable","error_code":"credential_rejected"}`, want: CodeProtocolIncompatible},
		{name: "case_duplicate", raw: `{"type":"error","error_code":"retryable","ERROR_CODE":"credential_rejected"}`, want: CodeProtocolIncompatible},
	}
	for _, paired := range []bool{false, true} {
		for stage := 0; stage < 3; stage++ {
			for _, tc := range cases {
				t.Run(fmt.Sprintf("paired=%t/stage=%d/%s", paired, stage, tc.name), func(t *testing.T) {
					pub, priv, err := ed25519.GenerateKey(rand.Reader)
					if err != nil {
						t.Fatal(err)
					}
					credential := remoteCredential{
						ProfileID: "work", DeviceID: "fixture",
						PublicKey:  base64.RawURLEncoding.EncodeToString(pub),
						PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
					}
					if paired {
						credential.AgentID, credential.AgentToken = "agent", "existing-token"
					}
					dir := t.TempDir()
					if paired {
						if err := saveRemoteCredential("", dir, credential); err != nil {
							t.Fatal(err)
						}
					}
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						upgrader := websocket.Upgrader{}
						conn, err := upgrader.Upgrade(w, req, nil)
						if err != nil {
							t.Error(err)
							return
						}
						defer func() { _ = conn.Close() }()
						_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
						var hello remoteFrame
						if err := conn.ReadJSON(&hello); err != nil {
							t.Error(err)
							return
						}
						if (paired && (hello.AgentToken != "existing-token" || hello.PairingCode != "")) ||
							(!paired && (hello.PairingCode != "pair-code" || hello.AgentToken != "")) {
							t.Error("pairing and reconnect credentials crossed")
							return
						}
						scope := remoteFrame{AgentID: "agent", AccountID: 42, ProfileID: "work", Protocol: BindingProtocol}
						if stage > 0 {
							challenge := scope
							challenge.Type, challenge.Nonce = "agent_challenge", "nonce"
							if !paired {
								challenge.Type = "pair_challenge"
							}
							challenge.ExpiresAt = time.Now().Add(time.Minute).Unix()
							if err := conn.WriteJSON(challenge); err != nil {
								t.Error(err)
								return
							}
							var proof remoteFrame
							if err := conn.ReadJSON(&proof); err != nil {
								t.Error(err)
								return
							}
							wantProof := "agent_proof"
							if !paired {
								wantProof = "pair_proof"
							}
							if proof.Type != wantProof {
								t.Error("incorrect proof type")
								return
							}
						}
						if stage == 2 {
							welcome := scope
							welcome.Type = "welcome"
							if !paired {
								offer := scope
								offer.Type, offer.AgentToken, offer.Nonce = "credential_offer", "issued-token", "nonce"
								if err := conn.WriteJSON(offer); err != nil {
									t.Error(err)
									return
								}
								var receipt remoteFrame
								if err := conn.ReadJSON(&receipt); err != nil || receipt.Type != "credential_saved" {
									t.Error("missing durable credential receipt")
									return
								}
								welcome.Type = "paired"
							}
							if err := conn.WriteJSON(welcome); err != nil {
								t.Error(err)
								return
							}
						}
						if tc.raw != "" {
							if err := conn.WriteMessage(websocket.TextMessage, []byte(tc.raw)); err != nil {
								t.Error(err)
							}
							return
						}
						scope.Type, scope.ErrorCode = "error", tc.code
						scope.Error, scope.RetryAfterMS = "private diagnostic", 2500
						if err := conn.WriteJSON(scope); err != nil {
							t.Error(err)
						}
					}))
					defer server.Close()
					agent := &Agent{config: Config{Profile: "work"}, deviceID: "fixture", profileDir: dir, done: make(chan struct{})}
					remote := RemoteConfig{GatewayURL: "ws" + strings.TrimPrefix(server.URL, "http")}
					if !paired {
						remote.PairingCode = "pair-code"
					}
					ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
					defer cancel()
					terminal := tc.want == CodeCredentialRejected
					if terminal {
						err = runRemoteReconnectLoop(ctx, agent, remote, &credential, paired)
					} else {
						err = runRemoteSession(ctx, agent, remote, &credential, paired, &remoteSessionHealth{})
					}
					got := ClassifyConnectionError(err, CodeRetryable)
					if got.Code != tc.want || strings.Contains(got.Error(), "private diagnostic") {
						t.Fatalf("want %s, got %v", tc.want, got)
					}
					if tc.raw == "" && got.RetryAfter != 2500*time.Millisecond {
						t.Fatal("retry floor lost across wire")
					}
					_, statErr := os.Stat(defaultRemoteTokenFile(dir, "work"))
					if !terminal && (paired || stage == 2) && statErr != nil {
						t.Fatal("non-terminal failure removed durable credential")
					}
					if (terminal || (!paired && stage != 2)) && !errors.Is(statErr, os.ErrNotExist) {
						t.Fatal("credential was persisted after terminal rejection")
					}
				})
			}
		}
	}
}

func TestActiveErrorScopeAndReadyAck(t *testing.T) {
	welcome := remoteFrame{Protocol: BindingProtocol, AgentID: "agent", AccountID: 42, ProfileID: "work"}
	for _, frame := range []remoteFrame{
		{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected},
		{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected, AgentID: "agent", AccountID: 43, ProfileID: "work"},
		{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected, AgentID: "agent", AccountID: 42, ProfileID: "other"},
	} {
		if errors.Is(remoteActiveError(frame, welcome), errRemoteCredentialRejected) {
			t.Fatal("unbound error could delete credential")
		}
	}
	validError := welcome
	validError.Type, validError.ErrorCode = "error", CodeCredentialRejected
	if !errors.Is(remoteActiveError(validError, welcome), errRemoteCredentialRejected) {
		t.Fatal("scoped credential rejection not recognized")
	}
	ack := remoteFrame{Type: "ready_ack", AgentID: "agent", AccountID: 42, ProfileID: "work", Nonce: "nonce"}
	if err := validateReadyAck(ack, welcome, "nonce"); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*remoteFrame){
		func(f *remoteFrame) { f.AgentID = "other" },
		func(f *remoteFrame) { f.AccountID++ },
		func(f *remoteFrame) { f.ProfileID = "other" },
		func(f *remoteFrame) { f.Nonce = "other" },
	} {
		bad := ack
		mutate(&bad)
		if !errors.Is(validateReadyAck(bad, welcome, "nonce"), errRemoteProtocol) {
			t.Fatal("unbound ready acknowledgement accepted")
		}
	}
	if !errors.Is(validateReadyAck(ack, welcome, ""), errRemoteProtocol) {
		t.Fatal("replayed ready acknowledgement accepted")
	}
}

func TestRemoteProtocolValidators(t *testing.T) {
	now := time.Now()
	challenge := remoteFrame{
		Type: "agent_challenge", Protocol: BindingProtocol, AgentID: "agent", AccountID: 42,
		ProfileID: "work", Nonce: "nonce", ExpiresAt: now.Add(time.Minute).Unix(),
	}
	if err := validateRemoteChallenge(challenge, "work", "agent", true, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*remoteFrame){
		func(f *remoteFrame) { f.Protocol-- },
		func(f *remoteFrame) { f.AgentID = "other" },
		func(f *remoteFrame) { f.AccountID = 0 },
		func(f *remoteFrame) { f.ProfileID = "other" },
		func(f *remoteFrame) { f.Nonce = "" },
		func(f *remoteFrame) { f.ExpiresAt = now.Unix() },
		func(f *remoteFrame) { f.Type = "pair_challenge" },
	} {
		bad := challenge
		mutate(&bad)
		if !errors.Is(validateRemoteChallenge(bad, "work", "agent", true, now), errRemoteProtocol) {
			t.Fatal("invalid challenge accepted")
		}
	}
	welcome := challenge
	welcome.Type = "welcome"
	if err := validateRemoteWelcome(welcome, challenge, true); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*remoteFrame){
		func(f *remoteFrame) { f.Protocol-- },
		func(f *remoteFrame) { f.AgentID = "other" },
		func(f *remoteFrame) { f.AccountID++ },
		func(f *remoteFrame) { f.ProfileID = "other" },
		func(f *remoteFrame) { f.AgentToken = "unexpected-token" },
		func(f *remoteFrame) { f.Type = "paired" },
	} {
		bad := welcome
		mutate(&bad)
		if !errors.Is(validateRemoteWelcome(bad, challenge, true), errRemoteProtocol) {
			t.Fatal("invalid welcome accepted")
		}
	}
	challenge.Type = "pair_challenge"
	if err := validateRemoteChallenge(challenge, "work", "", false, now); err != nil {
		t.Fatal(err)
	}
	offer := challenge
	offer.Type, offer.AgentToken = "credential_offer", "issued-token"
	if err := validateCredentialOffer(offer, challenge); err != nil {
		t.Fatal(err)
	}
	offer.AgentToken = ""
	if !errors.Is(validateCredentialOffer(offer, challenge), errRemoteProtocol) {
		t.Fatal("empty credential offer accepted")
	}
	welcome.Type, welcome.AgentToken = "paired", ""
	if err := validateRemoteWelcome(welcome, challenge, false); err != nil {
		t.Fatal(err)
	}
	welcome.AgentToken = "unexpected-token"
	if !errors.Is(validateRemoteWelcome(welcome, challenge, false), errRemoteProtocol) {
		t.Fatal("unexpected credential in commit acknowledgement")
	}
}

func TestActiveErrorValidationPrecedesMutation(t *testing.T) {
	welcome := remoteFrame{Protocol: BindingProtocol, AgentID: "agent", AccountID: 42, ProfileID: "work"}
	for _, code := range []string{CodeIdentityMismatch, CodeInteractionRequired} {
		health := &remoteSessionHealth{}
		health.confirmReady(time.Now())
		invalidations := 0
		bad := welcome
		bad.Type, bad.ErrorCode, bad.AccountID = "error", code, 43
		if got := ClassifyConnectionError(applyRemoteActiveError(bad, welcome, health, func() { invalidations++ }), CodeUnknown); got.Code != CodeUnknown || invalidations != 0 || health.readyAt.Load() == 0 {
			t.Fatal("invalid scope mutated readiness or identity")
		}
		bad.AccountID = welcome.AccountID
		bad.Protocol = BindingProtocol - 1
		if got := ClassifyConnectionError(applyRemoteActiveError(bad, welcome, health, func() { invalidations++ }), CodeUnknown); got.Code != CodeProtocolIncompatible || invalidations != 0 || health.readyAt.Load() == 0 {
			t.Fatal("wrong-protocol identity error mutated readiness or was misclassified")
		}
		bad.Protocol = BindingProtocol
		if got := ClassifyConnectionError(applyRemoteActiveError(bad, welcome, health, func() { invalidations++ }), CodeUnknown); string(got.Code) != code || invalidations != 1 || health.readyAt.Load() != 0 {
			t.Fatal("valid identity error did not suspend readiness")
		}
	}
}

func TestRemotePairingReceiptRecovery(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	credential := remoteCredential{ProfileID: "work", DeviceID: "fixture", PublicKey: base64.RawURLEncoding.EncodeToString(pub), PrivateKey: base64.RawURLEncoding.EncodeToString(priv)}
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var hello remoteFrame
		if err := conn.ReadJSON(&hello); err != nil {
			t.Error(err)
			return
		}
		step := attempts.Add(1)
		if step == 2 {
			if hello.AgentID != "first" || hello.AgentToken != "token-one" || hello.PairingCode != "" {
				t.Error("pending credential not retried first")
			}
			_ = conn.WriteJSON(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected})
			return
		}
		challenge := remoteFrame{Type: "pair_challenge", Protocol: BindingProtocol, AgentID: "first", AccountID: 42, ProfileID: "work", Nonce: "nonce", ExpiresAt: time.Now().Add(time.Minute).Unix()}
		token := "token-one"
		if step >= 3 {
			challenge.AgentID, token = "second", "token-two"
		}
		if step == 4 {
			challenge.Type = "agent_challenge"
			if hello.AgentID != challenge.AgentID || hello.AgentToken != token || hello.PairingCode != "" {
				t.Error("committed credential not recovered")
			}
		} else if (step != 1 && step != 3) || hello.PairingCode != "pair-code" || hello.AgentToken != "" {
			t.Error("unexpected pairing attempt")
			return
		}
		if err := conn.WriteJSON(challenge); err != nil {
			t.Error(err)
			return
		}
		var proof remoteFrame
		if err := conn.ReadJSON(&proof); err != nil {
			t.Error(err)
			return
		}
		if step == 4 {
			challenge.Type = "welcome"
			if err := conn.WriteJSON(challenge); err != nil {
				t.Error(err)
				return
			}
			challenge.Type = "revoke"
			_ = conn.WriteJSON(challenge)
			return
		}
		offer := challenge
		offer.Type, offer.AgentToken = "credential_offer", token
		if err := conn.WriteJSON(offer); err != nil {
			t.Error(err)
			return
		}
		var receipt remoteFrame
		if err := conn.ReadJSON(&receipt); err != nil {
			t.Error(err)
			return
		}
		saved, err := loadRemoteCredential("", dir, "work")
		sig, sigErr := base64.RawURLEncoding.DecodeString(receipt.Signature)
		if err != nil || !saved.Pending || saved.AgentToken != token || saved.AgentID != offer.AgentID || sigErr != nil || receipt.Type != "credential_saved" ||
			!ed25519.Verify(pub, remoteProofMessage(offer.AgentID, offer.AccountID, offer.ProfileID, CredentialReceiptNonce(offer.Nonce, token), receipt.Timestamp), sig) {
			t.Error("receipt preceded durable save or was not bound to offer")
		}
		// First attempt is not committed; third is committed but loses its ack.
	}))
	defer server.Close()
	agent := &Agent{config: Config{Profile: "work"}, deviceID: "fixture", profileDir: dir, done: make(chan struct{})}
	remote := RemoteConfig{GatewayURL: "ws" + strings.TrimPrefix(server.URL, "http"), PairingCode: "pair-code", ReconnectMin: time.Millisecond, ReconnectMax: 10 * time.Millisecond, ReconnectCooldown: 10 * time.Millisecond}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err = runRemoteReconnectLoop(ctx, agent, remote, &credential, false)
	if !errors.Is(err, errRemoteCredentialRejected) || attempts.Load() != 4 || credential != (remoteCredential{}) {
		t.Fatalf("pairing recovery failed after %d attempts: %v", attempts.Load(), err)
	}
	if _, err := os.Stat(defaultRemoteTokenFile(dir, "work")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("revocation retained credential")
	}
}
