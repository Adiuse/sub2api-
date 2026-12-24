package chatgptbrowseragent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const maxRemoteFrameBytes = 24 << 20

var (
	errRemoteProtocol           = errors.New("browser agent protocol incompatible")
	errRemoteUnknown            = errors.New("unclassified gateway failure")
	errRemoteBrowserExited      = errors.New("local ChatGPT browser process exited")
	errRemoteLocalCredential    = errors.New("local device credential could not be read or saved; check local storage before pairing again")
	errRemoteCredentialRejected = errors.New("browser agent device credential or pairing was rejected")
)

type RemoteConfig struct {
	ControlDir             string
	IdleTimeout            time.Duration
	GatewayURL             string
	PairingCode            string
	TokenFile              string
	ReconnectMin           time.Duration
	ReconnectMax           time.Duration
	ReconnectFailureBudget int
	ReconnectCooldown      time.Duration
	// OwnerLoginReady is an optional interactive confirmation during initial
	// pairing. It is not proof of identity; the normal binding handshake
	// and administrator confirmation still follow.
	OwnerLoginReady func(context.Context) error
}

type remoteCredential struct {
	Gateway    string         `json:"gateway,omitempty"`
	Settings   LaunchSettings `json:"settings"`
	AgentID    string         `json:"agent_id"`
	AgentToken string         `json:"agent_token"`
	Pending    bool           `json:"pending,omitempty"`
	ProfileID  string         `json:"profile_id"`
	DeviceID   string         `json:"device_id"`
	PublicKey  string         `json:"public_key"`
	PrivateKey string         `json:"private_key"`
}

// BindingProtocol requires a scoped, single-use acknowledgement for every bind.
const BindingProtocol = 5

