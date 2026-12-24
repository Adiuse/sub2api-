package chatgptbrowseragent

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	chatGPTOrigin                = "https://chatgpt.com"
	chatGPTURL                   = chatGPTOrigin + "/"
	bindingName                  = "__sub2apiAgentEmit"
	agentWorldName               = "sub2api-browser-agent"
	maxRequestBodyBytes          = 16 << 20
	maxRequestHeader             = 64 << 10
	maxConcurrentBrowserRequests = 4
)

var (
	profileNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	localePattern      = regexp.MustCompile(`^[A-Za-z]{2,3}([_-][A-Za-z0-9]{2,8})*$`)
	browserCommands    = map[string][]string{
		"chrome":   {"google-chrome-stable", "google-chrome"},
		"chromium": {"chromium", "chromium-browser"},
		"edge":     {"microsoft-edge-stable", "microsoft-edge"},
	}
	requestHeaderAllowlist = map[string]struct{}{
		"accept": {}, "content-type": {}, "oai-language": {},
		"oai-device-id": {}, "oai-session-id": {}, "x-oai-turn-trace-id": {},
	}
	responseHeaderAllowlist = map[string]struct{}{
		"content-type": {}, "retry-after": {}, "x-request-id": {},
		"openai-processing-ms": {}, "openai-model": {},
	}
)

type Config struct {
	Browser        string
	Profile        string
	ConfigRoot     string
	UserAgent      string
	Locale         string
	Timezone       string
	Proxy          string
	StartupTimeout time.Duration
}

// Request is retained for source compatibility. Fetch accepts only the three
// typed operations defined by Contract v1; arbitrary HTTP tunneling is rejected.
type Request struct {
	Method  string
	Path    string
	Headers map[string]string
	Body    []byte
}

type browserRequest struct {
	Media       *MediaTurn
	OperationID OperationID
	Method      string
	Path        string
	Headers     map[string]string
	Body        []byte
}

type ResponseEvent struct {
	Type    string
	Status  int
	Headers map[string]string
	Data    string
}

