package chatgptbrowseragent

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRemoteProfileIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := make(chan string, 2)
	done := make(chan error, 1)
	fail := errors.New("one browser stopped")
	remote := RemoteConfig{GatewayURL: "https://gateway.invalid"}
	go func() {
		done <- superviseRemote(ctx, Config{}, []string{"work", "home"}, remote, func(ctx context.Context, cfg Config, remote RemoteConfig) error {
			started <- cfg.Profile
			if cfg.Profile == "work" {
				return fail
			}
			<-ctx.Done()
			return nil
		})
	}()
	seen := map[string]bool{}
	for range 2 {
		select {
		case name := <-started:
			seen[name] = true
		case <-ctx.Done():
			t.Fatal("profile startup blocked")
		}
	}
	if !seen["work"] || !seen["home"] {
		t.Fatal("profile identity lost")
	}
	cancel()
	if !errors.Is(<-done, fail) {
		t.Fatal("profile failure lost")
	}
	remote.TokenFile = "shared"
	if superviseRemote(t.Context(), Config{}, []string{"a", "b"}, remote, nil) == nil {
		t.Fatal("shared credential accepted")
	}
}

func TestRemoteIdleRequiresReadiness(t *testing.T) {
	var health remoteSessionHealth
	last := time.Now().Add(-time.Hour)
	if health.idleDue(time.Minute, last, 0) {
		t.Fatal("login or confirmation counted as idle")
	}
	health.confirmReady(time.Now())
	if health.idleDue(time.Minute, last, 0) {
		t.Fatal("idle timer was not reset on ready")
	}
	health.confirmReady(last)
	if health.idleDue(time.Minute, time.Now(), 0) {
		t.Fatal("recent request ignored")
	}
	if health.idleDue(time.Minute, last, 1) || health.idleDue(0, last, 0) || !health.idleDue(time.Minute, last, 0) {
		t.Fatal("idle guard failed")
	}
	health.readyAt.Store(0)
	if health.idleDue(time.Minute, last, 0) {
		t.Fatal("reauthentication counted as idle")
	}
}