type remoteFrame struct {
	Settings       LaunchSettings    `json:"settings"`
	Protocol       int               `json:"protocol,omitempty"`
	Type           string            `json:"type"`
	PairingCode    string            `json:"pairing_code,omitempty"`
	AgentID        string            `json:"agent_id,omitempty"`
	AgentToken     string            `json:"agent_token,omitempty"`
	ProfileID      string            `json:"profile_id,omitempty"`
	DeviceID       string            `json:"device_id,omitempty"`
	PublicKey      string            `json:"public_key,omitempty"`
	AccountID      int64             `json:"account_id,omitempty"`
	ExpectedUserID string            `json:"expected_user_id,omitempty"`
	Nonce          string            `json:"nonce,omitempty"`
	Timestamp      int64             `json:"timestamp,omitempty"`
	ExpiresAt      int64             `json:"expires_at,omitempty"`
	Signature      string            `json:"signature,omitempty"`
	Identity       *Identity         `json:"identity,omitempty"`
	RequestID      string            `json:"request_id,omitempty"`
	OperationID    string            `json:"operation_id,omitempty"`
	BodyBase64     string            `json:"body_base64,omitempty"`
	EventType      string            `json:"event_type,omitempty"`
	Status         int               `json:"status,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Data           string            `json:"data,omitempty"`
	Error          string            `json:"error,omitempty"`
	ErrorCode      string            `json:"error_code,omitempty"`
	RetryAfterMS   int64             `json:"retry_after_ms,omitempty"`
}

type remoteRequestState struct{ cancel context.CancelFunc }

func RunRemote(ctx context.Context, config Config, remote RemoteConfig) error {
	if ctx == nil {
		ctx = context.Background()
	}
	gatewayURL, err := browserAgentWebSocketURL(remote.GatewayURL)
	if err != nil {
		return err
	}
	remote.GatewayURL = gatewayURL
	remote.PairingCode = strings.TrimSpace(remote.PairingCode)
	if len(remote.PairingCode) > 256 {
		return errors.New("browser agent pairing code is invalid")
	}
	if err := normalizeReconnectConfig(&remote); err != nil {
		return err
	}
	if remote.PairingCode == "" {
		config, err = restoreProfile(config, remote)
		if err != nil {
			return err
		}
	}
	for {
		manualLogin := remote.PairingCode != "" && remote.OwnerLoginReady != nil
		agent, err := startBrowser(ctx, config, !manualLogin)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		log.Printf("profile %s browser started", agent.config.Profile)
		if manualLogin {
			if err := waitForOwnerLogin(ctx, agent.done, remote.OwnerLoginReady); err != nil {
				_ = agent.Close()
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			backgroundCtx, cancel := context.WithTimeout(ctx, agent.config.StartupTimeout)
			err := agent.startBackground(backgroundCtx)
			cancel()
			if err != nil {
				_ = agent.Close()
				return err
			}
		}
		var credential remoteCredential
		hasCredential := false
		if remote.PairingCode != "" {
			pub, priv, keyErr := ed25519.GenerateKey(rand.Reader)
			if keyErr != nil {
				_ = agent.Close()
				return fmt.Errorf("generate Browser Agent device key: %w", keyErr)
			}
			credential = remoteCredential{
				ProfileID: agent.config.Profile, DeviceID: agent.deviceID,
				PublicKey:  base64.RawURLEncoding.EncodeToString(pub),
				PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
			}
			clear(priv)
		} else {
			credential, err = loadRemoteCredential(remote.TokenFile, agent.profileDir, agent.config.Profile)
			if err != nil {
				_ = agent.Close()
				return err
			}
			if credential.Gateway != remote.GatewayURL || credential.Settings != agent.config.LaunchSettings() {
				_ = agent.Close()
				return errors.New("profile changed before launch, check Gateway and settings")
			}
			agent.deviceID = credential.DeviceID
			hasCredential = true
		}
		runErr := runRemoteReconnectLoop(ctx, agent, remote, &credential, hasCredential)
		if credential.AgentID != "" && credential.AgentToken != "" {
			remote.PairingCode = ""
		}
		_ = agent.Close()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(runErr, errRemoteBrowserExited) {
			if sleepContext(ctx, time.Second) != nil {
				return nil
			}
			continue
		}
		return runErr
	}
}

// Wait only for explicit owner interaction; never treat keypress as proof of
// authentication or attempt to handle a website challenge. A canceled login
// cannot launch a background target or begin pairing.
func waitForOwnerLogin(ctx context.Context, browserDone <-chan struct{}, confirm func(context.Context) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case <-browserDone:
		return errRemoteBrowserExited
	default:
	}
	loginCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- confirm(loginCtx) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-browserDone:
		return errRemoteBrowserExited
	case err := <-result:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-browserDone:
			return errRemoteBrowserExited
		default:
		}
		return err
	}
}

func runRemoteReconnectLoop(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool) error {
	if err := normalizeReconnectConfig(&remote); err != nil {
		return err
	}
	policy := newReconnectPolicy(remote)
	attempt := 0
	for {
		if ctx.Err() != nil {
			return nil
		}
		attempt++
		slog.Info("browser agent reconnect attempt", "attempt", attempt, "half_open", policy.open)
		health := &remoteSessionHealth{attempt: attempt}
		err := runRemoteSession(ctx, agent, remote, credential, hasCredential, health)
		if credential.AgentID != "" && credential.AgentToken != "" {
			hasCredential = true
			if !credential.Pending {
				remote.PairingCode = ""
			}
		}
		if errors.Is(err, errIdle) || errors.Is(err, errRemoteLocalCredential) {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		classified := ClassifyConnectionError(err, CodeRetryable)
		if classified.Code == CodeCredentialRejected {
			slog.Warn("browser agent credential rejected", "attempt", attempt, "code", classified.Code, "reason", classified.Reason)
			if !hasCredential && remote.PairingCode != "" {
				return fmt.Errorf("browser agent pairing failed before a durable device credential was issued: %w", classified)
			}
			if credential.Pending && remote.PairingCode != "" {
				// The receipt may have been lost before the Gateway committed.
				// Only explicit rejection permits retrying the original intent.
				key := remoteCredential{ProfileID: credential.ProfileID, DeviceID: credential.DeviceID,
					PublicKey: credential.PublicKey, PrivateKey: credential.PrivateKey}
				if err := eraseRemoteCredential(remote.TokenFile, agent.profileDir, credential); err != nil {
					return errors.Join(classified, err)
				}
				*credential = key
				hasCredential = false
				classified = NewConnectionError(CodeRetryable, nil, 0)
			} else {
				return errors.Join(fmt.Errorf("create a new pairing in the admin panel: %w", classified), eraseRemoteCredential(remote.TokenFile, agent.profileDir, credential))
			}
		}
		select {
		case <-agent.done:
			return errRemoteBrowserExited
		default:
		}
		if classified.Code == CodeProtocolIncompatible {
			slog.Warn("browser agent protocol incompatible", "attempt", attempt, "code", classified.Code, "reason", classified.Reason, "http_status", classified.HTTPStatus)
			return classified
		}
		// Do not endlessly retry a rejected initial HTTP upgrade. It is not
		// proof of credential revocation; established agents retain the
		// existing reconnect policy and credentials.
		if !hasCredential && remote.PairingCode != "" && classified.Code == CodeUnknown &&
			classified.HTTPStatus >= 400 && classified.HTTPStatus < 500 {
			return fmt.Errorf("browser agent pairing HTTP upgrade failed; check the Gateway URL and WebSocket route: %w", classified)
		}
		stable := health.stable(time.Now())
		delay, cooldown := policy.failure(classified, stable, boundedJitter)
		slog.Warn("browser agent reconnect scheduled", "attempt", attempt, "code", classified.Code,
			"reason", classified.Reason, "http_status", classified.HTTPStatus, "delay", delay, "retry_after", classified.RetryAfter, "cooldown", cooldown, "stable_reset", stable)
		if cooldown {
			slog.Info("browser agent cooldown entered", "attempt", attempt, "delay", delay)
		}
		if err := waitRemoteReconnect(ctx, agent.done, delay); err != nil {
			if errors.Is(err, errRemoteBrowserExited) {
				return err
			}
			return nil
		}
		if cooldown {
			slog.Info("browser agent cooldown exited", "attempt", attempt)
		}
	}
}

type remoteSessionHealth struct {
	readyAt       atomic.Int64
	lastHealthyAt atomic.Int64
	attempt       int
}

func (h *remoteSessionHealth) confirmReady(now time.Time) {
	h.lastHealthyAt.Store(now.UnixNano())
	h.readyAt.Store(now.UnixNano())
}

func (h *remoteSessionHealth) observe(now time.Time) {
	if h.readyAt.Load() != 0 {
		h.lastHealthyAt.Store(now.UnixNano())
	}
}

func (h *remoteSessionHealth) stable(now time.Time) bool {
	ready, last := h.readyAt.Load(), h.lastHealthyAt.Load()
	return ready != 0 && last <= now.UnixNano() && last >= ready &&
		time.Duration(last-ready) >= stableReadyDuration
}

func waitRemoteReconnect(ctx context.Context, browserDone <-chan struct{}, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-browserDone:
		return errRemoteBrowserExited
	case <-timer.C:
		return nil
	}
}

func browserAgentWebSocketURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("browser agent gateway URL is invalid")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		host := u.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("browser agent requires HTTPS/WSS except for loopback development")
		}
		u.Scheme = "ws"
	case "wss":
	case "ws":
		host := u.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("unencrypted Browser Agent connections are permitted only on loopback")
		}
	default:
		return "", errors.New("browser agent gateway URL must use http(s) or ws(s)")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." || strings.Contains(segment, "\\") {
			return "", errors.New("browser agent gateway URL contains an invalid path")
		}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/browser-agent/connect"
	u.RawPath = ""
	return u.String(), nil
}

func defaultRemoteTokenFile(profileDir, profile string) string {
	return filepath.Join(profileDir, "agent-"+profile+".json")
}

func loadRemoteCredential(path, profileDir, profile string) (remoteCredential, error) {
	if strings.TrimSpace(path) == "" {
		path = defaultRemoteTokenFile(profileDir, profile)
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return remoteCredential{}, errors.New("no Browser Agent device credential was found; create a new pairing code in the Admin UI")
		}
		return remoteCredential{}, fmt.Errorf("inspect Browser Agent credential file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !privateMode(info.Mode()) || info.Size() > 65536 {
		return remoteCredential{}, errors.New("browser agent credential file must be a private regular file (0600)")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return remoteCredential{}, err
	}
	defer clear(data)
	data, err = credentialBytes(data, false)
	if err != nil {
		return remoteCredential{}, err
	}
	defer clear(data)
	var credential remoteCredential
	if err := json.Unmarshal(data, &credential); err != nil {
		return remoteCredential{}, errors.New("browser agent credential file is invalid")
	}
	if credential.AgentID == "" || credential.AgentToken == "" || credential.ProfileID != profile ||
		credential.DeviceID == "" || len(credential.AgentToken) > 256 {
		return remoteCredential{}, errors.New("browser agent credential file does not match the selected profile")
	}
	pub, priv, err := decodeRemoteDeviceKeys(credential)
	if err != nil {
		return remoteCredential{}, err
	}
	defer clear(priv)
	derived, ok := priv.Public().(ed25519.PublicKey)
	if !ok || !derived.Equal(pub) {
		return remoteCredential{}, errors.New("browser agent device key pair is inconsistent")
	}
	return credential, nil
}

func decodeRemoteDeviceKeys(credential remoteCredential) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	pub, err := base64.RawURLEncoding.DecodeString(credential.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, nil, errors.New("browser agent public key in the credential file is invalid")
	}
	priv, err := base64.RawURLEncoding.DecodeString(credential.PrivateKey)
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		return nil, nil, errors.New("browser agent private key in the credential file is invalid")
	}
	return ed25519.PublicKey(pub), ed25519.PrivateKey(priv), nil
}

func saveRemoteCredential(path, profileDir string, credential remoteCredential) error {
	if strings.TrimSpace(path) == "" {
		path = defaultRemoteTokenFile(profileDir, credential.ProfileID)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create Browser Agent credential directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("browser agent credential directory must be a private ordinary directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	payload, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	defer clear(payload)
	payload, err = credentialBytes(payload, true)
	if err != nil {
		return err
	}
	defer clear(payload)
	suffix, err := randomHex(8)
	if err != nil {
		return err
	}
	temp := path + ".tmp-" + suffix
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create Browser Agent credential temporary file: %w", err)
	}
	_, writeErr := file.Write(payload)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(temp)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(temp)
		return closeErr
	}
	if err := replaceCredentialFile(temp, path); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("save Browser Agent device credential: %w", err)
	}
	return nil
}

func randomHex(count int) (string, error) {
	value := make([]byte, count)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", value), nil
}

func remoteHandshakeError(frame remoteFrame) error {
	if frame.Type != "error" || frame.Protocol != BindingProtocol {
		return NewConnectionError(CodeProtocolIncompatible, errRemoteProtocol, 0)
	}
	reason := SafeConnectionReason(frame.Error)
	if reason == "" {
		reason = ReasonGatewayUnspecified
	}
	return NewConnectionErrorWithReason(ConnectionErrorCode(frame.ErrorCode), reason, nil, retryAfterFromMillis(frame.RetryAfterMS))
}

// Once a session is bound, the error producer must identify that exact scope.
// Missing or conflicting scope cannot trigger permanent credential deletion.
func remoteActiveError(frame, welcome remoteFrame) error {
	if frame.Protocol != welcome.Protocol || welcome.Protocol != BindingProtocol {
		return NewConnectionError(CodeProtocolIncompatible, errRemoteProtocol, 0)
	}
	if !remoteFrameMatchesScope(frame, welcome) {
		return NewConnectionError(CodeUnknown, nil, 0)
	}
	return remoteHandshakeError(frame)
}

func applyRemoteActiveError(frame, welcome remoteFrame, health *remoteSessionHealth, invalidate func()) error {
	classified := ClassifyConnectionError(remoteActiveError(frame, welcome), CodeUnknown)
	if classified.Code == CodeIdentityMismatch || classified.Code == CodeInteractionRequired {
		health.readyAt.Store(0)
		invalidate()
	}
	return classified
}

func remoteFrameMatchesScope(frame, welcome remoteFrame) bool {
	return frame.AgentID == welcome.AgentID && frame.AccountID == welcome.AccountID && frame.ProfileID == welcome.ProfileID
}

func validateReadyAck(frame, welcome remoteFrame, nonce string) error {
	if frame.Type != "ready_ack" || nonce == "" || frame.Nonce != nonce || !remoteFrameMatchesScope(frame, welcome) {
		return errRemoteProtocol
	}
	return nil
}

func validateRemoteChallenge(frame remoteFrame, profile, agentID string, hasCredential bool, now time.Time) error {
	wantType := "pair_challenge"
	if hasCredential {
		wantType = "agent_challenge"
	}
	if frame.Protocol != BindingProtocol || frame.Type != wantType || frame.AgentID == "" || frame.AccountID <= 0 ||
		frame.ProfileID != profile || frame.Nonce == "" || now.Unix() >= frame.ExpiresAt ||
		(hasCredential && frame.AgentID != agentID) {
		return errRemoteProtocol
	}
	return nil
}

func validateRemoteWelcome(frame, challenge remoteFrame, hasCredential bool) error {
	if frame.Protocol != BindingProtocol || !remoteFrameMatchesScope(frame, challenge) {
		return errRemoteProtocol
	}
	if hasCredential {
		if frame.Type != "welcome" || frame.AgentToken != "" {
			return errRemoteProtocol
		}
	} else if frame.Type != "paired" || frame.AgentToken != "" {
		return errRemoteProtocol
	}
	return nil
}

func validateCredentialOffer(frame, challenge remoteFrame) error {
	if frame.Type != "credential_offer" || frame.Protocol != BindingProtocol ||
		!remoteFrameMatchesScope(frame, challenge) || frame.Nonce != challenge.Nonce ||
		frame.AgentToken == "" || len(frame.AgentToken) > 256 {
		return errRemoteProtocol
	}
	return nil
}

func eraseRemoteCredential(path, dir string, credential *remoteCredential) error {
	defer func() { *credential = remoteCredential{} }()
	if strings.TrimSpace(path) == "" {
		path = defaultRemoteTokenFile(dir, credential.ProfileID)
	}
	saved, err := loadRemoteCredential(path, dir, credential.ProfileID)
	if err != nil {
		return err
	}
	if saved != *credential {
		return errors.New("credential changed during revocation")
	}
	return os.Remove(path)
}

func runRemoteSession(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool, health *remoteSessionHealth) error {
	agent.invalidateIdentityBinding()
	defer agent.invalidateIdentityBinding()
	pub, priv, err := decodeRemoteDeviceKeys(*credential)
	if err != nil {
		return errors.Join(errRemoteLocalCredential, err)
	}
	defer clear(priv)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Proxy: http.ProxyFromEnvironment}
	conn, response, err := dialer.DialContext(ctx, remote.GatewayURL, http.Header{})
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return classifyDialError(response, err, time.Now())
	}
	defer func() { _ = conn.Close() }()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	conn.SetReadLimit(maxRemoteFrameBytes)
	writeMu := &sync.Mutex{}
	send := func(frame remoteFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		return conn.WriteJSON(frame)
	}
	hello := remoteFrame{Settings: agent.config.LaunchSettings(), Type: "hello", Protocol: BindingProtocol, ProfileID: agent.config.Profile, DeviceID: agent.deviceID, PublicKey: base64.RawURLEncoding.EncodeToString(pub)}
	if hasCredential {
		hello.AgentID = credential.AgentID
		hello.AgentToken = credential.AgentToken
	} else {
		hello.PairingCode = remote.PairingCode
	}
	if err := send(hello); err != nil {
		return connectionErrorAt(err, ReasonHandshakeWrite)
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	challenge, err := readRemoteFrame(conn)
	if err != nil {
		return connectionErrorAt(err, ReasonChallengeRead)
	}
	if challenge.Type == "error" {
		return remoteHandshakeError(challenge)
	}
	proofType := "agent_proof"
	if !hasCredential {
		proofType = "pair_proof"
	}
	if err := validateRemoteChallenge(challenge, agent.config.Profile, credential.AgentID, hasCredential, time.Now()); err != nil {
		return err
	}
	proofTime := time.Now().Unix()
	proof := ed25519.Sign(priv, remoteProofMessage(challenge.AgentID, challenge.AccountID, challenge.ProfileID, challenge.Nonce, proofTime))
	if err := send(remoteFrame{Type: proofType, AgentID: challenge.AgentID, Nonce: challenge.Nonce, Timestamp: proofTime, Signature: base64.RawURLEncoding.EncodeToString(proof)}); err != nil {
		return connectionErrorAt(err, ReasonHandshakeWrite)
	}
	welcome, err := readRemoteFrame(conn)
	if err != nil {
		return connectionErrorAt(err, ReasonWelcomeRead)
	}
	if welcome.Type == "error" {
		return remoteHandshakeError(welcome)
	}
	if !hasCredential {
		offer := welcome
		if err := validateCredentialOffer(offer, challenge); err != nil {
			return err
		}
		issued := remoteCredential{
			Gateway: remote.GatewayURL, Settings: agent.config.LaunchSettings(),
			AgentID: offer.AgentID, AgentToken: offer.AgentToken, ProfileID: offer.ProfileID,
			DeviceID: agent.deviceID, PublicKey: base64.RawURLEncoding.EncodeToString(pub),
			PrivateKey: base64.RawURLEncoding.EncodeToString(priv), Pending: true,
		}
		if err := saveRemoteCredential(remote.TokenFile, agent.profileDir, issued); err != nil {
			return errors.Join(errRemoteLocalCredential, err)
		}
		*credential = issued
		timestamp := time.Now().Unix()
		receipt := ed25519.Sign(priv, remoteProofMessage(offer.AgentID, offer.AccountID, offer.ProfileID,
			CredentialReceiptNonce(offer.Nonce, offer.AgentToken), timestamp))
		if err := send(remoteFrame{Type: "credential_saved", Protocol: BindingProtocol,
			AgentID: offer.AgentID, AccountID: offer.AccountID, ProfileID: offer.ProfileID,
			Nonce: offer.Nonce, Timestamp: timestamp, Signature: base64.RawURLEncoding.EncodeToString(receipt)}); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		welcome, err = readRemoteFrame(conn)
		if err != nil {
			return connectionErrorAt(err, ReasonReceiptRead)
		}
		if welcome.Type == "error" {
			return remoteHandshakeError(welcome)
		}
	}
	if err := validateRemoteWelcome(welcome, challenge, hasCredential); err != nil {
		return err
	}
	if credential.Pending {
		committed := *credential
		committed.Pending = false
		if err := saveRemoteCredential(remote.TokenFile, agent.profileDir, committed); err != nil {
			return errors.Join(errRemoteLocalCredential, err)
		}
		*credential = committed
	}
	refreshRead := func() error { return conn.SetReadDeadline(time.Now().Add(65 * time.Second)) }
	if err := refreshRead(); err != nil {
		return err
	}
	ping := conn.PingHandler()
	conn.SetPingHandler(func(data string) error {
		if err := refreshRead(); err != nil {
			return err
		}
		if err := ping(data); err != nil {
			return err
		}
		health.observe(time.Now())
		return nil
	})

	sessionCtx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	requests := make(map[string]remoteRequestState)
	var requestsMu sync.Mutex
	var requestsWG sync.WaitGroup
	last := time.Now()
	stopping := false
	var identityMu sync.Mutex
	var identityCancel context.CancelFunc
	var identityWG sync.WaitGroup
	startIdentityMonitor := func(ch remoteFrame) {
		identityMu.Lock()
		if identityCancel != nil {
			identityCancel()
		}
		monitorCtx, monitorCancel := context.WithCancel(sessionCtx)
		identityCancel = monitorCancel
		identityWG.Add(1)
		identityMu.Unlock()
		go func() {
			defer identityWG.Done()
			answerRemoteIdentityChallenge(monitorCtx, agent, priv, ch, send)
		}()
	}

	heartbeatDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				requestsMu.Lock()
				stop := health.idleDue(remote.IdleTimeout, last, len(requests)) || (len(requests) == 0 && profilePaused(remote.ControlDir, welcome.ProfileID))
				stopping = stop
				requestsMu.Unlock()
				if stop {
					_ = send(remoteFrame{Type: "profile_offline", AgentID: welcome.AgentID, AccountID: welcome.AccountID, ProfileID: welcome.ProfileID})
					_ = conn.Close()
					return
				}
				if send(remoteFrame{Type: "heartbeat", AgentID: welcome.AgentID, AccountID: welcome.AccountID, ProfileID: welcome.ProfileID}) != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	defer close(heartbeatDone)

	agentExited := make(chan struct{})
	go func() {
		select {
		case <-agent.done:
			_ = send(remoteFrame{Type: "profile_offline", AgentID: welcome.AgentID, AccountID: welcome.AccountID, ProfileID: welcome.ProfileID})
			_ = conn.Close()
		case <-sessionCtx.Done():
			_ = conn.Close()
		}
		close(agentExited)
	}()
	defer func() {
		cancelSession()
		identityMu.Lock()
		if identityCancel != nil {
			identityCancel()
		}
		identityMu.Unlock()
		requestsMu.Lock()
		for _, request := range requests {
			request.cancel()
		}
		requests = make(map[string]remoteRequestState)
		requestsMu.Unlock()
		<-agentExited
		identityWG.Wait()
		requestsWG.Wait()
	}()

	var readyNonce string
	for {
		_, payload, err := conn.ReadMessage()
		requestsMu.Lock()
		stop := stopping
		requestsMu.Unlock()
		if stop {
			return errIdle
		}
		if err != nil {
			select {
			case <-agent.done:
				return errRemoteBrowserExited
			default:
			}
			return fmt.Errorf("browser agent Gateway connection closed: %w", err)
		}
		if err := refreshRead(); err != nil {
			return err
		}
		var frame remoteFrame
		if err := DecodeConnectionFrame(payload, &frame); err != nil {
			return err
		}
		if frame.Type == "" {
			return NewConnectionError(CodeUnknown, nil, 0)
		}
		switch frame.Type {
		case "identity_challenge":
			health.readyAt.Store(0)
			readyNonce = ""
			agent.invalidateIdentityBinding()
			if frame.AgentID != welcome.AgentID || frame.AccountID != welcome.AccountID ||
				frame.ProfileID != welcome.ProfileID || frame.Nonce == "" || frame.ExpiresAt <= time.Now().Unix() {
				return errRemoteProtocol
			}
			startIdentityMonitor(frame)
		case "bind":
			health.readyAt.Store(0)
			readyNonce = ""
			if frame.AgentID != welcome.AgentID || frame.AccountID != welcome.AccountID || frame.ProfileID != welcome.ProfileID ||
				frame.Nonce == "" || frame.ExpiresAt <= time.Now().Unix() || frame.ExpectedUserID == "" {
				return errRemoteProtocol
			}
			identity, err := agent.ConfirmIdentityBinding(sessionCtx, frame.AccountID, frame.ProfileID, frame.ExpectedUserID)
			if err != nil {
				_ = send(remoteScopeFrame(remoteFrame{Type: "identity_required", ErrorCode: identityFailureCode(err), Error: "binding verification failed"}, welcome))
				continue
			}
			if err := send(remoteFrame{
				Type: "ready", AgentID: welcome.AgentID, AccountID: welcome.AccountID, ProfileID: welcome.ProfileID,
				Nonce: frame.Nonce, ExpectedUserID: identity.ID,
			}); err != nil {
				return err
			}
			readyNonce = frame.Nonce
		case "ready_ack":
			if err := validateReadyAck(frame, welcome, readyNonce); err != nil {
				return err
			}
			readyNonce = ""
			health.confirmReady(time.Now())
			slog.Info("browser agent ready confirmed", "attempt", health.attempt, "reconnected", health.attempt > 1)
		case "identity_received":
			if !remoteFrameMatchesScope(frame, welcome) {
				return errRemoteProtocol
			}
			// The profile is waiting for explicit confirmation in the Admin UI.
		case "request":
			if frame.RequestID == "" || frame.AccountID != welcome.AccountID || frame.ProfileID != welcome.ProfileID || frame.AgentID != welcome.AgentID {
				return errRemoteProtocol
			}
			requestCtx, requestCancel := context.WithTimeout(sessionCtx, 5*time.Minute)
			requestsMu.Lock()
			if stopping || profilePaused(remote.ControlDir, welcome.ProfileID) {
				if !stopping && len(requests) != 0 {
					requestsMu.Unlock()
					requestCancel()
					_ = send(remoteScopeFrame(remoteFrame{Type: "result", RequestID: frame.RequestID, Error: "profile draining"}, welcome))
					continue
				}
				requestsMu.Unlock()
				requestCancel()
				return errIdle
			}
			if _, duplicate := requests[frame.RequestID]; duplicate || len(requests) >= maxConcurrentBrowserRequests {
				requestsMu.Unlock()
				requestCancel()
				_ = send(remoteScopeFrame(remoteFrame{Type: "result", RequestID: frame.RequestID, Error: "Browser Agent concurrency limit reached"}, welcome))
				continue
			}
			requests[frame.RequestID] = remoteRequestState{cancel: requestCancel}
			requestsMu.Unlock()
			requestsWG.Add(1)
			go func(request remoteFrame, requestCtx context.Context, requestCancel context.CancelFunc) {
				defer requestsWG.Done()
				defer requestCancel()
				defer func() {
					requestsMu.Lock()
					delete(requests, request.RequestID)
					last = time.Now()
					requestsMu.Unlock()
				}()
				body, decodeErr := base64.StdEncoding.DecodeString(request.BodyBase64)
				if decodeErr != nil || len(body) > maxRequestBodyBytes {
					_ = send(remoteScopeFrame(remoteFrame{Type: "result", RequestID: request.RequestID, Error: "invalid Browser Agent request body"}, welcome))
					return
				}
				err := agent.Execute(requestCtx, OperationRequest{
					Scope:     MediaScope{welcome.AccountID, welcome.AgentID, welcome.ProfileID, request.RequestID},
					AccountID: welcome.AccountID, ProfileID: welcome.ProfileID,
					ID: OperationID(request.OperationID), Body: body,
				}, func(event ResponseEvent) error {
					return send(remoteScopeFrame(remoteFrame{Type: "response", RequestID: request.RequestID, EventType: event.Type, Status: event.Status, Headers: event.Headers, Data: event.Data}, welcome))
				})
				result := remoteScopeFrame(remoteFrame{Type: "result", RequestID: request.RequestID}, welcome)
				if err != nil {
					result.Error = "browser operation failed"
					var upstreamErr *UpstreamHTTPError
					if errors.As(err, &upstreamErr) {
						result.Status = upstreamErr.StatusCode
						if result.Status == http.StatusTooManyRequests {
							result.ErrorCode = CodeRateLimited
						}
					}
					switch {
					case errors.Is(err, ErrResponseTooLarge):
						result.ErrorCode = "response_too_large"
					case errors.Is(err, ErrUnsupportedUpstream):
						result.ErrorCode = "unsupported_upstream_version"
					case errors.Is(err, ErrReauthenticationRequired):
						result.ErrorCode = "reauth_required"
					case errors.Is(err, ErrUpstreamInteractionRequired):
						result.ErrorCode = CodeInteractionRequired
					case errors.Is(err, ErrIdentityMismatch):
						result.ErrorCode = CodeIdentityMismatch
					case errors.Is(err, ErrIdentityNotBound):
						result.ErrorCode = "identity_not_bound"
					}
					// Dot page-specific failures are not account identity failures.
					// Keep the existing identity gate for genuine authentication errors.
					if request.OperationID == string(OperationDotUIProbe) && result.ErrorCode == "" {
						if code := DotUIErrorCode(err); code != "" {
							// v5 peers already accept a bounded Error string.
							// Do not introduce an unknown ErrorCode that an older
							// gateway would treat as a protocol violation.
							result.Error = code
						}
					}
					if result.ErrorCode != "" && result.ErrorCode != "response_too_large" && result.ErrorCode != CodeRateLimited {
						health.readyAt.Store(0)
						_ = send(remoteScopeFrame(remoteFrame{Type: "identity_required", Error: result.Error, ErrorCode: result.ErrorCode}, welcome))
					}
				}
				_ = send(result)
			}(frame, requestCtx, requestCancel)
		case "cancel":
			if frame.AgentID != welcome.AgentID || frame.AccountID != welcome.AccountID || frame.ProfileID != welcome.ProfileID {
				return errRemoteProtocol
			}
			requestsMu.Lock()
			request := requests[frame.RequestID]
			requestsMu.Unlock()
			if request.cancel != nil {
				request.cancel()
			}
		case "error":
			return applyRemoteActiveError(frame, welcome, health, agent.invalidateIdentityBinding)
		case "revoke":
			if frame.AgentID != welcome.AgentID || frame.ProfileID != welcome.ProfileID || frame.AccountID != welcome.AccountID {
				return errRemoteProtocol
			}
			return errRemoteCredentialRejected
		default:
			return errRemoteProtocol
		}
	}
}

func remoteScopeFrame(frame, scope remoteFrame) remoteFrame {
	frame.AgentID = scope.AgentID
	frame.AccountID = scope.AccountID
	frame.ProfileID = scope.ProfileID
	return frame
}

func answerRemoteIdentityChallenge(ctx context.Context, agent *Agent, privateKey ed25519.PrivateKey, challenge remoteFrame, send func(remoteFrame) error) {
	lastCode := ""
	for time.Now().Unix() < challenge.ExpiresAt {
		identity, err := agent.VerifyIdentity(ctx)
		if err == nil {
			timestamp := time.Now().Unix()
			signature := ed25519.Sign(privateKey, remoteIdentityMessage(
				challenge.AgentID, challenge.AccountID, challenge.ProfileID, challenge.Nonce, timestamp, identity,
			))
			_ = send(remoteFrame{
				Type: "identity", AgentID: challenge.AgentID, AccountID: challenge.AccountID, ProfileID: challenge.ProfileID,
				Nonce: challenge.Nonce, Timestamp: timestamp, Signature: base64.RawURLEncoding.EncodeToString(signature), Identity: &identity,
			})
			return
		}
		if code := identityFailureCode(err); code != lastCode {
			_ = send(remoteScopeFrame(remoteFrame{Type: "identity_unavailable", Nonce: challenge.Nonce, ErrorCode: identityFailureCode(err), Error: "identity unavailable"}, remoteFrame{AgentID: challenge.AgentID, AccountID: challenge.AccountID, ProfileID: challenge.ProfileID}))
			lastCode = code
		}
		if sleepContext(ctx, 5*time.Second) != nil {
			return
		}
	}
	_ = send(remoteScopeFrame(remoteFrame{Type: "identity_required", Error: "identity challenge expired"}, remoteFrame{AgentID: challenge.AgentID, AccountID: challenge.AccountID, ProfileID: challenge.ProfileID}))
}

func remoteProofMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64) []byte {
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-proof-v1", agentID, strconv.FormatInt(accountID, 10),
		profileID, nonce, strconv.FormatInt(timestamp, 10),
	}, "\n"))
}

func remoteIdentityMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64, identity Identity) []byte {
	encode := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-identity-v1", agentID, strconv.FormatInt(accountID, 10),
		profileID, nonce, strconv.FormatInt(timestamp, 10),
		encode(identity.ID), encode(identity.Email), encode(identity.Name),
	}, "\n"))
}

func readRemoteFrame(conn *websocket.Conn) (remoteFrame, error) {
	var frame remoteFrame
	_, payload, err := conn.ReadMessage()
	if err != nil {
		return frame, err
	}
	if err := DecodeConnectionFrame(payload, &frame); err != nil {
		return frame, err
	}
	if err := validateRemoteFrameType(frame); err != nil {
		return frame, err
	}
	return frame, nil
}

func validateRemoteFrameType(frame remoteFrame) error {
	if frame.Type == "" {
		return NewConnectionError(CodeProtocolIncompatible, nil, 0)
	}
	return nil
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
