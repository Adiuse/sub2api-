package chatgptbrowseragent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var (
	errRemoteBrowserExited = errors.New("local ChatGPT browser process exited")
	errRemoteCredentialRejected = errors.New("Browser Agent device credential or pairing was rejected")
)

const maxRemoteFrameBytes = 24 << 20

type RemoteConfig struct {
	GatewayURL   string
	PairingCode  string
	TokenFile    string
	ReconnectMin time.Duration
	ReconnectMax time.Duration
}

type remoteCredential struct {
	AgentID    string `json:"agent_id"`
	AgentToken string `json:"agent_token"`
	ProfileID  string `json:"profile_id"`
	DeviceID   string `json:"device_id"`
}

type remoteFrame struct {
	Type           string            `json:"type"`
	PairingCode    string            `json:"pairing_code,omitempty"`
	AgentID        string            `json:"agent_id,omitempty"`
	AgentToken     string            `json:"agent_token,omitempty"`
	ProfileID      string            `json:"profile_id,omitempty"`
	DeviceID       string            `json:"device_id,omitempty"`
	AccountID      int64             `json:"account_id,omitempty"`
	ExpectedUserID string            `json:"expected_user_id,omitempty"`
	Identity       *Identity         `json:"identity,omitempty"`
	RequestID      string            `json:"request_id,omitempty"`
	OperationID    string            `json:"operation_id,omitempty"`
	BodyBase64     string            `json:"body_base64,omitempty"`
	EventType      string            `json:"event_type,omitempty"`
	Status         int               `json:"status,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Data           string            `json:"data,omitempty"`
	Error          string            `json:"error,omitempty"`
}

type remoteRequestState struct {
	cancel context.CancelFunc
}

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
		return errors.New("Browser Agent pairing code is invalid")
	}
	if remote.ReconnectMin <= 0 {
		remote.ReconnectMin = time.Second
	}
	if remote.ReconnectMax <= 0 {
		remote.ReconnectMax = 30 * time.Second
	}
	if remote.ReconnectMax < remote.ReconnectMin || remote.ReconnectMax > 2*time.Minute {
		return errors.New("Browser Agent reconnect interval is invalid")
	}

	for {
		agent, startErr := Start(ctx, config)
		if startErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return startErr
		}
		credential, credentialErr := loadRemoteCredential(remote.TokenFile, agent.profileDir, agent.config.Profile)
		if credentialErr != nil && remote.PairingCode == "" {
			_ = agent.Close()
			return credentialErr
		}
		if remote.PairingCode == "" && credentialErr == nil {
			agent.deviceID = credential.DeviceID
		}
		runErr := runRemoteReconnectLoop(ctx, agent, remote, &credential, credentialErr == nil)
		if credential.AgentID != "" && credential.AgentToken != "" {
			remote.PairingCode = ""
		}
		_ = agent.Close()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(runErr, errRemoteBrowserExited) {
			if err := sleepContext(ctx, time.Second); err != nil {
				return nil
			}
			continue
		}
		return runErr
	}
}

func runRemoteReconnectLoop(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool) error {
	backoff := remote.ReconnectMin
	for {
		if ctx.Err() != nil {
			return nil
		}
		if agent == nil {
			return errors.New("Browser Agent is not initialized")
		}
		err := runRemoteSession(ctx, agent, remote, credential, hasCredential)
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-agent.done:
			return errRemoteBrowserExited
		default:
		}
		if credential.AgentID != "" && credential.AgentToken != "" {
			hasCredential = true
			remote.PairingCode = ""
		}
		if !hasCredential && remote.PairingCode != "" {
			return fmt.Errorf("Browser Agent pairing failed before a durable device credential was issued: %w", err)
		}
		if errors.Is(err, errRemoteCredentialRejected) {
			return err
		}
		if err == nil {
			backoff = remote.ReconnectMin
		}
		if err := sleepContext(ctx, backoff); err != nil {
			return nil
		}
		backoff *= 2
		if backoff > remote.ReconnectMax {
			backoff = remote.ReconnectMax
		}
	}
}

func browserAgentWebSocketURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("Browser Agent gateway URL is invalid")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	switch parsed.Scheme {
	case "https":
		parsed.Scheme = "wss"
	case "http":
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("Browser Agent requires HTTPS/WSS except for loopback development")
		}
		parsed.Scheme = "ws"
	case "wss", "ws":
		if parsed.Scheme == "ws" {
			host := parsed.Hostname()
			ip := net.ParseIP(host)
			if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
				return "", errors.New("unencrypted Browser Agent connections are permitted only on loopback")
			}
		}
	default:
		return "", errors.New("Browser Agent gateway URL must use http(s) or ws(s)")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/browser-agent/connect"
	parsed.RawPath = ""
	return parsed.String(), nil
}

func defaultRemoteTokenFile(profileDir, profile string) string {
	name := "agent-" + profile + ".json"
	return filepath.Join(profileDir, name)
}

func loadRemoteCredential(path, profileDir, profile string) (remoteCredential, error) {
	if strings.TrimSpace(path) == "" {
		path = defaultRemoteTokenFile(profileDir, profile)
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return remoteCredential{}, err
		}
		return remoteCredential{}, fmt.Errorf("inspect Browser Agent credential file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return remoteCredential{}, errors.New("Browser Agent credential file must be a private regular file (0600)")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return remoteCredential{}, err
	}
	var credential remoteCredential
	if err := json.Unmarshal(data, &credential); err != nil {
		return remoteCredential{}, errors.New("Browser Agent credential file is invalid")
	}
	if credential.AgentID == "" || credential.AgentToken == "" || credential.ProfileID != profile ||
		credential.DeviceID == "" || len(credential.AgentToken) > 256 {
		return remoteCredential{}, errors.New("Browser Agent credential file does not match the selected profile")
	}
	return credential, nil
}

func saveRemoteCredential(path, profileDir string, credential remoteCredential) error {
	if strings.TrimSpace(path) == "" {
		path = filepath.Join(profileDir, "agent-"+credential.ProfileID+".json")
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("create Browser Agent credential directory: %w", err)
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Browser Agent credential directory must be a private ordinary directory")
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return err
	}
	payload, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	temp := path + ".tmp"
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
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("save Browser Agent device credential: %w", err)
	}
	return os.Chmod(path, 0600)
}

func runRemoteSession(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool) error {
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Proxy: http.ProxyFromEnvironment}
	conn, response, err := dialer.DialContext(ctx, remote.GatewayURL, http.Header{})
	if err != nil {
		if response != nil {
			return fmt.Errorf("connect Browser Agent to Gateway (HTTP %d): %w", response.StatusCode, err)
		}
		return fmt.Errorf("connect Browser Agent to Gateway: %w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(maxRemoteFrameBytes)
	writeMu := &sync.Mutex{}
	send := func(frame remoteFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(frame)
	}
	hello := remoteFrame{Type: "hello", ProfileID: agent.config.Profile, DeviceID: agent.deviceID}
	if hasCredential {
		hello.AgentID = credential.AgentID
		hello.AgentToken = credential.AgentToken
	} else {
		hello.PairingCode = remote.PairingCode
	}
	if err := send(hello); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, payload, err := conn.ReadMessage()
	if err != nil {
		return fmt.Errorf("read Browser Agent Gateway welcome: %w", err)
	}
	var welcome remoteFrame
	if err := json.Unmarshal(payload, &welcome); err != nil {
		return errors.New("Gateway returned an invalid Browser Agent welcome frame")
	}
	if welcome.Type == "error" {
		return fmt.Errorf("%w: %s", errRemoteCredentialRejected, sanitizeRemoteError(welcome.Error))
	}
	if welcome.Type != "paired" && welcome.Type != "welcome" {
		return errors.New("Gateway returned an unexpected Browser Agent welcome frame")
	}
	if welcome.AgentID == "" || welcome.AccountID <= 0 || welcome.ProfileID != agent.config.Profile {
		return errors.New("Gateway returned an incomplete Browser Agent binding")
	}
	if welcome.Type == "paired" {
		if welcome.AgentToken == "" {
			return errors.New("Gateway did not issue a durable Browser Agent credential")
		}
		*credential = remoteCredential{
			AgentID: welcome.AgentID, AgentToken: welcome.AgentToken,
			ProfileID: welcome.ProfileID, DeviceID: agent.deviceID,
		}
		if err := saveRemoteCredential(remote.TokenFile, agent.profileDir, *credential); err != nil {
			return err
		}
		hasCredential = true
		remote.PairingCode = ""
	} else if !hasCredential || credential.AgentID != welcome.AgentID {
		return errors.New("Gateway rejected the stored Browser Agent credential")
	}
	_ = conn.SetReadDeadline(time.Time{})

	sessionCtx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	requests := make(map[string]remoteRequestState)
	var requestsMu sync.Mutex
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
				if send(remoteFrame{Type: "heartbeat"}) != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	defer close(heartbeatDone)

	identityDone := make(chan struct{})
	identityRetry := make(chan struct{}, 1)
	go func() {
		defer close(identityDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			identity, identityErr := agent.VerifyIdentity(sessionCtx)
			if identityErr == nil {
				if send(remoteFrame{Type: "identity", Identity: &identity}) != nil {
					return
				}
				// Once the identity is reported, wait for a reauthentication signal
				// instead of polling the signed-in profile continuously.
				select {
				case <-sessionCtx.Done():
					return
				case <-agent.done:
					return
				case <-identityRetry:
					continue
				}
			}
			_ = send(remoteFrame{Type: "identity_required", Error: sanitizeRemoteError(identityErr.Error())})
			select {
			case <-sessionCtx.Done():
				return
			case <-agent.done:
				return
			case <-ticker.C:
			case <-identityRetry:
			}
		}
	}()

	agentExited := make(chan struct{})
	go func() {
		select {
		case <-agent.done:
			_ = conn.Close()
		case <-sessionCtx.Done():
			_ = conn.Close()
		}
		close(agentExited)
	}()

	defer func() {
		cancelSession()
		requestsMu.Lock()
		for _, request := range requests {
			request.cancel()
		}
		requests = make(map[string]remoteRequestState)
		requestsMu.Unlock()
		<-agentExited
		<-identityDone
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			select {
			case <-agent.done:
				return errRemoteBrowserExited
			default:
			}
			return fmt.Errorf("Browser Agent Gateway connection closed: %w", err)
		}
		var frame remoteFrame
		if err := json.Unmarshal(payload, &frame); err != nil {
			return errors.New("Gateway sent an invalid Browser Agent frame")
		}
		switch frame.Type {
		case "bind":
			if frame.AccountID != welcome.AccountID || frame.ProfileID != welcome.ProfileID || frame.ExpectedUserID == "" {
				return errors.New("Gateway sent an invalid Browser Agent identity binding")
			}
			identity, err := agent.ConfirmIdentityBinding(sessionCtx, frame.AccountID, frame.ProfileID, frame.ExpectedUserID)
			if err != nil {
				_ = send(remoteFrame{Type: "identity_required", Error: sanitizeRemoteError(err.Error())})
				select { case identityRetry <- struct{}{}: default: }
				continue
			}
			if err := send(remoteFrame{Type: "ready", ExpectedUserID: identity.ID}); err != nil {
				return err
			}
		case "identity_received":
			// The profile is waiting for explicit confirmation in the Admin UI.
		case "request":
			if frame.RequestID == "" {
				return errors.New("Gateway sent a Browser Agent request without an ID")
			}
			requestCtx, requestCancel := context.WithCancel(sessionCtx)
			requestsMu.Lock()
			if len(requests) >= maxConcurrentBrowserRequests {
				requestsMu.Unlock()
				requestCancel()
				_ = send(remoteFrame{Type: "result", RequestID: frame.RequestID, Error: "Browser Agent concurrency limit reached"})
				continue
			}
			requests[frame.RequestID] = remoteRequestState{cancel: requestCancel}
			requestsMu.Unlock()
			go func(request remoteFrame, requestCtx context.Context, requestCancel context.CancelFunc) {
				defer requestCancel()
				defer func() {
					requestsMu.Lock()
					delete(requests, request.RequestID)
					requestsMu.Unlock()
				}()
				body, decodeErr := base64.StdEncoding.DecodeString(request.BodyBase64)
				if decodeErr != nil || len(body) > maxRequestBodyBytes {
					_ = send(remoteFrame{Type: "result", RequestID: request.RequestID, Error: "invalid Browser Agent request body"})
					return
				}
				err := agent.Execute(requestCtx, OperationRequest{
					AccountID: welcome.AccountID, ProfileID: welcome.ProfileID,
					ID: OperationID(request.OperationID), Body: body,
				}, func(event ResponseEvent) error {
					return send(remoteFrame{
						Type: "response", RequestID: request.RequestID,
						EventType: event.Type, Status: event.Status,
						Headers: event.Headers, Data: event.Data,
					})
				})
				result := remoteFrame{Type: "result", RequestID: request.RequestID}
				if err != nil {
					result.Error = sanitizeRemoteError(err.Error())
					if errors.Is(err, ErrReauthenticationRequired) || errors.Is(err, ErrUpstreamInteractionRequired) ||
						errors.Is(err, ErrIdentityMismatch) || errors.Is(err, ErrIdentityNotBound) {
						_ = send(remoteFrame{Type: "identity_required", Error: result.Error})
						select { case identityRetry <- struct{}{}: default: }
					}
				}
				_ = send(result)
			}(frame, requestCtx, requestCancel)
		case "cancel":
			requestsMu.Lock()
			request := requests[frame.RequestID]
			requestsMu.Unlock()
			if request.cancel != nil {
				request.cancel()
			}
		case "error":
			return fmt.Errorf("%w: %s", errRemoteCredentialRejected, sanitizeRemoteError(frame.Error))
		default:
			return fmt.Errorf("unsupported Gateway Browser Agent frame %q", frame.Type)
		}
	}
}

func sanitizeRemoteError(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	if len(value) > 256 {
		value = value[:256]
	}
	if value == "" {
		return "Browser Agent operation failed"
	}
	return value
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
