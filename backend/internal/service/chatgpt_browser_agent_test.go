package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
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
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := browserAgentRandomToken(32)
	if err != nil {
		t.Fatal(err)
	}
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

type browserAgentAvailabilityRepoStub struct {
	account    *Account
	setCalls   int
	setReason  string
	setUntil   time.Time
	clearCalls int
}

func (r *browserAgentAvailabilityRepoStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *browserAgentAvailabilityRepoStub) SetTempUnschedulable(_ context.Context, _ int64, until time.Time, reason string) error {
	r.setCalls++
	r.setUntil = until
	r.setReason = reason
	return nil
}

func (r *browserAgentAvailabilityRepoStub) ClearTempUnschedulable(context.Context, int64) error {
	r.clearCalls++
	return nil
}

func TestBrowserAgentSchedulerBlockIsScopedAndFailClosed(t *testing.T) {
	account := &Account{ID: 42, Status: StatusActive, Schedulable: true}
	repo := &browserAgentAvailabilityRepoStub{account: account}
	agent := NewBrowserAgentService(nil, repo, []byte(strings.Repeat("k", 32)))

	if err := agent.markAccountUnavailable(context.Background(), 42, "agent_offline"); err != nil {
		t.Fatal(err)
	}
	if repo.setCalls != 1 || repo.setReason != "browser_agent:agent_offline" {
		t.Fatalf("unexpected scheduler block: calls=%d reason=%q", repo.setCalls, repo.setReason)
	}
	if !repo.setUntil.After(time.Now().AddDate(50, 0, 0)) {
		t.Fatalf("Browser Agent block should remain until the binding is ready or revoked: %v", repo.setUntil)
	}

	account.TempUnschedulableUntil = &repo.setUntil
	account.TempUnschedulableReason = "rate_limit"
	if err := agent.markAccountUnavailable(context.Background(), 42, "agent_offline"); err != nil {
		t.Fatal(err)
	}
	if repo.setCalls != 1 {
		t.Fatal("Browser Agent must not overwrite an unrelated active scheduler block")
	}

	if err := agent.clearAccountUnavailable(context.Background(), 42); err != nil {
		t.Fatal(err)
	}
	if repo.clearCalls != 0 {
		t.Fatal("Browser Agent must not clear an unrelated scheduler block")
	}

	account.TempUnschedulableReason = browserAgentUnavailableReasonPrefix + "agent_offline"
	if err := agent.clearAccountUnavailable(context.Background(), 42); err != nil {
		t.Fatal(err)
	}
	if repo.clearCalls != 1 {
		t.Fatal("Browser Agent-owned scheduler block was not cleared")
	}
}

func TestBrowserAgentDoesNotBlockManuallyDisabledAccounts(t *testing.T) {
	account := &Account{ID: 42, Status: StatusActive, Schedulable: false}
	repo := &browserAgentAvailabilityRepoStub{account: account}
	agent := NewBrowserAgentService(nil, repo, []byte(strings.Repeat("k", 32)))

	if err := agent.markAccountUnavailable(context.Background(), 42, "agent_offline"); err != nil {
		t.Fatal(err)
	}
	if repo.setCalls != 0 {
		t.Fatal("Browser Agent must preserve manually unschedulable account state")
	}
}

func TestBrowserAgentResultErrorPreservesUpstreamStatus(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway} {
		err := browserAgentResultError(browserAgentFrame{Type: "result", Status: status, Error: "upstream rejected request"})
		var upstreamErr *chatgptweb.UpstreamError
		if !errors.As(err, &upstreamErr) || upstreamErr.StatusCode != status {
			t.Fatalf("status %d was not preserved: %T %v", status, err, err)
		}
	}
	if err := browserAgentResultError(browserAgentFrame{Type: "result", ErrorCode: "identity_mismatch", Error: "identity changed"}); !errors.Is(err, chatgptbrowseragent.ErrIdentityMismatch) {
		t.Fatalf("identity mismatch was not preserved: %v", err)
	}
}

func TestBrowserAgentCredentialErrorClassification(t *testing.T) {
	if !IsBrowserAgentCredentialError(browserAgentCredentialError("invalid device token")) {
		t.Fatal("terminal credential error was not classified")
	}
	if IsBrowserAgentCredentialError(errors.New("temporary database error")) {
		t.Fatal("transient errors must not be classified as credential rejection")
	}
}

func TestBrowserIdentityRestartAndRotation(t *testing.T) {
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32))))
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION", "1")
	restart := func() string {
		key, version, err := browserIdentityConfig()
		if err != nil {
			t.Fatal(err)
		}
		svc := NewBrowserAgentService(nil, nil, key)
		svc.keyVersion = version
		return hex.EncodeToString(svc.hashIdentityID("fixture-user"))
	}
	first := restart()
	t.Setenv("JWT_SECRET", "changed")
	if first == "" || restart() != first {
		t.Fatal("identity did not survive JWT rotation")
	}
	t.Setenv("BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION", "2")
	if restart() == first {
		t.Fatal("key version did not domain-separate the digest")
	}
}

func TestConfirmationBoundToObservation(t *testing.T) {
	session := browserAgentSession{agentID: "device", accountID: 1, profileID: "profile"}
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		nonce := "first"
		switch i {
		case 1:
			session.agentID = "other"
		case 2:
			session.accountID++
		case 3:
			session.profileID = "another"
		case 4:
			nonce = "second"
		}
		session.observe("fixture", []byte("hash"), nonce)
		if seen[session.confirmation] || session.confirmation == "" {
			t.Fatal("confirmation replay across scopes")
		}
		seen[session.confirmation] = true
	}
}
