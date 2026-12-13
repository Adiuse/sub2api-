package chatgptbrowseragent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const maxRemoteFrameBytes = 24 << 20

var (
	errRemoteBrowserExited = errors.New("local ChatGPT browser process exited")
	errRemoteCredentialRejected = errors.New("browser agent device credential or pairing was rejected")
)

type RemoteConfig struct {
	GatewayURL string
	PairingCode string
	TokenFile string
	ReconnectMin time.Duration
	ReconnectMax time.Duration
}

type remoteCredential struct {
	AgentID string `json:"agent_id"`
	AgentToken string `json:"agent_token"`
	ProfileID string `json:"profile_id"`
	DeviceID string `json:"device_id"`
	PublicKey string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}

type remoteFrame struct {
	Type string `json:"type"`
	PairingCode string `json:"pairing_code,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
	AgentToken string `json:"agent_token,omitempty"`
	ProfileID string `json:"profile_id,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	AccountID int64 `json:"account_id,omitempty"`
	ExpectedUserID string `json:"expected_user_id,omitempty"`
	Nonce string `json:"nonce,omitempty"`
	Timestamp int64 `json:"timestamp,omitempty"`
	ExpiresAt int64 `json:"expires_at,omitempty"`
	Signature string `json:"signature,omitempty"`
	Identity *Identity `json:"identity,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
	BodyBase64 string `json:"body_base64,omitempty"`
	EventType string `json:"event_type,omitempty"`
	Status int `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Data string `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

type remoteRequestState struct { cancel context.CancelFunc }

func RunRemote(ctx context.Context, config Config, remote RemoteConfig) error {
	if ctx == nil { ctx = context.Background() }
	gatewayURL, err := browserAgentWebSocketURL(remote.GatewayURL)
	if err != nil { return err }
	remote.GatewayURL = gatewayURL
	remote.PairingCode = strings.TrimSpace(remote.PairingCode)
	if len(remote.PairingCode) > 256 { return errors.New("browser agent pairing code is invalid") }
	if remote.ReconnectMin <= 0 { remote.ReconnectMin = time.Second }
	if remote.ReconnectMax <= 0 { remote.ReconnectMax = 30*time.Second }
	if remote.ReconnectMax < remote.ReconnectMin || remote.ReconnectMax > 2*time.Minute {
		return errors.New("browser agent reconnect interval is invalid")
	}
	for {
		agent, err := Start(ctx, config)
		if err != nil {
			if ctx.Err() != nil { return nil }
			return err
		}
		var credential remoteCredential
		hasCredential := false
		if remote.PairingCode != "" {
			pub, priv, keyErr := ed25519.GenerateKey(rand.Reader)
			if keyErr != nil { _ = agent.Close(); return fmt.Errorf("generate Browser Agent device key: %w", keyErr) }
			credential = remoteCredential{
				ProfileID: agent.config.Profile, DeviceID: agent.deviceID,
				PublicKey: base64.RawURLEncoding.EncodeToString(pub),
				PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
			}
		} else {
			credential, err = loadRemoteCredential(remote.TokenFile, agent.profileDir, agent.config.Profile)
			if err != nil { _ = agent.Close(); return err }
			agent.deviceID = credential.DeviceID
			hasCredential = true
		}
		runErr := runRemoteReconnectLoop(ctx, agent, remote, &credential, hasCredential)
		if credential.AgentID != "" && credential.AgentToken != "" { remote.PairingCode = "" }
		_ = agent.Close()
		if ctx.Err() != nil { return nil }
		if errors.Is(runErr, errRemoteBrowserExited) {
			if sleepContext(ctx, time.Second) != nil { return nil }
			continue
		}
		return runErr
	}
}

func runRemoteReconnectLoop(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool) error {
	backoff := remote.ReconnectMin
	for {
		if ctx.Err() != nil { return nil }
		err := runRemoteSession(ctx, agent, remote, credential, hasCredential)
		if credential.AgentID != "" && credential.AgentToken != "" {
			hasCredential = true
			remote.PairingCode = ""
		}
		if ctx.Err() != nil { return nil }
		select { case <-agent.done: return errRemoteBrowserExited; default: }
		if errors.Is(err, errRemoteCredentialRejected) {
			if !hasCredential && remote.PairingCode != "" {
				return fmt.Errorf("browser agent pairing failed before a durable device credential was issued: %w", err)
			}
			return err
		}
		if err == nil { backoff = remote.ReconnectMin }
		if sleepContext(ctx, backoff) != nil { return nil }
		backoff *= 2
		if backoff > remote.ReconnectMax { backoff = remote.ReconnectMax }
	}
}

func browserAgentWebSocketURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("browser agent gateway URL is invalid")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "https": u.Scheme = "wss"
	case "http":
		host := u.Hostname(); ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("browser agent requires HTTPS/WSS except for loopback development")
		}
		u.Scheme = "ws"
	case "wss":
	case "ws":
		host := u.Hostname(); ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("unencrypted Browser Agent connections are permitted only on loopback")
		}
	default: return "", errors.New("browser agent gateway URL must use http(s) or ws(s)")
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
	if strings.TrimSpace(path) == "" { path = defaultRemoteTokenFile(profileDir, profile) }
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return remoteCredential{}, errors.New("no Browser Agent device credential was found; create a new pairing code in the Admin UI")
		}
		return remoteCredential{}, fmt.Errorf("inspect Browser Agent credential file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return remoteCredential{}, errors.New("browser agent credential file must be a private regular file (0600)")
	}
	data, err := os.ReadFile(path)
	if err != nil { return remoteCredential{}, err }
	var credential remoteCredential
	if err := json.Unmarshal(data, &credential); err != nil {
		return remoteCredential{}, errors.New("browser agent credential file is invalid")
	}
	if credential.AgentID == "" || credential.AgentToken == "" || credential.ProfileID != profile ||
		credential.DeviceID == "" || len(credential.AgentToken) > 256 {
		return remoteCredential{}, errors.New("browser agent credential file does not match the selected profile")
	}
	pub, priv, err := decodeRemoteDeviceKeys(credential)
	if err != nil { return remoteCredential{}, err }
	if !priv.Public().(ed25519.PublicKey).Equal(pub) {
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
	if strings.TrimSpace(path) == "" { path = defaultRemoteTokenFile(profileDir, credential.ProfileID) }
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil { return fmt.Errorf("create Browser Agent credential directory: %w", err) }
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("browser agent credential directory must be a private ordinary directory")
	}
	if err := os.Chmod(dir, 0700); err != nil { return err }
	payload, err := json.Marshal(credential)
	if err != nil { return err }
	suffix, err := randomHex(8)
	if err != nil { return err }
	temp := path + ".tmp-" + suffix
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil { return fmt.Errorf("create Browser Agent credential temporary file: %w", err) }
	_, writeErr := file.Write(payload)
	if writeErr == nil { writeErr = file.Sync() }
	closeErr := file.Close()
	if writeErr != nil { _ = os.Remove(temp); return writeErr }
	if closeErr != nil { _ = os.Remove(temp); return closeErr }
	if err := os.Rename(temp, path); err != nil { _ = os.Remove(temp); return fmt.Errorf("save Browser Agent device credential: %w", err) }
	return os.Chmod(path, 0600)
}

func randomHex(count int) (string, error) {
	value := make([]byte, count)
	if _, err := rand.Read(value); err != nil { return "", err }
	return fmt.Sprintf("%x", value), nil
}

func remoteHandshakeError(frame remoteFrame) error {
	message := sanitizeRemoteError(frame.Error)
	if frame.ErrorCode == "credential_rejected" || frame.ErrorCode == "" {
		return fmt.Errorf("%w: %s", errRemoteCredentialRejected, message)
	}
	return fmt.Errorf("browser agent handshake is temporarily unavailable: %s", message)
}

func runRemoteSession(ctx context.Context, agent *Agent, remote RemoteConfig, credential *remoteCredential, hasCredential bool) error {
	pub, priv, err := decodeRemoteDeviceKeys(*credential)
	if err != nil { return err }
	dialer := websocket.Dialer{HandshakeTimeout: 15*time.Second, Proxy: http.ProxyFromEnvironment}
	conn, response, err := dialer.DialContext(ctx, remote.GatewayURL, http.Header{})
	if err != nil {
		if response != nil { return fmt.Errorf("connect Browser Agent to Gateway (HTTP %d): %w", response.StatusCode, err) }
		return fmt.Errorf("connect Browser Agent to Gateway: %w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(maxRemoteFrameBytes)
	writeMu := &sync.Mutex{}
	send := func(frame remoteFrame) error {
		writeMu.Lock(); defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(30*time.Second))
		return conn.WriteJSON(frame)
	}
	hello := remoteFrame{Type:"hello", ProfileID:agent.config.Profile, DeviceID:agent.deviceID, PublicKey:base64.RawURLEncoding.EncodeToString(pub)}
	if hasCredential { hello.AgentID=credential.AgentID; hello.AgentToken=credential.AgentToken } else { hello.PairingCode=remote.PairingCode }
	if err := send(hello); err != nil { return err }
	_ = conn.SetReadDeadline(time.Now().Add(15*time.Second))
	challenge, err := readRemoteFrame(conn)
	if err != nil { return fmt.Errorf("read Browser Agent proof challenge: %w", err) }
	if challenge.Type == "error" {
		return remoteHandshakeError(challenge)
	}
	challengeType, proofType := "agent_challenge", "agent_proof"
	if !hasCredential { challengeType, proofType = "pair_challenge", "pair_proof" }
	if challenge.Type != challengeType || challenge.AgentID == "" || challenge.AccountID <= 0 ||
		challenge.ProfileID != agent.config.Profile || challenge.Nonce == "" || time.Now().Unix() > challenge.ExpiresAt {
		return errors.New("Gateway returned an invalid Browser Agent proof challenge")
	}
	if hasCredential && challenge.AgentID != credential.AgentID {
		return fmt.Errorf("%w: Gateway challenged a different device identifier", errRemoteCredentialRejected)
	}
	proofTime := time.Now().Unix()
	proof := ed25519.Sign(priv, remoteProofMessage(challenge.AgentID, challenge.AccountID, challenge.ProfileID, challenge.Nonce, proofTime))
	if err := send(remoteFrame{Type:proofType, AgentID:challenge.AgentID, Nonce:challenge.Nonce, Timestamp:proofTime, Signature:base64.RawURLEncoding.EncodeToString(proof)}); err != nil {
		return err
	}
	welcome, err := readRemoteFrame(conn)
	if err != nil { return fmt.Errorf("read Browser Agent Gateway welcome: %w", err) }
	if welcome.Type == "error" { return fmt.Errorf("%w: %s", errRemoteCredentialRejected, sanitizeRemoteError(welcome.Error)) }
	if (welcome.Type != "paired" && welcome.Type != "welcome") || welcome.AgentID != challenge.AgentID ||
		welcome.AccountID != challenge.AccountID || welcome.ProfileID != challenge.ProfileID {
		return errors.New("Gateway returned an incomplete or mismatched Browser Agent binding")
	}
	if welcome.Type == "paired" {
		if welcome.AgentToken == "" { return errors.New("Gateway did not issue a durable Browser Agent credential") }
		*credential = remoteCredential{
			AgentID:welcome.AgentID, AgentToken:welcome.AgentToken, ProfileID:welcome.ProfileID,
			DeviceID:agent.deviceID, PublicKey:base64.RawURLEncoding.EncodeToString(pub),
			PrivateKey:base64.RawURLEncoding.EncodeToString(priv),
		}
		if err := saveRemoteCredential(remote.TokenFile, agent.profileDir, *credential); err != nil { return err }
	} else if !hasCredential || credential.AgentID != welcome.AgentID {
		return fmt.Errorf("%w: Gateway rejected the stored Browser Agent credential", errRemoteCredentialRejected)
	}
	_ = conn.SetReadDeadline(time.Time{})

	sessionCtx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	requests := make(map[string]remoteRequestState)
	var requestsMu sync.Mutex
	var requestsWG sync.WaitGroup
	var identityMu sync.Mutex
	var identityCancel context.CancelFunc
	var identityWG sync.WaitGroup
	startIdentityMonitor := func(ch remoteFrame) {
		identityMu.Lock()
		if identityCancel != nil { identityCancel() }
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
		ticker := time.NewTicker(15*time.Second); defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone: return
			case <-sessionCtx.Done(): return
			case <-ticker.C:
				if send(remoteFrame{Type:"heartbeat"}) != nil { _ = conn.Close(); return }
			}
		}
	}()
	defer close(heartbeatDone)

	agentExited := make(chan struct{})
	go func() {
		select { case <-agent.done: _ = conn.Close(); case <-sessionCtx.Done(): _ = conn.Close() }
		close(agentExited)
	}()
	defer func() {
		cancelSession()
		identityMu.Lock()
		if identityCancel != nil { identityCancel() }
		identityMu.Unlock()
		requestsMu.Lock()
		for _, request := range requests { request.cancel() }
		requests = make(map[string]remoteRequestState)
		requestsMu.Unlock()
		<-agentExited
		identityWG.Wait()
		requestsWG.Wait()
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			select { case <-agent.done: return errRemoteBrowserExited; default: }
			return fmt.Errorf("browser agent Gateway connection closed: %w", err)
		}
		var frame remoteFrame
		if err := json.Unmarshal(payload, &frame); err != nil { return errors.New("Gateway sent an invalid Browser Agent frame") }
		switch frame.Type {
		case "identity_challenge":
			if frame.AgentID != welcome.AgentID || frame.AccountID != welcome.AccountID ||
				frame.ProfileID != welcome.ProfileID || frame.Nonce == "" || frame.ExpiresAt <= time.Now().Unix() {
				return errors.New("Gateway sent an invalid identity challenge")
			}
			startIdentityMonitor(frame)
		case "bind":
			if frame.AccountID != welcome.AccountID || frame.ProfileID != welcome.ProfileID || frame.ExpectedUserID == "" {
				return errors.New("Gateway sent an invalid Browser Agent identity binding")
			}
			identity, err := agent.ConfirmIdentityBinding(sessionCtx, frame.AccountID, frame.ProfileID, frame.ExpectedUserID)
			if err != nil {
				_ = send(remoteFrame{Type:"identity_required", Error:sanitizeRemoteError(err.Error())})
				continue
			}
			if err := send(remoteFrame{Type:"ready", ExpectedUserID:identity.ID}); err != nil { return err }
		case "identity_received":
			// The profile is waiting for explicit confirmation in the Admin UI.
		case "request":
			if frame.RequestID == "" { return errors.New("Gateway sent a Browser Agent request without an ID") }
			requestCtx, requestCancel := context.WithCancel(sessionCtx)
			requestsMu.Lock()
			if len(requests) >= maxConcurrentBrowserRequests {
				requestsMu.Unlock(); requestCancel()
				_ = send(remoteFrame{Type:"result", RequestID:frame.RequestID, Error:"Browser Agent concurrency limit reached"})
				continue
			}
			requests[frame.RequestID] = remoteRequestState{cancel:requestCancel}
			requestsMu.Unlock()
			requestsWG.Add(1)
			go func(request remoteFrame, requestCtx context.Context, requestCancel context.CancelFunc) {
				defer requestsWG.Done(); defer requestCancel()
				defer func(){ requestsMu.Lock(); delete(requests, request.RequestID); requestsMu.Unlock() }()
				body, decodeErr := base64.StdEncoding.DecodeString(request.BodyBase64)
				if decodeErr != nil || len(body) > maxRequestBodyBytes {
					_ = send(remoteFrame{Type:"result", RequestID:request.RequestID, Error:"invalid Browser Agent request body"})
					return
				}
				err := agent.Execute(requestCtx, OperationRequest{
					AccountID:welcome.AccountID, ProfileID:welcome.ProfileID,
					ID:OperationID(request.OperationID), Body:body,
				}, func(event ResponseEvent) error {
					return send(remoteFrame{Type:"response", RequestID:request.RequestID, EventType:event.Type, Status:event.Status, Headers:event.Headers, Data:event.Data})
				})
				result := remoteFrame{Type:"result", RequestID:request.RequestID}
				if err != nil {
					result.Error = sanitizeRemoteError(err.Error())
					var upstreamErr *UpstreamHTTPError
					if errors.As(err, &upstreamErr) {
						result.Status = upstreamErr.StatusCode
					}
					switch {
					case errors.Is(err, ErrReauthenticationRequired):
						result.ErrorCode = "reauth_required"
					case errors.Is(err, ErrUpstreamInteractionRequired):
						result.ErrorCode = "interaction_required"
					case errors.Is(err, ErrIdentityMismatch):
						result.ErrorCode = "identity_mismatch"
					case errors.Is(err, ErrIdentityNotBound):
						result.ErrorCode = "identity_not_bound"
					}
					if result.ErrorCode != "" {
						_ = send(remoteFrame{Type:"identity_required", Error:result.Error, ErrorCode:result.ErrorCode})
					}
				}
				_ = send(result)
			}(frame, requestCtx, requestCancel)
		case "cancel":
			requestsMu.Lock(); request := requests[frame.RequestID]; requestsMu.Unlock()
			if request.cancel != nil { request.cancel() }
		case "error":
			return fmt.Errorf("%w: %s", errRemoteCredentialRejected, sanitizeRemoteError(frame.Error))
		default:
			return fmt.Errorf("unsupported Gateway Browser Agent frame %q", frame.Type)
		}
	}
}

func answerRemoteIdentityChallenge(ctx context.Context, agent *Agent, privateKey ed25519.PrivateKey, challenge remoteFrame, send func(remoteFrame) error) {
	reportedUnavailable := false
	for time.Now().Unix() < challenge.ExpiresAt {
		identity, err := agent.VerifyIdentity(ctx)
		if err == nil {
			timestamp := time.Now().Unix()
			signature := ed25519.Sign(privateKey, remoteIdentityMessage(
				challenge.AgentID, challenge.AccountID, challenge.ProfileID, challenge.Nonce, timestamp, identity,
			))
			_ = send(remoteFrame{
				Type:"identity", AgentID:challenge.AgentID, AccountID:challenge.AccountID, ProfileID:challenge.ProfileID,
				Nonce:challenge.Nonce, Timestamp:timestamp, Signature:base64.RawURLEncoding.EncodeToString(signature), Identity:&identity,
			})
			return
		}
		if !reportedUnavailable {
			_ = send(remoteFrame{Type:"identity_unavailable", Nonce:challenge.Nonce, Error:sanitizeRemoteError(err.Error())})
			reportedUnavailable = true
		}
		if sleepContext(ctx, 5*time.Second) != nil { return }
	}
	_ = send(remoteFrame{Type:"identity_required", Error:"identity challenge expired"})
}

func remoteProofMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64) []byte {
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-proof-v1", agentID, strconv.FormatInt(accountID,10),
		profileID, nonce, strconv.FormatInt(timestamp,10),
	}, "\n"))
}

func remoteIdentityMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64, identity Identity) []byte {
	encode := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-identity-v1", agentID, strconv.FormatInt(accountID,10),
		profileID, nonce, strconv.FormatInt(timestamp,10),
		encode(identity.ID), encode(identity.Email), encode(identity.Name),
	}, "\n"))
}

func readRemoteFrame(conn *websocket.Conn) (remoteFrame, error) {
	var frame remoteFrame
	_, payload, err := conn.ReadMessage()
	if err != nil { return frame, err }
	if err := json.Unmarshal(payload, &frame); err != nil { return frame, errors.New("Gateway returned an invalid Browser Agent frame") }
	return frame, nil
}

func sanitizeRemoteError(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune { if r < 32 || r == 127 { return ' ' }; return r }, value)
	if len(value) > 256 { value = value[:256] }
	if value == "" { return "Browser Agent operation failed" }
	return value
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration); defer timer.Stop()
	select { case <-ctx.Done(): return ctx.Err(); case <-timer.C: return nil }
}
