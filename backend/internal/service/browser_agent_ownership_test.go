package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
)

func TestBrowserAgentLeaseRefreshIsThrottled(t *testing.T) {
	now := time.Now()
	if !browserAgentLeaseRefreshDue(0, now) {
		t.Fatal("first lease refresh should be due")
	}
	if browserAgentLeaseRefreshDue(now.Add(-5*time.Second).UnixNano(), now) {
		t.Fatal("lease refresh inside the throttle window should be skipped")
	}
	if !browserAgentLeaseRefreshDue(now.Add(-browserAgentLeaseRefreshMinInterval).UnixNano(), now) {
		t.Fatal("lease refresh at the interval boundary should be due")
	}
}

func TestBrowserAgentServiceStartsFencedBeforeRegistryOwnership(t *testing.T) {
	s := NewBrowserAgentService(nil, nil, make([]byte, 32))
	if _, _, err := s.beginOwnershipUse(t.Context()); err == nil {
		t.Fatal("operation accepted before the exclusive registry lock was published")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !s.publishOwnership(ctx) {
		t.Fatal("valid registry ownership could not be published")
	}
	owned, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if owned.Err() != nil {
		t.Fatal("operation context is canceled after ownership publication")
	}
}

func TestBrowserAgentOwnershipFenceDrainsOldGeneration(t *testing.T) {
	s := NewBrowserAgentService(nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !s.publishOwnership(ctx) {
		t.Fatal("initial ownership not published")
	}
	oldCtx, done, err := s.beginOwnershipUse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fenced := make(chan struct{})
	go func() {
		s.fenceOwnership()
		close(fenced)
	}()
	select {
	case <-oldCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("old ownership context was not canceled")
	}
	if _, _, err := s.beginOwnershipUse(ctx); err == nil {
		t.Fatal("mutation accepted during ownership outage")
	}
	select {
	case <-fenced:
		t.Fatal("ownership fence returned before old operation drained")
	default:
	}
	done()
	select {
	case <-fenced:
	case <-time.After(time.Second):
		t.Fatal("ownership did not drain")
	}
	if !s.publishOwnership(ctx) {
		t.Fatal("recovered ownership not published")
	}
	newCtx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if newCtx.Err() != nil || oldCtx.Err() == nil {
		t.Fatal("ownership generations were not isolated")
	}
}

func TestBrowserAgentGatewayErrorProducer(t *testing.T) {
	cause := errors.New("private diagnostic")
	for _, code := range []chatgptbrowseragent.ConnectionErrorCode{
		chatgptbrowseragent.CodeCredentialRejected,
		chatgptbrowseragent.CodeRetryable,
		chatgptbrowseragent.CodeIdentityMismatch,
		chatgptbrowseragent.CodeInteractionRequired,
		chatgptbrowseragent.CodeProtocolIncompatible,
		chatgptbrowseragent.CodeRateLimited,
		chatgptbrowseragent.CodeUnknown,
	} {
		err := chatgptbrowseragent.NewConnectionError(code, cause, 3*time.Second)
		frame := browserAgentConnectionErrorFrame(err)
		if frame.Type != "error" || frame.Protocol != chatgptbrowseragent.BindingProtocol ||
			frame.ErrorCode != string(code) || frame.RetryAfterMS != 3000 || frame.Error == cause.Error() {
			t.Fatalf("incorrect producer frame for %s", code)
		}
	}
}

func TestBrowserAgentStaleSessionCannotMutate(t *testing.T) {
	svc := NewBrowserAgentService(nil, nil, nil)
	ownerCtx, cancelOwner := context.WithCancel(t.Context())
	defer cancelOwner()
	if !svc.publishOwnership(ownerCtx) {
		t.Fatal("test gateway ownership could not be published")
	}

	old := &browserAgentSession{accountID: 42}
	current := &browserAgentSession{accountID: 42}
	svc.sessions[42] = current
	if err := svc.withCurrentBrowserSession(old, func() error {
		t.Fatal("stale mutation ran")
		return nil
	}); err == nil {
		t.Fatal("stale session was accepted")
	}
	if svc.acceptIdentity(t.Context(), old, browserAgentFrame{}) == nil || svc.suspendIdentity(t.Context(), old, browserAgentFrame{}) == nil {
		t.Fatal("old session changed identity")
	}

	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseMutation := func() {
		releaseOnce.Do(func() { close(release) })
	}
	waitForMutation := func() bool {
		select {
		case <-finished:
			return true
		case <-time.After(time.Second):
			return false
		}
	}

	go func() {
		_ = svc.withCurrentBrowserSession(current, func() error {
			close(entered)
			<-release
			return nil
		})
		close(finished)
	}()

	select {
	case <-entered:
	case <-time.After(time.Second):
		releaseMutation()
		if !waitForMutation() {
			t.Error("mutation goroutine did not stop after releasing its test barrier")
		}
		t.Fatal("timed out waiting for the current-session mutation to enter")
	}
	if svc.mu.TryLock() {
		svc.mu.Unlock()
		releaseMutation()
		if !waitForMutation() {
			t.Error("mutation goroutine did not stop after releasing its test barrier")
		}
		t.Fatal("replacement can race an in-flight mutation")
	}
	releaseMutation()
	if !waitForMutation() {
		t.Fatal("timed out waiting for the current-session mutation to finish")
	}

	svc.mu.Lock()
	delete(svc.sessions, 42)
	svc.mu.Unlock()
	if svc.suspendIdentity(t.Context(), current, browserAgentFrame{}) == nil {
		t.Fatal("revoked session still accepted")
	}
}

func TestBrowserAgentCredentialReceiptScope(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	frame := browserAgentFrame{Type: "credential_saved", Protocol: chatgptbrowseragent.BindingProtocol,
		AgentID: "agent", AccountID: 42, ProfileID: "work", Nonce: "nonce", Timestamp: now.Unix()}
	frame.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, browserAgentProofMessage("agent", 42, "work", chatgptbrowseragent.CredentialReceiptNonce("nonce", "token"), frame.Timestamp)))
	if err := validateBrowserAgentCredentialReceipt(frame, "agent", 42, "work", "nonce", "token", pub, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*browserAgentFrame){
		func(f *browserAgentFrame) { f.Type = "ready" },
		func(f *browserAgentFrame) { f.Protocol-- },
		func(f *browserAgentFrame) { f.AccountID++ },
		func(f *browserAgentFrame) { f.AgentID = "other" },
		func(f *browserAgentFrame) { f.ProfileID = "other" },
		func(f *browserAgentFrame) { f.Nonce = "other" },
		func(f *browserAgentFrame) { f.Signature = "" },
	} {
		bad := frame
		mutate(&bad)
		if validateBrowserAgentCredentialReceipt(bad, "agent", 42, "work", "nonce", "token", pub, now) == nil {
			t.Fatal("invalid credential receipt accepted")
		}
	}
	if validateBrowserAgentCredentialReceipt(frame, "agent", 42, "work", "nonce", "different-token", pub, now) == nil ||
		validateBrowserAgentCredentialReceipt(frame, "agent", 42, "work", "nonce", "token", pub, now.Add(61*time.Second)) == nil {
		t.Fatal("receipt replayed across offer or expiry")
	}
}
