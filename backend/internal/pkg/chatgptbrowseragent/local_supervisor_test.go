package chatgptbrowseragent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type stubLocalProfile struct {
	stopped  chan struct{}
	closed   atomic.Int32
	closeErr error
}

func (p *stubLocalProfile) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case <-p.stopped:
		return errors.New("browser stopped")
	}
}

func (p *stubLocalProfile) Close() error {
	p.closed.Add(1)
	return p.closeErr
}

func TestLocalProfileConfigsRejectDuplicatesBeforeStarting(t *testing.T) {
	started := 0
	err := runLocalProfiles(context.Background(), Config{}, []string{"work", " work "}, nil,
		func(context.Context, Config) (localProfileProcess, error) {
			started++
			return nil, nil
		})
	if err == nil || started != 0 {
		t.Fatalf("duplicate configuration was not rejected before startup: err=%v, starts=%d", err, started)
	}
}

func TestLocalProfileConfigsDefaultAndValidation(t *testing.T) {
	cfgs, err := localProfileConfigs(Config{}, nil)
	if err != nil || len(cfgs) != 1 || cfgs[0].Profile != "default" {
		t.Fatalf("default profile was not preserved: %v, %v", cfgs, err)
	}
	if _, err := localProfileConfigs(Config{}, []string{"valid", "../invalid"}); err == nil {
		t.Fatal("invalid profile was accepted")
	}
}

func TestLocalProfileSupervisorIsolatesFailureAndShutsDown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	work := &stubLocalProfile{stopped: make(chan struct{})}
	personal := &stubLocalProfile{stopped: make(chan struct{})}
	type status struct {
		profile string
		state   LocalProfileState
	}
	events := make(chan status, 8)
	result := make(chan error, 1)
	go func() {
		result <- runLocalProfiles(ctx, Config{}, []string{"failed", "work", "personal"}, func(profile string, state LocalProfileState) {
			events <- status{profile, state}
		}, func(_ context.Context, cfg Config) (localProfileProcess, error) {
			switch cfg.Profile {
			case "work":
				return work, nil
			case "personal":
				return personal, nil
			default:
				return nil, errors.New("startup failure")
			}
		})
	}()
	expect := func(profile string, state LocalProfileState) {
		t.Helper()
		select {
		case got := <-events:
			if got.profile != profile || got.state != state {
				t.Fatalf("status=%v, want %s %s", got, profile, state)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for profile status")
		}
	}
	expect("failed", LocalProfileStartFailed)
	expect("work", LocalProfileStarted)
	expect("personal", LocalProfileStarted)
	close(work.stopped)
	expect("work", LocalProfileOffline)
	if work.closed.Load() != 1 || personal.closed.Load() != 0 {
		t.Fatal("offline profile was not closed independently")
	}
	cancel()
	select {
	case got := <-events:
		if got.profile != "personal" || got.state != LocalProfileStopped {
			t.Fatalf("unexpected shutdown status: %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for shutdown")
	}
	select {
	case err := <-result:
		if err != nil || personal.closed.Load() != 1 {
			t.Fatalf("graceful shutdown failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not stop")
	}
}

func TestLocalProfileSupervisorReportsFailedShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	process := &stubLocalProfile{closeErr: errors.New("shutdown failed")}
	var final LocalProfileState
	err := runLocalProfiles(ctx, Config{}, nil, func(_ string, state LocalProfileState) {
		final = state
		if state == LocalProfileStarted {
			cancel()
		}
	}, func(context.Context, Config) (localProfileProcess, error) {
		return process, nil
	})
	if err == nil || final != LocalProfileOffline || process.closed.Load() != 1 {
		t.Fatalf("failed shutdown was reported as successful: %v, %s", err, final)
	}
}
