package chatgptbrowseragent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// ConnectionErrorCode is the shared Gateway/Agent WSS error contract.
type ConnectionErrorCode string

const (
	CodeCredentialRejected   = "credential_rejected"
	CodeRetryable            = "retryable"
	CodeIdentityMismatch     = "identity_mismatch"
	CodeInteractionRequired  = "interaction_required"
	CodeProtocolIncompatible = "protocol_incompatible"
	CodeRateLimited          = "rate_limited"
	CodeUnknown              = "unknown"
)

// ConnectionError retains the cause without exposing its text on the wire.
type ConnectionError struct {
	Code       ConnectionErrorCode
	RetryAfter time.Duration
	Cause      error
}

func (e *ConnectionError) Error() string { return "browser agent connection: " + string(e.Code) }
func (e *ConnectionError) Unwrap() error { return e.Cause }

func (e *ConnectionError) Is(target error) bool {
	switch e.Code {
	case CodeCredentialRejected:
		return target == errRemoteCredentialRejected
	case CodeIdentityMismatch:
		return target == ErrIdentityMismatch
	case CodeInteractionRequired:
		return target == ErrUpstreamInteractionRequired
	case CodeProtocolIncompatible:
		return target == errRemoteProtocol
	case CodeUnknown:
		return target == errRemoteUnknown
	default:
		return false
	}
}

func NewConnectionError(code ConnectionErrorCode, cause error, retryAfter time.Duration) *ConnectionError {
	switch code {
	case CodeCredentialRejected, CodeRetryable, CodeIdentityMismatch, CodeInteractionRequired, CodeProtocolIncompatible, CodeRateLimited, CodeUnknown:
	default:
		code = CodeUnknown
	}
	return &ConnectionError{Code: code, Cause: cause, RetryAfter: max(0, retryAfter)}
}

// ClassifyConnectionError never infers credential rejection from transport
// failures, remote text, HTTP status or an unknown error code.
func ClassifyConnectionError(err error, fallback ConnectionErrorCode) *ConnectionError {
	var typed *ConnectionError
	if errors.As(err, &typed) {
		return NewConnectionError(typed.Code, err, typed.RetryAfter)
	}
	var networkErr net.Error
	var closeErr *websocket.CloseError
	switch {
	case errors.Is(err, errRemoteCredentialRejected):
		return NewConnectionError(CodeCredentialRejected, err, 0)
	case errors.Is(err, ErrIdentityMismatch):
		return NewConnectionError(CodeIdentityMismatch, err, 0)
	case errors.Is(err, ErrUpstreamInteractionRequired):
		return NewConnectionError(CodeInteractionRequired, err, 0)
	case errors.Is(err, errRemoteProtocol):
		return NewConnectionError(CodeProtocolIncompatible, err, 0)
	case errors.Is(err, errRemoteUnknown):
		return NewConnectionError(CodeUnknown, err, 0)
	case errors.As(err, &closeErr):
		switch closeErr.Code {
		case websocket.CloseProtocolError, websocket.CloseUnsupportedData, websocket.CloseInvalidFramePayloadData, websocket.CloseMessageTooBig:
			return NewConnectionError(CodeProtocolIncompatible, err, 0)
		case websocket.ClosePolicyViolation:
			return NewConnectionError(CodeUnknown, err, 0)
		default:
			return NewConnectionError(CodeRetryable, err, 0)
		}
	case errors.As(err, &networkErr), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return NewConnectionError(CodeRetryable, err, 0)
	default:
		return NewConnectionError(fallback, err, 0)
	}
}

// DecodeConnectionFrame rejects duplicate (including case-folded) top-level
// fields before JSON unmarshalling. Malformed input is never a credential error.
func DecodeConnectionFrame(payload []byte, target any) error {
	protocol := func(err error) error { return NewConnectionError(CodeProtocolIncompatible, err, 0) }
	if len(payload) == 0 || len(payload) > maxRemoteFrameBytes {
		return protocol(nil)
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return protocol(err)
	}
	nodes := 0
	hasType := false
	var walk func(int, bool) error
	walk = func(depth int, topLevel bool) error {
		nodes++
		if depth > 64 || nodes > 100000 {
			return errors.New("browser agent frame complexity limit")
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("invalid browser agent frame key")
				}
				key = strings.ToLower(key)
				if seen[key] {
					return errors.New("duplicate browser agent frame field")
				}
				seen[key] = true
				if topLevel && key == "type" {
					hasType = true
				}
				if err := walk(depth+1, false); err != nil {
					return err
				}
			}
			closing, err := decoder.Token()
			if err != nil || closing != json.Delim('}') {
				return errors.New("invalid browser agent frame object")
			}
		case json.Delim('['):
			for decoder.More() {
				if err := walk(depth+1, false); err != nil {
					return err
				}
			}
			closing, err := decoder.Token()
			if err != nil || closing != json.Delim(']') {
				return errors.New("invalid browser agent frame array")
			}
		case json.Delim('}'), json.Delim(']'):
			return errors.New("unexpected browser agent frame delimiter")
		}
		return nil
	}
	// The root object was already opened above; walk its members without
	// consuming a second opening token.
	rootSeen := make(map[string]bool)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return protocol(err)
		}
		key, ok := keyToken.(string)
		if !ok {
			return protocol(nil)
		}
		key = strings.ToLower(key)
		if rootSeen[key] {
			return protocol(nil)
		}
		rootSeen[key] = true
		if key == "type" {
			hasType = true
		}
		if err := walk(1, false); err != nil {
			return protocol(err)
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') || !hasType {
		return protocol(err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return protocol(err)
	}
	strictDecoder := json.NewDecoder(bytes.NewReader(payload))
	strictDecoder.DisallowUnknownFields()
	if err := strictDecoder.Decode(target); err != nil {
		return protocol(err)
	}
	if _, err := strictDecoder.Token(); err != io.EOF {
		return protocol(err)
	}
	return nil
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		const limit = int64((1<<63 - 1) / int64(time.Second))
		return time.Duration(min(max(seconds, 0), limit)) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, date.Sub(now))
	}
	return 0
}

func retryAfterFromMillis(ms int64) time.Duration {
	const limit = int64((1<<63 - 1) / int64(time.Millisecond))
	return time.Duration(min(max(ms, 0), limit)) * time.Millisecond
}

func classifyDialError(response *http.Response, cause error, now time.Time) *ConnectionError {
	if response == nil {
		return ClassifyConnectionError(cause, CodeRetryable)
	}
	delay := parseRetryAfter(response.Header.Get("Retry-After"), now)
	switch {
	case response.StatusCode == http.StatusTooManyRequests:
		return NewConnectionError(CodeRateLimited, cause, delay)
	case response.StatusCode == http.StatusUpgradeRequired:
		return NewConnectionError(CodeProtocolIncompatible, cause, 0)
	case response.StatusCode == http.StatusRequestTimeout || response.StatusCode >= 500:
		return NewConnectionError(CodeRetryable, cause, delay)
	default:
		// An intermediary can return 401/403 without verifying a device token.
		return NewConnectionError(CodeUnknown, cause, delay)
	}
}

// CredentialReceiptNonce binds a possession receipt to the specific offer.
// The receipt is signed using the normal account/profile-scoped device proof.
func CredentialReceiptNonce(nonce, token string) string {
	digest := sha256.Sum256([]byte(token))
	return "credential-saved:" + nonce + ":" + hex.EncodeToString(digest[:])
}
