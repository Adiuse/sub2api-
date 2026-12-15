package chatgptbrowseragent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

var errIdle = errors.New("profile idle")

func RunRemoteProfiles(ctx context.Context, base Config, names []string, remote RemoteConfig) error {
	return superviseRemote(ctx, base, names, remote, RunRemote)
}

func superviseRemote(ctx context.Context, base Config, names []string, remote RemoteConfig, run func(context.Context, Config, RemoteConfig) error) error {
	if remote.ControlDir != "" {
		info, err := os.Lstat(remote.ControlDir)
		if !filepath.IsAbs(remote.ControlDir) || err != nil || !info.IsDir() || !privateMode(info.Mode()) || remote.PairingCode != "" {
			return errors.New("profile controls require a private absolute directory and paired profiles")
		}
	}
	if len(names) > 8 || remote.IdleTimeout < 0 {
		return errors.New("maximum eight profiles and non-negative idle timeout required")
	}
	configs, err := localProfileConfigs(base, names)
	if err != nil {
		return err
	}
	if len(configs) > 1 && (remote.PairingCode != "" || remote.TokenFile != "") {
		return errors.New("pair profiles separately first, shared code or token file is forbidden")
	}
	if _, err := browserAgentWebSocketURL(remote.GatewayURL); err != nil {
		return err
	}
	results := make(chan error, len(configs))
	for _, cfg := range configs {
		go func(c Config) {
			log.Printf("profile %s starting", c.Profile)
			var err error
			for {
				for profilePaused(remote.ControlDir, c.Profile) && ctx.Err() == nil {
					_ = sleepContext(ctx, time.Second)
				}
				if ctx.Err() != nil {
					break
				}
				err = run(ctx, c, remote)
				if !errors.Is(err, errIdle) || !profilePaused(remote.ControlDir, c.Profile) || remote.PairingCode != "" {
					break
				}
				log.Printf("profile %s paused", c.Profile)
			}
			if errors.Is(err, errIdle) {
				log.Printf("profile %s idle, stopped", c.Profile)
				err = nil
			} else if err != nil {
				err = fmt.Errorf("profile %s: %w", c.Profile, err)
				log.Printf("profile %s offline", c.Profile)
			}
			results <- err
		}(cfg)
	}
	var failures []error
	for range configs {
		if err := <-results; err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Authentication and administrator confirmation are not idle time.
// A new ready acknowledgement starts a fresh inactivity interval.
func (h *remoteSessionHealth) idleDue(limit time.Duration, last time.Time, active int) bool {
	ready := h.readyAt.Load()
	if ready == 0 {
		return false
	}
	if since := time.Unix(0, ready); since.After(last) {
		last = since
	}
	return limit > 0 && active == 0 && time.Since(last) >= limit
}

// Resolve settings before starting the browser, including the profile-specific proxy.
func restoreProfile(c Config, remote RemoteConfig) (Config, error) {
	c, err := normalizeConfig(c)
	if err != nil {
		return Config{}, err
	}
	root := c.ConfigRoot
	if root == "" {
		root, err = os.UserConfigDir()
		if err != nil {
			return Config{}, err
		}
	}
	dir, err := ensureProfileDir(root, c.Browser, c.Profile)
	if err != nil {
		return Config{}, err
	}
	saved, err := loadRemoteCredential(remote.TokenFile, dir, c.Profile)
	if err != nil {
		return Config{}, err
	}
	s := saved.Settings
	if saved.Gateway != remote.GatewayURL || !s.Valid() || s.Browser != c.Browser {
		return Config{}, errors.New("credential lacks matching gateway or launch settings, pair this profile again")
	}
	if c.LaunchSettings() != (LaunchSettings{Browser: c.Browser}) && c.LaunchSettings() != s {
		return Config{}, errors.New("overrides differ from paired profile")
	}
	c.UserAgent, c.Locale, c.Timezone, c.Proxy = s.UserAgent, s.Locale, s.Timezone, s.Proxy
	return c, nil
}

func profilePaused(dir, profile string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, profile+".pause"))
	return !errors.Is(err, os.ErrNotExist)
}
