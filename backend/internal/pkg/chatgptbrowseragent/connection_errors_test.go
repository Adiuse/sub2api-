package chatgptbrowseragent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSharedConnectionClassification(t *testing.T) {
	cause := errors.New("private diagnostic")
	for _, code := range []string{CodeCredentialRejected, CodeRetryable, CodeIdentityMismatch, CodeInteractionRequired, CodeProtocolIncompatible, CodeRateLimited, CodeUnknown, "", "future"} {
		want := code
		if want == "" || want == "future" {
			want = CodeUnknown
		}
		err := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: code, Error: cause.Error(), RetryAfterMS: 2000})
		got := ClassifyConnectionError(fmt.Errorf("wrapped: %w", err), CodeRetryable)
		if string(got.Code) != want || got.RetryAfter != 2*time.Second || got.Error() == cause.Error() {
			t.Fatalf("code %q: %v", code, got)
		}
	}
	for _, cause := range []error{&net.DNSError{IsTimeout: true}, &websocket.CloseError{Code: websocket.CloseAbnormalClosure}, context.DeadlineExceeded} {
		got := ClassifyConnectionError(cause, CodeUnknown)
		if got.Code != CodeRetryable || !errors.Is(got, cause) {
			t.Fatalf("transport cause lost: %v", got)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, status := range []int{401, 403, 429, 503, 426} {
		res := &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"15"}}}
		got := classifyDialError(res, cause, now)
		want := map[int]ConnectionErrorCode{401: CodeUnknown, 403: CodeUnknown, 429: CodeRateLimited, 503: CodeRetryable, 426: CodeProtocolIncompatible}[status]
		if got.Code != want || !errors.Is(got, cause) {
			t.Fatalf("HTTP %d: %v", status, got)
		}
		if status == 429 && got.RetryAfter != 15*time.Second {
			t.Fatal("missing HTTP retry floor")
		}
	}
	if parseRetryAfter(now.Add(30*time.Second).Format(http.TimeFormat), now) != 30*time.Second || parseRetryAfter("-5", now) != 0 {
		t.Fatal("invalid Retry-After parsing")
	}
}

func TestReconnectPolicyBoundsAndCooldown(t *testing.T) {
	p := newReconnectPolicy(RemoteConfig{
		ReconnectMin: time.Second, ReconnectMax: 4 * time.Second,
		ReconnectFailureBudget: 3, ReconnectCooldown: 10 * time.Second,
	})
	middle := func(low, high time.Duration) time.Duration { return (low + high) / 2 }
	err := NewConnectionError(CodeRetryable, nil, 0)
	for i, want := range []time.Duration{1100 * time.Millisecond, 2 * time.Second, 10 * time.Second} {
		got, cooldown := p.failure(err, false, middle)
		if got != want || cooldown != (i == 2) {
			t.Fatalf("attempt %d: %s cooldown=%t", i, got, cooldown)
		}
	}
	got, cooldown := p.failure(err, false, func(_, high time.Duration) time.Duration { return high })
	if got != 10*time.Second || !cooldown {
		t.Fatal("failed half-open probe must reopen the circuit")
	}
	got, _ = p.failure(NewConnectionError(CodeRateLimited, nil, 50*time.Second), true, middle)
	if got != 50*time.Second || p.failures != 1 || p.next != 2*time.Second {
		t.Fatal("retry floor or stable reset not honored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(waitRemoteReconnect(ctx, nil, time.Hour), context.Canceled) {
		t.Fatal("wait did not respect cancellation")
	}
	health := &remoteSessionHealth{}
	now := time.Now()
	if health.stable(now) {
		t.Fatal("unverified session treated as stable")
	}
	health.confirmReady(now.Add(-stableReadyDuration))
	if health.stable(now) {
		t.Fatal("elapsed time without heartbeat evidence was treated as stable")
	}
	health.observe(now)
	if !health.stable(now) {
		t.Fatal("confirmed stable session not recognized")
	}
	health.readyAt.Store(0)
	if health.stable(now) {
		t.Fatal("invalidated session treated as stable")
	}
}

func TestReconnectPolicyFallbackAndJitter(t *testing.T) {
	config := RemoteConfig{ReconnectMin: time.Second, ReconnectMax: 30 * time.Second}
	if err := normalizeReconnectConfig(&config); err != nil {
		t.Fatal(err)
	}
	p := newReconnectPolicy(config)
	delay, cooldown := p.failure(NewConnectionError(CodeRateLimited, nil, 0), false, boundedJitter)
	if delay != config.ReconnectMax || cooldown {
		t.Fatal("rate limiting without a server floor did not slow reconnect")
	}
	for i := 0; i < 100; i++ {
		got := boundedJitter(time.Second, 2*time.Second)
		if got < time.Second || got > 2*time.Second {
			t.Fatal("jitter outside configured bounds")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		done <- waitRemoteReconnect(ctx, nil, time.Hour)
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost")
		}
	case <-time.After(time.Second):
		t.Fatal("backoff did not stop on cancellation")
	}
}

func TestPairingDiagnosticsPreserveSafeReasonAndHTTPStatus(t *testing.T) {
	private := "private-code-and-token"
	for _, reason := range []string{ReasonPairingExpired, ReasonPairingInvalid, ReasonPairingLocked, ReasonPairingProfileMismatch, ReasonPairingSettingsMismatch, ReasonPairingProofInvalid, ReasonPairingClockMismatch, ReasonPairingSuperseded} {
		err := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeCredentialRejected, Error: reason})
		got := ClassifyConnectionError(fmt.Errorf("wrapped: %w", err), CodeRetryable)
		if got.Code != CodeCredentialRejected || got.Reason != reason || !strings.Contains(got.Error(), reason) {
			t.Fatalf("diagnostic lost: %v", got)
		}
	}
	unsafe := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: CodeUnknown, Error: private})
	if strings.Contains(unsafe.Error(), private) {
		t.Fatal("untrusted remote diagnostic leaked")
	}
	for _, status := range []int{400, 401, 403, 404, 426, 429, 503} {
		got := ClassifyConnectionError(classifyDialError(&http.Response{StatusCode: status}, errors.New(private), time.Now()), CodeUnknown)
		if got.HTTPStatus != status || got.Reason == "" || !strings.Contains(got.Error(), fmt.Sprint(status)) || strings.Contains(got.Error(), private) || got.Code == CodeCredentialRejected {
			t.Fatalf("bad HTTP diagnostic: %v", got)
		}
	}
}
