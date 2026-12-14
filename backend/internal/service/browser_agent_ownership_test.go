package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
)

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
		if frame.Type != "error" || frame.ErrorCode != string(code) || frame.RetryAfterMS != 3000 ||
			frame.Error == cause.Error() {
			t.Fatalf("incorrect producer frame for %s", code)
		}
	}
}

func TestBrowserAgentStaleSessionCannotMutate(t *testing.T) {
	svc := NewBrowserAgentService(nil, nil, nil)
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
	go func() {
		_ = svc.withCurrentBrowserSession(current, func() error {
			close(entered)
			<-release
			return nil
		})
		close(finished)
	}()
	<-entered
	if svc.mu.TryLock() {
		svc.mu.Unlock()
		close(release)
		<-finished
		t.Fatal("replacement can race an in-flight mutation")
	}
	close(release)
	<-finished
	svc.mu.Lock()
	delete(svc.sessions, 42)
	svc.mu.Unlock()
	if svc.suspendIdentity(t.Context(), current, browserAgentFrame{}) == nil {
		t.Fatal("revoked session still accepted")
	}
}
