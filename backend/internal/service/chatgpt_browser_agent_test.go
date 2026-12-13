package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"crypto/subtle"
	"time"
)

func TestValidBrowserAgentProfile(t *testing.T) {
	valid := []string{"default", "work_1", "profile-2", "0"}
	for _, value := range valid {
		if !validBrowserAgentProfile(value) {
			t.Errorf("profile %q should be valid", value)
		}
	}
	invalid := []string{"", "A", "-bad", "_bad", "has space", "../escape", "a/b", strings.Repeat("a", 33)}
	for _, value := range invalid {
		if validBrowserAgentProfile(value) {
			t.Errorf("profile %q should be invalid", value)
		}
	}
}

func TestBrowserAgentRandomUUID(t *testing.T) {
	value, err := browserAgentRandomUUID()
	if err != nil {
		t.Fatal(err)
	}
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		t.Fatalf("generated UUID has invalid shape: %q", value)
	}
	compact := strings.ReplaceAll(value, "-", "")
	if _, err := hex.DecodeString(compact); err != nil {
		t.Fatalf("generated UUID is not hexadecimal: %q", value)
	}
}

func TestBrowserAgentIdentityValidation(t *testing.T) {
	if !validBrowserAgentIdentity(browserAgentIdentity{ID: "chatgpt-user-1", Email: "user@example.test", Name: "Example"}) {
		t.Fatal("valid identity projection was rejected")
	}
	for _, identity := range []browserAgentIdentity{
		{},
		{ID: strings.Repeat("x", 257)},
		{ID: "valid", Email: strings.Repeat("x", 321)},
		{ID: "valid\nforged"},
	} {
		if validBrowserAgentIdentity(identity) {
			t.Errorf("invalid identity projection was accepted: %#v", identity)
		}
	}
}

func TestBrowserAgentWireFrameDoesNotDefineCredentialResponseBody(t *testing.T) {
	frame := browserAgentFrame{
		Type: "paired", AgentID: "agent-id", AgentToken: "device-secret",
		AccountID: 42, ProfileID: "default",
	}
	encoded, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["agent_token"] != "device-secret" || decoded["account_id"] != float64(42) {
		t.Fatalf("pairing frame lost required fields: %s", encoded)
	}
	if _, exists := decoded["access_token"]; exists {
		t.Fatal("pairing frame must not contain ChatGPT access tokens")
	}
}

func TestBrowserAgentNonceBoundProofAndIdentitySignatures(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { t.Fatal(err) }
	nonce, err := browserAgentRandomToken(32)
	if err != nil { t.Fatal(err) }
	timestamp := time.Now().Unix()
	proof := ed25519.Sign(privateKey, browserAgentProofMessage("agent-1", 42, "work_1", nonce, timestamp))
	if !verifyBrowserAgentProof(publicKey, "agent-1", 42, "work_1", nonce, timestamp, base64.RawURLEncoding.EncodeToString(proof)) {
		t.Fatal("valid nonce-bound device proof was rejected")
	}
	if verifyBrowserAgentProof(publicKey, "agent-1", 42, "work_1", nonce+"x", timestamp, base64.RawURLEncoding.EncodeToString(proof)) {
		t.Fatal("device proof was accepted for a different nonce")
	}
	identity := browserAgentIdentity{ID: "chatgpt-user-id", Email: "user@example.test", Name: "Example"}
	message := browserAgentIdentityMessage("agent-1", 42, "work_1", nonce, timestamp, identity)
	signature := ed25519.Sign(privateKey, message)
	if !ed25519.Verify(publicKey, message, signature) {
		t.Fatal("valid signed identity assertion could not be verified")
	}
	if ed25519.Verify(publicKey, browserAgentIdentityMessage("agent-1", 42, "work_1", nonce+"x", timestamp, identity), signature) {
		t.Fatal("identity assertion signature was accepted for a different nonce")
	}
}

func TestBrowserAgentIdentityIDIsKeyedAndNotStoredAsPlaintext(t *testing.T) {
	keyA := []byte(strings.Repeat("a", 48))
	keyB := []byte(strings.Repeat("b", 48))
	serviceA := NewBrowserAgentService(nil, nil, keyA)
	serviceB := NewBrowserAgentService(nil, nil, keyB)
	hashA := serviceA.hashIdentityID("chatgpt-user-id")
	hashB := serviceB.hashIdentityID("chatgpt-user-id")
	if len(hashA) != 32 || subtle.ConstantTimeCompare(hashA, hashB) == 1 {
		t.Fatal("identity ID hash must be keyed and stable only under the configured server secret")
	}
	fingerprint := browserAgentIdentityFingerprint(hashA)
	if len(fingerprint) != 64 || strings.Contains(fingerprint, "chatgpt-user-id") {
		t.Fatalf("unexpected identity fingerprint: %q", fingerprint)
	}
}
