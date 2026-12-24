package chatgptbrowseragent

import (
	"context"
	"errors"
	"fmt"
)

// LocalProfileState describes only the local browser process. It does not
// imply that the profile is signed in or authorized for Gateway routing.
type LocalProfileState string

const (
	LocalProfileStarted     LocalProfileState = "browser_started"
	LocalProfileStartFailed LocalProfileState = "browser_start_failed"
	LocalProfileOffline     LocalProfileState = "browser_offline"
	LocalProfileStopped     LocalProfileState = "browser_stopped"
)

type localProfileProcess interface {
	Wait(context.Context) error
	Close() error
}

type localProfileStarter func(context.Context, Config) (localProfileProcess, error)

// RunLocalProfiles supervises explicitly selected local profiles in one
// process. It does not bind accounts, verify identities or expose a transport.
func RunLocalProfiles(ctx context.Context, base Config, names []string, report func(string, LocalProfileState)) error {
	return runLocalProfiles(ctx, base, names, report, func(ctx context.Context, cfg Config) (localProfileProcess, error) {
		return startBrowser(ctx, cfg, false)
	})
}

func localProfileConfigs(base Config, names []string) ([]Config, error) {
	if len(names) == 0 {
		names = []string{base.Profile}
	}
	configs := make([]Config, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		cfg := base
		cfg.Profile = name
		normalized, err := normalizeConfig(cfg)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[normalized.Profile]; exists {
			return nil, fmt.Errorf("duplicate local browser profile %q", normalized.Profile)
		}
		seen[normalized.Profile] = struct{}{}
		configs = append(configs, normalized)
	}
	return configs, nil
}

func runLocalProfiles(ctx context.Context, base Config, names []string, report func(string, LocalProfileState), start localProfileStarter) error {
	if ctx == nil {
		ctx = context.Background()
	}
	configs, err := localProfileConfigs(base, names)
	if err != nil {
		return err
	}
	if report == nil {
		report = func(string, LocalProfileState) {}
	}
	type completion struct {
		profile string
		state   LocalProfileState
		err     error
	}
	finished := make(chan completion, len(configs))
	active := 0
	for _, cfg := range configs {
		if ctx.Err() != nil {
			break
		}
		process, err := start(ctx, cfg)
		if err != nil || process == nil {
			report(cfg.Profile, LocalProfileStartFailed)
			continue
		}
		active++
		report(cfg.Profile, LocalProfileStarted)
		go func(profile string, process localProfileProcess) {
			_ = process.Wait(ctx)
			closeErr := process.Close()
			state := LocalProfileOffline
			if ctx.Err() != nil && closeErr == nil {
				state = LocalProfileStopped
			}
			finished <- completion{profile: profile, state: state, err: closeErr}
		}(cfg.Profile, process)
	}
	if active == 0 && ctx.Err() == nil {
		return errors.New("no local browser profiles started")
	}
	var shutdownFailed bool
	for active > 0 {
		event := <-finished
		active--
		shutdownFailed = shutdownFailed || event.err != nil
		report(event.profile, event.state)
	}
	if shutdownFailed {
		return errors.New("one or more local browser processes could not be stopped")
	}
	if ctx.Err() != nil {
		return nil
	}
	return errors.New("all local browser profiles are offline")
}