type wireRequest struct {
	Media       *MediaTurn        `json:"media,omitempty"`
	RequestID   string            `json:"request_id"`
	OperationID OperationID       `json:"operation_id"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Headers     map[string]string `json:"headers"`
	BodyBase64  string            `json:"body_base64,omitempty"`
}

type wireEvent struct {
	RequestID string            `json:"request_id"`
	Type      string            `json:"type"`
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Data      string            `json:"data,omitempty"`
	Error     string            `json:"error,omitempty"`
}

type requestWaiter struct {
	events    chan wireEvent
	done      chan struct{}
	contextID int64
}

type Agent struct {
	config            Config
	profileDir        string
	deviceID          string
	identityMu        sync.Mutex
	dotUIMu           sync.Mutex
	boundIdentityID   string
	bindingAccountID  int64
	bindingProfileID  string
	profileVerifiedAt time.Time
	process           *exec.Cmd
	profileLock       *os.File
	lockOnce          sync.Once
	processDone       chan error
	done              chan struct{}
	cdp               *cdpClient
	visibleSession    string
	hiddenSession     string
	requestsMu        sync.RWMutex
	originMu          sync.Mutex
	requestSlots      chan struct{}
	requests          map[string]*requestWaiter
	closeOnce         sync.Once
	closeErr          error
}

func Start(ctx context.Context, config Config) (*Agent, error) {
	return startBrowser(ctx, config, true)
}

// A login-only start opens the visible browser without creating or
// navigating a second page. The caller must explicitly begin background
// processing after the owner has finished interacting with the browser.
func startBrowser(ctx context.Context, config Config, background bool) (*Agent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	config, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		return nil, errors.New("ChatGPT Browser Agent unsupported platform")
	}
	root := config.ConfigRoot
	if root == "" {
		root, err = os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user config directory: %w", err)
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("create browser agent config root: %w", err)
	}
	profileDir, err := ensureProfileDir(root, config.Browser, config.Profile)
	if err != nil {
		return nil, err
	}
	profileLock, err := acquireProfileLock(filepath.Join(profileDir, ".agent.lock"))
	if err != nil {
		return nil, err
	}
	keepProfileLock := false
	defer func() {
		if !keepProfileLock {
			_ = releaseProfileLock(profileLock)
		}
	}()

	marker := filepath.Join(profileDir, "DevToolsActivePort")
	if info, statErr := os.Lstat(marker); statErr == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("browser debugging marker is not a regular file")
		}
		if port, readErr := readDevToolsPort(marker); readErr == nil {
			if _, endpointErr := devToolsWebSocketURL(port); endpointErr == nil {
				return nil, errors.New("this browser profile is already running with remote debugging; stop its existing agent before starting another")
			}
		}
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("remove stale browser debugging marker: %w", err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect browser debugging marker: %w", statErr)
	}

	executable, err := findBrowser(config.Browser)
	if err != nil {
		return nil, err
	}
	command := exec.Command(executable, launchArgs(profileDir, config)...)
	if config.Timezone != "" {
		command.Env = append(os.Environ(), "TZ="+config.Timezone)
	}
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start local browser: %w", err)
	}

	deviceID, err := newOperationUUID()
	if err != nil {
		return nil, err
	}
	a := &Agent{
		config:       config,
		profileDir:   profileDir,
		deviceID:     deviceID,
		profileLock:  profileLock,
		process:      command,
		processDone:  make(chan error, 1),
		done:         make(chan struct{}),
		requests:     make(map[string]*requestWaiter),
		requestSlots: make(chan struct{}, maxConcurrentBrowserRequests),
	}
	go func() {
		a.processDone <- command.Wait()
		close(a.done)
	}()
	keepProfileLock = true

	fail := func(startErr error) (*Agent, error) {
		_ = a.Close()
		return nil, startErr
	}
	startupCtx, cancel := context.WithTimeout(ctx, config.StartupTimeout)
	defer cancel()
	port, err := waitForDevToolsPort(startupCtx, marker, a.done)
	if err != nil {
		return fail(err)
	}
	endpoint, err := devToolsWebSocketURL(port)
	if err != nil {
		return fail(err)
	}
	a.cdp, err = dialCDP(startupCtx, endpoint)
	if err != nil {
		return fail(err)
	}
	if err := a.initializePageTargets(startupCtx, background); err != nil {
		return fail(err)
	}
	return a, nil
}

func (a *Agent) initializePageTargets(ctx context.Context, background bool) error {
	visible, err := a.createPageTarget(ctx, false)
	if err != nil {
		return err
	}
	a.visibleSession = visible
	if background {
		return a.startBackground(ctx)
	}
	return nil
}

// Called once, before remote operations/events are started.
func (a *Agent) startBackground(ctx context.Context) error {
	if a.hiddenSession != "" {
		return nil
	}
	session, err := a.createPageTarget(ctx, true)
	if err != nil {
		return err
	}
	a.hiddenSession = session
	go a.dispatchEvents()
	return nil
}

func normalizeConfig(config Config) (Config, error) {
	config.Browser = strings.ToLower(strings.TrimSpace(config.Browser))
	if config.Browser == "" {
		config.Browser = "chromium"
	}
	if len(browserCommands[config.Browser]) == 0 {
		return Config{}, errors.New("unsupported browser; choose chrome, chromium, or edge")
	}
	config.Profile = strings.TrimSpace(config.Profile)
	if config.Profile == "" {
		config.Profile = "default"
	}
	if !profileNamePattern.MatchString(config.Profile) {
		return Config{}, errors.New("profile name must contain 1-32 lowercase letters, digits, underscores, or hyphens")
	}
	config.ConfigRoot = strings.TrimSpace(config.ConfigRoot)
	if config.ConfigRoot != "" && !filepath.IsAbs(config.ConfigRoot) {
		return Config{}, errors.New("browser agent config root must be an absolute path")
	}
	if config.Proxy != "" {
		u, err := url.Parse(config.Proxy)
		if err != nil || len(config.Proxy) > 280 || !proxyPattern.MatchString(config.Proxy) {
			return Config{}, errors.New("invalid browser proxy endpoint")
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port > 65535 {
			return Config{}, errors.New("invalid browser proxy port")
		}
	}
	config.UserAgent = strings.TrimSpace(config.UserAgent)
	if len(config.UserAgent) > 512 || containsForbiddenControl(config.UserAgent) {
		return Config{}, errors.New("browser agent User-Agent override is invalid")
	}
	config.Locale = strings.TrimSpace(config.Locale)
	if config.Locale != "" && !localePattern.MatchString(config.Locale) {
		return Config{}, errors.New("browser agent locale is invalid")
	}
	config.Timezone = strings.TrimSpace(config.Timezone)
	if config.Timezone != "" {
		if _, err := time.LoadLocation(config.Timezone); err != nil {
			return Config{}, errors.New("browser agent timezone must be a valid IANA timezone")
		}
	}
	if config.StartupTimeout <= 0 {
		config.StartupTimeout = 25 * time.Second
	}
	if config.StartupTimeout > 60*time.Second {
		return Config{}, errors.New("browser agent startup timeout must not exceed 60 seconds")
	}
	return config, nil
}

func ensureProfileDir(configRoot, browser, profile string) (string, error) {
	if !filepath.IsAbs(configRoot) || len(browserCommands[browser]) == 0 || !profileNamePattern.MatchString(profile) {
		return "", errors.New("invalid local browser profile selection")
	}
	current := filepath.Clean(configRoot)
	for _, segment := range []string{"sub2api", "chatgpt-browser", "profiles", browser, profile} {
		current = filepath.Join(current, segment)
		if err := os.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("create private browser profile directory: %w", err)
		}
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("browser profile path must contain only ordinary directories")
		}
		if err := os.Chmod(current, 0700); err != nil {
			return "", fmt.Errorf("secure browser profile directory: %w", err)
		}
	}
	return current, nil
}

func findBrowser(browser string) (string, error) {
	if runtime.GOOS == "darwin" {
		name := map[string]string{"chrome": "Google Chrome", "edge": "Microsoft Edge", "chromium": "Chromium"}[browser]
		home, _ := os.UserHomeDir()
		for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if path, err := exec.LookPath(filepath.Join(root, name+".app", "Contents", "MacOS", name)); err == nil {
				return path, nil
			}
		}
	}
	if runtime.GOOS == "windows" {
		name := map[string]string{"chrome": "Google/Chrome/Application/chrome.exe", "edge": "Microsoft/Edge/Application/msedge.exe", "chromium": "Chromium/Application/chrome.exe"}[browser]
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if root := os.Getenv(key); filepath.IsAbs(root) {
				if path, err := exec.LookPath(filepath.Join(root, name)); err == nil {
					return path, nil
				}
			}
		}
	}
	for _, name := range browserCommands[browser] {
		if executable, err := exec.LookPath(name); err == nil {
			return executable, nil
		}
	}
	return "", fmt.Errorf("selected browser %q is not installed", browser)
}

func browserArgs(profileDir string) []string {
	return []string{
		"--user-data-dir=" + profileDir,
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=0",
		"--no-first-run",
		"--no-default-browser-check",
		"--new-window",
		"about:blank",
	}
}

func readDevToolsPort(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("browser debugging marker is not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), string(byte(10)))
	if len(lines) < 2 {
		return 0, errors.New("browser debugging marker is incomplete")
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("browser debugging marker contains an invalid port")
	}
	return port, nil
}

func waitForDevToolsPort(ctx context.Context, marker string, processDone <-chan struct{}) (int, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if port, err := readDevToolsPort(marker); err == nil {
			if _, endpointErr := devToolsWebSocketURL(port); endpointErr == nil {
				return port, nil
			}
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("wait for local browser debugging endpoint: %w", ctx.Err())
		case <-processDone:
			return 0, errors.New("browser exited before its debugging endpoint became ready")
		case <-ticker.C:
		}
	}
}

func devToolsWebSocketURL(port int) (string, error) {
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json/version", port)
	client := &http.Client{
		Timeout: 1500 * time.Millisecond,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			DialContext:       (&net.Dialer{Timeout: time.Second}).DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("browser debugging endpoint returned HTTP %d", response.StatusCode)
	}
	var version struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&version); err != nil {
		return "", err
	}
	parsed, err := url.Parse(version.WebSocketDebuggerURL)
	if err != nil || parsed.Scheme != "ws" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || !strings.HasPrefix(parsed.Path, "/devtools/browser/") {
		return "", errors.New("browser returned an invalid debugging WebSocket URL")
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		return "", errors.New("browser debugging WebSocket must be bound to loopback")
	}
	actualPort, err := strconv.Atoi(portText)
	if err != nil || actualPort != port {
		return "", errors.New("browser debugging WebSocket port does not match its local endpoint")
	}
	parsed.Host = net.JoinHostPort("127.0.0.1", portText)
	return parsed.String(), nil
}

func (a *Agent) createPageTarget(ctx context.Context, hidden bool) (string, error) {
	var target struct {
		TargetID string `json:"targetId"`
	}
	// The launcher already opens about:blank. Reuse its unique page
	// instead of making a redundant login tab. Never close or adopt an
	// arbitrary existing page when the initial target is ambiguous.
	if !hidden {
		var existing struct {
			TargetInfos []struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
				URL      string `json:"url"`
				Attached bool   `json:"attached"`
			} `json:"targetInfos"`
		}
		if err := a.cdp.command(ctx, "", "Target.getTargets", map[string]any{}, &existing); err == nil {
			for _, info := range existing.TargetInfos {
				if info.Type == "page" && info.URL == "about:blank" && !info.Attached && info.TargetID != "" {
					if target.TargetID != "" {
						target.TargetID = ""
						break
					}
					target.TargetID = info.TargetID
				}
			}
		}
	}
	if target.TargetID == "" {
		if err := a.cdp.command(ctx, "", "Target.createTarget", map[string]any{
			"url": "about:blank", "newWindow": hidden,
		}, &target); err != nil {
			return "", fmt.Errorf("create browser page target: %w", err)
		}
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := a.cdp.command(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": target.TargetID, "flatten": true,
	}, &attached); err != nil {
		return "", fmt.Errorf("attach to browser page target: %w", err)
	}
	session := attached.SessionID
	if err := a.cdp.command(ctx, session, "Page.enable", map[string]any{}, nil); err != nil {
		return "", err
	}
	if err := a.cdp.command(ctx, session, "Runtime.enable", map[string]any{}, nil); err != nil {
		return "", err
	}
	if err := a.applyFingerprint(ctx, session); err != nil {
		return "", err
	}
	if hidden {
		if err := a.cdp.command(ctx, session, "Runtime.addBinding", map[string]any{
			"name": bindingName, "executionContextName": agentWorldName,
		}, nil); err != nil {
			return "", fmt.Errorf("install browser fetch event binding: %w", err)
		}
	}
	if hidden {
		var window struct {
			WindowID int `json:"windowId"`
		}
		if err := a.cdp.command(ctx, "", "Browser.getWindowForTarget", map[string]any{"targetId": target.TargetID}, &window); err != nil {
			return "", fmt.Errorf("resolve background browser window: %w", err)
		}
		if err := a.cdp.command(ctx, "", "Browser.setWindowBounds", map[string]any{
			"windowId": window.WindowID,
			"bounds":   map[string]any{"windowState": "minimized"},
		}, nil); err != nil {
			return "", fmt.Errorf("minimize background browser window: %w", err)
		}
	}
	if err := a.cdp.command(ctx, session, "Page.navigate", map[string]any{"url": chatGPTURL}, nil); err != nil {
		return "", fmt.Errorf("navigate browser profile to ChatGPT: %w", err)
	}
	if !hidden {
		if err := a.cdp.command(ctx, "", "Target.activateTarget", map[string]any{"targetId": target.TargetID}, nil); err != nil {
			return "", fmt.Errorf("activate visible ChatGPT window: %w", err)
		}
	}
	if err := a.waitForDocumentReady(ctx, session); err != nil {
		return "", err
	}
	return session, nil
}

func (a *Agent) applyFingerprint(ctx context.Context, session string) error {
	if a.config.UserAgent != "" {
		params := map[string]any{"userAgent": a.config.UserAgent}
		if a.config.Locale != "" {
			params["acceptLanguage"] = strings.ReplaceAll(a.config.Locale, "_", "-")
		}
		if err := a.cdp.command(ctx, session, "Emulation.setUserAgentOverride", params, nil); err != nil {
			return fmt.Errorf("apply browser User-Agent: %w", err)
		}
	}
	if a.config.Locale != "" {
		if err := a.cdp.command(ctx, session, "Emulation.setLocaleOverride", map[string]any{"locale": strings.ReplaceAll(a.config.Locale, "_", "-")}, nil); err != nil {
			return fmt.Errorf("apply browser locale: %w", err)
		}
	}
	if a.config.Timezone != "" {
		if err := a.cdp.command(ctx, session, "Emulation.setTimezoneOverride", map[string]any{"timezoneId": a.config.Timezone}, nil); err != nil {
			return fmt.Errorf("apply browser timezone: %w", err)
		}
	}
	return nil
}

func (a *Agent) waitForDocumentReady(ctx context.Context, session string) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var result struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		err := a.cdp.command(ctx, session, "Runtime.evaluate", map[string]any{
			"expression":    "location.href + '|' + document.readyState",
			"returnByValue": true,
		}, &result)
		if err == nil {
			parts := strings.SplitN(result.Result.Value, "|", 2)
			if len(parts) == 2 && parts[0] != "about:blank" && (parts[1] == "interactive" || parts[1] == "complete") {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for ChatGPT browser page: %w", ctx.Err())
		case <-a.done:
			return errors.New("browser exited while loading ChatGPT")
		case <-ticker.C:
		}
	}
}

func (a *Agent) ensureChatGPTOrigin(ctx context.Context) error {
	a.originMu.Lock()
	defer a.originMu.Unlock()
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	var result struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := a.cdp.command(ctx, a.hiddenSession, "Runtime.evaluate", map[string]any{
		"expression":    "location.origin + '|' + document.readyState",
		"returnByValue": true,
	}, &result); err == nil {
		parts := strings.SplitN(result.Result.Value, "|", 2)
		if len(parts) == 2 && parts[0] == chatGPTOrigin && (parts[1] == "interactive" || parts[1] == "complete") {
			return nil
		}
	}
	if err := a.cdp.command(ctx, a.hiddenSession, "Page.navigate", map[string]any{"url": chatGPTURL}, nil); err != nil {
		return fmt.Errorf("navigate background browser context to ChatGPT: %w", err)
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		var current struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		err := a.cdp.command(ctx, a.hiddenSession, "Runtime.evaluate", map[string]any{
			"expression":    "location.origin + '|' + document.readyState",
			"returnByValue": true,
		}, &current)
		if err == nil {
			parts := strings.SplitN(current.Result.Value, "|", 2)
			if len(parts) == 2 && parts[0] == chatGPTOrigin && (parts[1] == "interactive" || parts[1] == "complete") {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("background browser context is not signed in to ChatGPT or did not finish loading: %w", ctx.Err())
		case <-a.done:
			return errors.New("browser exited while restoring the ChatGPT context")
		case <-ticker.C:
		}
	}
}

func (a *Agent) dispatchEvents() {
	for message := range a.cdp.Events() {
		if message.Method != "Runtime.bindingCalled" || message.SessionID != a.hiddenSession {
			continue
		}
		var params struct {
			Name               string `json:"name"`
			Payload            string `json:"payload"`
			ExecutionContextID int64  `json:"executionContextId"`
		}
		if err := json.Unmarshal(message.Params, &params); err != nil || params.Name != bindingName {
			continue
		}
		var event wireEvent
		if err := json.Unmarshal([]byte(params.Payload), &event); err != nil || event.RequestID == "" {
			continue
		}
		a.requestsMu.RLock()
		waiter := a.requests[event.RequestID]
		a.requestsMu.RUnlock()
		if waiter == nil || !matchesAgentExecutionContext(waiter.contextID, params.ExecutionContextID) {
			continue
		}
		select {
		case waiter.events <- event:
		case <-waiter.done:
			continue
		case <-a.done:
			return
		case <-a.cdp.done:
			return
		}
	}
}

// Fetch is intentionally disabled: accepting caller-selected HTTP paths would
// reintroduce a generic authenticated browser tunnel and bypass identity binding.
// Use Execute with an account/profile binding and a registered Contract v1 operation.
func (a *Agent) Fetch(ctx context.Context, request Request, emit func(ResponseEvent) error) error {
	return errors.New("generic Browser Agent Fetch is disabled; use a typed Execute operation")
}

func (a *Agent) fetch(ctx context.Context, request browserRequest, emit func(ResponseEvent) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		return errors.New("browser agent response callback is nil")
	}
	var err error
	if a == nil || a.cdp == nil || a.hiddenSession == "" {
		return errors.New("browser agent is not ready")
	}
	select {
	case a.requestSlots <- struct{}{}:
		defer func() { <-a.requestSlots }()
	case <-ctx.Done():
		return ctx.Err()
	case <-a.done:
		return errors.New("browser process exited")
	}
	if err := a.ensureChatGPTOrigin(ctx); err != nil {
		return err
	}
	contextID, err := a.createAgentExecutionContext(ctx)
	if err != nil {
		return err
	}
	requestID, err := randomID()
	if err != nil {
		return err
	}
	waiter := &requestWaiter{events: make(chan wireEvent, 32), done: make(chan struct{}), contextID: contextID}
	a.requestsMu.Lock()
	a.requests[requestID] = waiter
	a.requestsMu.Unlock()
	defer func() {
		a.requestsMu.Lock()
		delete(a.requests, requestID)
		a.requestsMu.Unlock()
		close(waiter.done)
	}()

	input := wireRequest{Media: request.Media, RequestID: requestID, OperationID: request.OperationID, Method: request.Method, Path: request.Path, Headers: request.Headers}
	if len(request.Body) > 0 {
		input.BodyBase64 = base64.StdEncoding.EncodeToString(request.Body)
	}
	inputJSON, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode browser request: %w", err)
	}
	quotedInput, err := json.Marshal(string(inputJSON))
	if err != nil {
		return fmt.Errorf("encode browser request script: %w", err)
	}
	evalDone := make(chan error, 1)
	go func() {
		var result struct {
			ExceptionDetails *struct {
				Text string `json:"text"`
			} `json:"exceptionDetails"`
		}
		err := a.cdp.command(ctx, a.hiddenSession, "Runtime.evaluate", map[string]any{
			"expression":    fetchExpression(string(quotedInput)),
			"contextId":     contextID,
			"awaitPromise":  true,
			"returnByValue": true,
			"userGesture":   true,
		}, &result)
		if err == nil && result.ExceptionDetails != nil {
			err = errors.New("browser fetch script failed")
		}
		evalDone <- err
	}()

	evalFinished := false
	var evalErr error
	doneEvent := false
	for {
		if evalFinished && doneEvent {
			return evalErr
		}
		select {
		case event := <-waiter.events:
			switch event.Type {
			case "headers":
				if err := emit(ResponseEvent{Type: event.Type, Status: event.Status, Headers: filterResponseHeaders(event.Headers)}); err != nil {
					a.abortFetch(requestID, contextID)
					return err
				}
			case "chunk":
				if event.Data != "" {
					if err := emit(ResponseEvent{Type: event.Type, Data: event.Data}); err != nil {
						a.abortFetch(requestID, contextID)
						return err
					}
				}
			case "done":
				doneEvent = true
			case "error":
				switch event.Error {
				case "response_too_large":
					return ErrResponseTooLarge
				case "unsupported_upstream_version":
					return ErrUnsupportedUpstream
				}
				return errors.New("browser fetch failed")
			}
		case err := <-evalDone:
			evalFinished, evalErr = true, err
			if err != nil {
				return err
			}
		case <-ctx.Done():
			a.abortFetch(requestID, contextID)
			return ctx.Err()
		case <-a.done:
			return errors.New("browser process exited")
		case <-a.cdp.done:
			return errors.New("browser debugging connection closed")
		}
	}
}

func matchesAgentExecutionContext(expected, actual int64) bool {
	return expected > 0 && actual > 0 && expected == actual
}

func (a *Agent) createAgentExecutionContext(ctx context.Context) (int64, error) {
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := a.cdp.command(ctx, a.hiddenSession, "Page.getFrameTree", map[string]any{}, &tree); err != nil {
		return 0, fmt.Errorf("resolve ChatGPT main frame for isolated Agent execution: %w", err)
	}
	if tree.FrameTree.Frame.ID == "" {
		return 0, errors.New("ChatGPT main frame is unavailable for isolated Agent execution")
	}
	var world struct {
		ExecutionContextID int64 `json:"executionContextId"`
	}
	if err := a.cdp.command(ctx, a.hiddenSession, "Page.createIsolatedWorld", map[string]any{
		"frameId": tree.FrameTree.Frame.ID, "worldName": agentWorldName, "grantUniveralAccess": false,
	}, &world); err != nil {
		return 0, fmt.Errorf("create isolated Browser Agent execution world: %w", err)
	}
	if world.ExecutionContextID <= 0 {
		return 0, errors.New("browser returned an invalid isolated execution context")
	}
	return world.ExecutionContextID, nil
}

func fetchExpression(quotedInput string) string {
	return `(async () => {
const input = JSON.parse(` + quotedInput + `);
const emit = (type, extra = {}) => globalThis.` + bindingName + `(JSON.stringify({request_id: input.request_id, type, ...extra}));
const emitText = (text) => {
  let chunk = "";
  for (const character of text) {
    if (chunk.length && chunk.length + character.length > 4096) {
      emit("chunk", {data: chunk});
      chunk = "";
    }
    chunk += character;
  }
  if (chunk) emit("chunk", {data: chunk});
};
const requests = globalThis.__sub2apiAgentRequests || (globalThis.__sub2apiAgentRequests = new Map());
const controller = new AbortController();
requests.set(input.request_id, controller);
try {
  const headers = new Headers(input.headers || {});
  const options = {method: input.method, headers, credentials: "include", mode: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal};
  if (input.body_base64) {
    const binary = atob(input.body_base64);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
    options.body = bytes;
  }
  if (input.media) {
    if (input.operation_id !== "conversation.create_stream" || input.path !== "/backend-api/f/conversation" || input.method !== "POST") throw new Error("unsupported_upstream_version");
    const payload = JSON.parse(new TextDecoder("utf-8", {fatal:true}).decode(options.body));
    const message = payload.messages.at(-1);
    const files = [], images = new Map(), ids = new Set();
    const invalid = () => { throw new Error("unsupported_upstream_version"); };
    const metadata = async (path, method, body) => {
      const result = await fetch(path, {method, body, credentials:"include", mode:"same-origin", cache:"no-store",
        redirect:"error", signal:controller.signal, headers:{"Content-Type":"application/json","Accept":"application/json"}});
      if (!result.ok) {
        emit("headers", {status:result.status,headers:{}});
        throw new Error("request failed");
      }
      if (!result.body) invalid();
      const reader = result.body.getReader(), decoder = new TextDecoder("utf-8", {fatal:true});
      let size = 0, raw = "";
      while (true) {
        const part = await reader.read();
        if (part.done) break;
        size += part.value.byteLength;
        if (size > 65536) { controller.abort(); throw new Error("response_too_large"); }
        raw += decoder.decode(part.value, {stream:true});
      }
      return JSON.parse(raw + decoder.decode());
    };
    for (const [index, file] of input.media.files.entries()) {
      const mime = file.manifest.MIME;
      const bytes = Uint8Array.from(atob(file.data), c => c.charCodeAt(0));
      try {
        const created = await metadata("/backend-api/files", "POST", JSON.stringify({file_name:file.name,file_size:bytes.length,use_case:"multimodal"}));
        const id = created.file_id || created.id;
        if (typeof id !== "string" || !/^[A-Za-z0-9_-]{1,128}$/.test(id) || ids.has(id) || typeof created.upload_url !== "string") invalid();
        ids.add(id);
        const dest = new URL(created.upload_url);
        if (dest.protocol !== "https:" || dest.username || dest.password || dest.port || dest.hash ||
            !/^[a-z0-9]{3,24}\.blob\.core\.windows\.net$/.test(dest.hostname) || dest.pathname === "/" || dest.searchParams.getAll("sig").length !== 1 || !dest.searchParams.get("sig")) invalid();
        const put = await fetch(dest.href, {method:"PUT", body:bytes, mode:"cors", credentials:"omit", cache:"no-store", redirect:"error",
          referrerPolicy:"no-referrer", signal:controller.signal, headers:{"Content-Type":mime,"x-ms-blob-type":"BlockBlob"}});
        if (!put.ok) throw new Error("request failed");
        const path = "/backend-api/files/" + id;
        const timer = setTimeout(() => controller.abort(), 15000);
        try {
          let state = await metadata(path + "/uploaded", "POST", "{}");
          for (let attempt = 0; ; attempt++) {
            if ((state.file_id && state.file_id !== id) || (state.id && state.id !== id)) invalid();
            const status = String(state.status || "").toLowerCase();
            if (["success","processed","ready","complete","completed"].includes(status)) break;
            if (attempt >= 19 || !["processing","pending","queued","uploaded"].includes(status)) invalid();
            await new Promise(resolve => setTimeout(resolve, 750));
            if (controller.signal.aborted) throw new Error("request failed");
            state = await metadata(path, "GET");
          }
        } finally { clearTimeout(timer); }
        files.push({id,name:file.name,size:bytes.length,mime_type:mime});
        if (file.width) images.set(index, {content_type:"image_asset_pointer",asset_pointer:"file-service://"+id,
          size_bytes:bytes.length,width:file.width,height:file.height,fovea:null,metadata:{dalle:null,gizmo:null}});
      } finally { bytes.fill(0); }
    }
    message.metadata.attachments = files;
    if (images.size) message.content = {content_type:"multimodal_text",parts:input.media.parts.map(part => part.index === -1 ? (part.text || "") : images.get(part.index))};
    options.body = JSON.stringify(payload);
  }
  const response = await fetch(input.path, options);
  const responseHeaders = {};
  for (const name of ["content-type", "retry-after", "x-request-id", "openai-processing-ms", "openai-model"]) {
    const value = response.headers.get(name);
    if (value !== null) responseHeaders[name] = value;
  }
  emit("headers", {status: response.status, headers: responseHeaders});
  if (input.operation_id === "identity.session.read" || input.operation_id === "identity.profile.read") {
    if (!response.body) throw new Error("unsupported_upstream_version");
    const reader = response.body.getReader();
    const decoder = new TextDecoder("utf-8", {fatal:true});
    let raw = "", size = 0;
    while (true) {
      const part = await reader.read();
      if (part.done) break;
      size += part.value.byteLength;
      if (size > 65536) {
        controller.abort();
        throw new Error("response_too_large");
      }
      raw += decoder.decode(part.value, {stream:true});
    }
    raw += decoder.decode();
    let root;
    try { root = JSON.parse(raw); } catch (_) { throw new Error("unsupported_upstream_version"); }
    const user = root && (input.operation_id === "identity.session.read" ? root.user : root);
    const id = user && user.id;
    if (typeof id !== "string" || !id.trim() || id.length > 256) throw new Error("unsupported_upstream_version");
    const email = user.email && typeof user.email === "string" && user.email.length <= 320 ? user.email : "";
    const name = user.name && typeof user.name === "string" && user.name.length <= 128 ? user.name : "";
    emitText(JSON.stringify({id: id.trim(), email, name}));
  } else if (response.body === null) {
    emitText(await response.text());
  } else {
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    const limit = input.operation_id === "models.list" ? 4194304 : 33554432;
    let size = 0;
    while (true) {
      const part = await reader.read();
      if (part.done) break;
      size += part.value.byteLength;
      if (size > limit) {
        controller.abort();
        throw new Error("response_too_large");
      }
      const text = decoder.decode(part.value, {stream: true});
      emitText(text);
    }
    const tail = decoder.decode();
    if (tail) emitText(tail);
  }
  emit("done");
} catch (error) {
  emit("error", {error: ["response_too_large", "unsupported_upstream_version"].includes(error?.message) ? error.message : "request failed"});
} finally {
  requests.delete(input.request_id);
}
})()`
}

func (a *Agent) abortFetch(requestID string, contextID int64) {
	if a == nil || a.cdp == nil || a.hiddenSession == "" {
		return
	}
	encoded, err := json.Marshal(requestID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_ = a.cdp.command(ctx, a.hiddenSession, "Runtime.evaluate", map[string]any{
		"expression":    `globalThis.__sub2apiAgentRequests?.get(` + string(encoded) + `)?.abort()`,
		"contextId":     contextID,
		"returnByValue": true,
	}, nil)
}

func filterResponseHeaders(headers map[string]string) map[string]string {
	filtered := make(map[string]string)
	for name, value := range headers {
		canonical := strings.ToLower(strings.TrimSpace(name))
		if _, ok := responseHeaderAllowlist[canonical]; ok && !containsForbiddenControl(value) {
			filtered[canonical] = value
		}
	}
	return filtered
}

func containsForbiddenControl(value string) bool {
	for _, character := range value {
		if character < 32 || character == 127 {
			return true
		}
	}
	return false
}

func randomID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate browser request identifier: %w", err)
	}
	return hex.EncodeToString(value[:]), nil
}

func (a *Agent) ProfileDir() string {
	if a == nil {
		return ""
	}
	return a.profileDir
}

func (a *Agent) Wait(ctx context.Context) error {
	if a == nil {
		return errors.New("browser agent is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return a.Close()
	case err := <-a.processDone:
		if a.cdp != nil {
			_ = a.cdp.Close()
		}
		a.releaseProfileLock()
		return err
	case <-a.cdp.done:
		_ = a.Close()
		return errors.New("browser debugging connection closed unexpectedly")
	}
}

func (a *Agent) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		if a.cdp != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = a.cdp.command(ctx, "", "Browser.close", map[string]any{}, nil)
			cancel()
			_ = a.cdp.Close()
		}
		if a.process != nil && a.process.Process != nil {
			// Browser.close may acknowledge before Chrome flushes its profile,
			// or disconnect CDP before replying. Allow its process to exit before
			// forcing termination. This also applies to failed startup and Ctrl+C.
			if a.cdp != nil {
				select {
				case <-a.done:
					a.releaseProfileLock()
					return
				case <-time.After(5 * time.Second):
				}
			}
			select {
			case <-a.done:
				a.releaseProfileLock()
				return
			default:
				_ = a.process.Process.Kill()
			}
			select {
			case <-a.done:
			case <-time.After(3 * time.Second):
				a.closeErr = errors.New("browser agent could not stop the local browser process")
				// Keep the exclusive lock until Chromium actually exits.
				go func() {
					<-a.done
					a.releaseProfileLock()
				}()
				return
			}
		}
		a.releaseProfileLock()
	})
	return a.closeErr
}

func (a *Agent) releaseProfileLock() {
	if a == nil {
		return
	}
	a.lockOnce.Do(func() {
		_ = releaseProfileLock(a.profileLock)
		a.profileLock = nil
	})
}

// LaunchSettings contains no credentials. Compare normalized values at pairing and reconnect.
type LaunchSettings struct {
	Browser   string `json:"browser"`
	UserAgent string `json:"user_agent"`
	Locale    string `json:"locale"`
	Timezone  string `json:"timezone"`
	Proxy     string `json:"proxy"`
}

func (c Config) LaunchSettings() LaunchSettings {
	return LaunchSettings{c.Browser, c.UserAgent, c.Locale, c.Timezone, c.Proxy}
}

func (s LaunchSettings) Valid() bool {
	c, err := normalizeConfig(Config{Browser: s.Browser, UserAgent: s.UserAgent, Locale: s.Locale, Timezone: s.Timezone, Proxy: s.Proxy})
	return err == nil && c.LaunchSettings() == s
}

var proxyPattern = regexp.MustCompile(`^(http|socks5)://[a-zA-Z0-9][a-zA-Z0-9.-]*:[1-9][0-9]{0,4}$`)

func launchArgs(dir string, c Config) []string {
	args := browserArgs(dir)
	if c.Proxy != "" {
		args = append([]string{"--proxy-server=" + c.Proxy}, args...)
	}
	if c.Locale != "" {
		args = append([]string{"--lang=" + c.Locale}, args...)
	}
	if c.UserAgent != "" {
		args = append([]string{"--user-agent=" + c.UserAgent}, args...)
	}
	return args
}
