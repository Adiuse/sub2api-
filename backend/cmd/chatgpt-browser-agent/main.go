package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
)

func main() {
	var config chatgptbrowseragent.Config
	flag.StringVar(&config.Browser, "browser", "chromium", "local browser: chrome, chromium, or edge")
	var profiles []string
	flag.Func("profile", "private local browser profile name; repeat for multiple profiles", func(value string) error {
		profiles = append(profiles, value)
		return nil
	})
	flag.StringVar(&config.ConfigRoot, "config-root", "", "absolute configuration root (defaults to the OS user config directory)")
	flag.StringVar(&config.UserAgent, "user-agent", "", "optional browser User-Agent override")
	flag.StringVar(&config.Locale, "locale", "", "optional browser locale override, for example en-US")
	flag.StringVar(&config.Timezone, "timezone", "", "optional IANA timezone override, for example Europe/Amsterdam")
	flag.DurationVar(&config.StartupTimeout, "startup-timeout", 25*time.Second, "maximum time to start and attach to the browser")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := chatgptbrowseragent.RunLocalProfiles(ctx, config, profiles, func(profile string, state chatgptbrowseragent.LocalProfileState) {
		fmt.Fprintf(os.Stderr, "Local browser profile %q: %s (authentication not verified)\n", profile, state)
	}); err != nil {
		fmt.Fprintln(os.Stderr, "ChatGPT Browser Agent stopped:", err)
		os.Exit(1)
	}
}
