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
	flag.StringVar(&config.Profile, "profile", "default", "private Sub2API browser profile name")
	flag.StringVar(&config.ConfigRoot, "config-root", "", "absolute configuration root (defaults to the OS user config directory)")
	flag.StringVar(&config.UserAgent, "user-agent", "", "optional browser User-Agent override")
	flag.StringVar(&config.Locale, "locale", "", "optional browser locale override, for example en-US")
	flag.StringVar(&config.Timezone, "timezone", "", "optional IANA timezone override, for example Europe/Amsterdam")
	flag.DurationVar(&config.StartupTimeout, "startup-timeout", 25*time.Second, "maximum time to start and attach to the browser")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	agent, err := chatgptbrowseragent.Start(ctx, config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ChatGPT Browser Agent:", err)
		os.Exit(1)
	}
	defer func() { _ = agent.Close() }()

	fmt.Fprintf(os.Stderr, "ChatGPT Browser Agent is active for profile %q. The visible login window may be closed; the minimized background browser context remains active. Stop the agent with Ctrl+C.\n", config.Profile)
	if err := agent.Wait(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "ChatGPT Browser Agent stopped:", err)
		os.Exit(1)
	}
}
