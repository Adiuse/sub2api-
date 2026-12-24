package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"golang.org/x/term"
)

var buildVersion = "dev"

func main() {
	var config chatgptbrowseragent.Config
	flag.StringVar(&config.Browser, "browser", "chromium", "local browser: chrome, chromium, or edge")
	var profiles []string
	var gatewayURL, pairingCode, tokenFile string
	var pairingCodePrompt bool
	flag.StringVar(&gatewayURL, "gateway-url", "", "Sub2API Gateway base URL; enables remote WSS mode")
	flag.StringVar(&pairingCode, "pairing-code", "", "single-use pairing code (visible in process arguments; prefer --pairing-code-prompt)")
	flag.BoolVar(&pairingCodePrompt, "pairing-code-prompt", false, "read the one-time pairing code from the terminal without echoing it")
	flag.StringVar(&tokenFile, "token-file", "", "private file used to persist the durable Browser Agent device credential")
	flag.Func("profile", "private local browser profile name; repeat for multiple profiles", func(value string) error {
		profiles = append(profiles, value)
		return nil
	})
	flag.StringVar(&config.ConfigRoot, "config-root", "", "absolute configuration root (defaults to the OS user config directory)")
	flag.StringVar(&config.UserAgent, "user-agent", "", "optional browser User-Agent override")
	flag.StringVar(&config.Locale, "locale", "", "optional browser locale override, for example en-US")
	flag.StringVar(&config.Proxy, "browser-proxy", "", "HTTP or SOCKS5 endpoint without credentials")
	flag.StringVar(&config.Timezone, "timezone", "", "optional IANA timezone override, for example Europe/Amsterdam")
	flag.DurationVar(&config.StartupTimeout, "startup-timeout", 25*time.Second, "maximum time to start and attach to the browser")
	version := flag.Bool("version", false, "show Agent build version")
	controls := flag.String("control-dir", "", "private directory for PROFILE.pause markers")
	idle := flag.Duration("idle-timeout", 0, "stop idle remote profiles after this duration, zero keeps them online")
	stopFile := flag.String("stop-file", "", "stop when this local service marker exists")
	reconnectMin := flag.Duration("reconnect-min", time.Second, "minimum reconnect delay")
	reconnectMax := flag.Duration("reconnect-max", 30*time.Second, "maximum exponential reconnect delay")
	reconnectBudget := flag.Int("reconnect-failure-budget", 5, "consecutive failures before cooldown")
	reconnectCooldown := flag.Duration("reconnect-cooldown", time.Minute, "cooldown before a recovery probe")
	flag.Parse()
	if *version {
		fmt.Println("chatgpt-browser-agent", buildVersion)
		return
	}
	if len(profiles) > 1 && pairingCodePrompt {
		fmt.Fprintln(os.Stderr, "pair one profile at a time")
		os.Exit(2)
	}

	if pairingCodePrompt {
		if gatewayURL == "" || pairingCode != "" {
			fmt.Fprintln(os.Stderr, "--pairing-code-prompt requires --gateway-url and cannot be combined with --pairing-code")
			os.Exit(2)
		}
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintln(os.Stderr, "--pairing-code-prompt requires an interactive terminal")
			os.Exit(2)
		}
		fmt.Fprint(os.Stderr, "Pairing code (input hidden): ")
		code, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Could not read pairing code:", err)
			os.Exit(2)
		}
		pairingCode = strings.TrimSpace(string(code))
		if pairingCode == "" {
			fmt.Fprintln(os.Stderr, "Pairing code cannot be empty")
			os.Exit(2)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *stopFile != "" {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if _, err := os.Stat(*stopFile); err == nil {
						stop()
						return
					}
				}
			}
		}()
	}

	if gatewayURL != "" {
		var ownerLoginReady func(context.Context) error
		if pairingCode != "" && term.IsTerminal(int(os.Stdin.Fd())) {
			ownerLoginReady = confirmManualLogin
		}
		err := chatgptbrowseragent.RunRemoteProfiles(ctx, config, profiles, chatgptbrowseragent.RemoteConfig{
			IdleTimeout:            *idle,
			ControlDir:             *controls,
			GatewayURL:             gatewayURL,
			PairingCode:            pairingCode,
			TokenFile:              tokenFile,
			ReconnectMin:           *reconnectMin,
			ReconnectMax:           *reconnectMax,
			ReconnectFailureBudget: *reconnectBudget,
			ReconnectCooldown:      *reconnectCooldown,
			OwnerLoginReady:        ownerLoginReady,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "ChatGPT Browser Agent stopped:", err)
			os.Exit(1)
		}
		return
	}
	if pairingCode != "" || tokenFile != "" {
		fmt.Fprintln(os.Stderr, "--pairing-code and --token-file require --gateway-url")
		os.Exit(2)
	}
	if err := chatgptbrowseragent.RunLocalProfiles(ctx, config, profiles, func(profile string, state chatgptbrowseragent.LocalProfileState) {
		fmt.Fprintf(os.Stderr, "Local browser profile %q: %s (authentication not verified)\n", profile, state)
	}); err != nil {
		fmt.Fprintln(os.Stderr, "ChatGPT Browser Agent stopped:", err)
		os.Exit(1)
	}
}

// The owner interacts with the genuine visible browser. No automatic
// login, challenge handling, or account verification occurs at this prompt.
func confirmManualLogin(ctx context.Context) error {
	return waitForExplicitLoginConfirmation(ctx, os.Stdin, os.Stderr)
}

// A newline left in the terminal input after hidden code entry must not
// count as deliberate confirmation of completed sign-in.
func waitForExplicitLoginConfirmation(ctx context.Context, input io.Reader, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintln(output, "One login window is open. Complete sign-in manually in that window. When finished, type READY and press Enter here (Ctrl+C to cancel).")
	result := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(input)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				result <- fmt.Errorf("manual login confirmation interrupted: %w", err)
				return
			}
			if strings.TrimRight(line, "\r\n") == "READY" {
				result <- nil
				return
			}
			if ctx.Err() != nil {
				result <- ctx.Err()
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-result:
		if err != nil {
			return err
		}
		return ctx.Err()
	}
}
