package chatgptbrowseragent

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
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
	Reason     string
	HTTPStatus int
}

func (e *ConnectionError) Error() string {
	msg := "browser agent connection: " + string(e.Code)
	if reason := SafeConnectionReason(e.Reason); reason != "" {
		msg += ": " + reason
	}
	if e.HTTPStatus >= 100 && e.HTTPStatus <= 599 {
		msg += fmt.Sprintf(" (HTTP %d)", e.HTTPStatus)
	}
	return msg
}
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
		out := NewConnectionErrorWithReason(typed.Code, typed.Reason, err, typed.RetryAfter)
		if typed.HTTPStatus >= 100 && typed.HTTPStatus <= 599 {
			out.HTTPStatus = typed.HTTPStatus
		}
		return out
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

// DecodeConnectionFrame checks the complete wire object before decoding into
// a typed target. Both handshake and active peers use the same contract.
func DecodeConnectionFrame(payload []byte, target any) error {
	protocol := func(err error) error { return NewConnectionError(CodeProtocolIncompatible, err, 0) }
	if len(payload) > maxRemoteFrameBytes || !strictjson.Object(payload) {
		return protocol(nil)
	}
	var envelope struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(payload, &envelope) != nil || envelope.Type == "" || strings.TrimSpace(envelope.Type) != envelope.Type {
		return protocol(nil)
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

// These diagnostic labels are intentionally independent of the existing v5
// error codes. Never echo remote text, URLs, credentials or response bodies.
const (
	ReasonPairingInvalid           = "pairing_code_invalid_or_expired"
	ReasonPairingExpired           = "pairing_code_expired"
	ReasonPairingLocked            = "pairing_code_locked"
	ReasonPairingProfileMismatch   = "pairing_profile_mismatch"
	ReasonPairingSettingsMismatch  = "pairing_browser_settings_mismatch"
	ReasonPairingProofInvalid      = "pairing_device_proof_invalid"
	ReasonPairingClockMismatch     = "pairing_clock_mismatch"
	ReasonPairingSuperseded        = "pairing_code_consumed_or_superseded"
	ReasonDeviceCredentialRejected = "device_credential_rejected"
	ReasonGatewayLookupFailed      = "gateway_pairing_lookup_failed"
	ReasonGatewayUnavailable       = "gateway_service_unavailable"
	ReasonGatewayUnspecified       = "gateway_did_not_provide_safe_failure_detail"
	ReasonHTTPUpgradeRejected      = "gateway_websocket_upgrade_rejected"
	ReasonHTTPRateLimited          = "gateway_rate_limited"
	ReasonHTTPRequiresWSS          = "gateway_requires_secure_websocket_or_compatible_protocol"
	ReasonHTTPServerError          = "gateway_http_server_error"
	ReasonDialDNS                  = "gateway_dns_resolution_failed"
	ReasonDialTimeout              = "gateway_connection_timeout"
	ReasonDialRefused              = "gateway_connection_refused"
	ReasonDialTLS                  = "gateway_tls_validation_or_handshake_failed"
	ReasonDialNetwork              = "gateway_network_connection_failed"
	ReasonChallengeRead            = "gateway_proof_challenge_not_received"
	ReasonWelcomeRead              = "gateway_welcome_not_received"
	ReasonReceiptRead              = "gateway_pairing_acknowledgement_not_received"
	ReasonHandshakeWrite           = "gateway_handshake_write_failed"
)

func SafeConnectionReason(reason string) string {
	switch reason {
	case ReasonPairingInvalid, ReasonPairingExpired, ReasonPairingLocked, ReasonPairingProfileMismatch, ReasonPairingSettingsMismatch, ReasonPairingProofInvalid, ReasonPairingClockMismatch, ReasonPairingSuperseded, ReasonDeviceCredentialRejected, ReasonGatewayLookupFailed, ReasonGatewayUnavailable, ReasonGatewayUnspecified, ReasonHTTPUpgradeRejected, ReasonHTTPRateLimited, ReasonHTTPRequiresWSS, ReasonHTTPServerError, ReasonDialDNS, ReasonDialTimeout, ReasonDialRefused, ReasonDialTLS, ReasonDialNetwork, ReasonChallengeRead, ReasonWelcomeRead, ReasonReceiptRead, ReasonHandshakeWrite:
		return reason
	}
	return ""
}

func NewConnectionErrorWithReason(code ConnectionErrorCode, reason string, cause error, retryAfter time.Duration) *ConnectionError {
	out := NewConnectionError(code, cause, retryAfter)
	out.Reason = SafeConnectionReason(reason)
	return out
}

func connectionErrorAt(err error, reason string) *ConnectionError {
	out := ClassifyConnectionError(err, CodeRetryable)
	if out.Reason == "" {
		out.Reason = SafeConnectionReason(reason)
	}
	return out
}

func classifyDialError(response *http.Response, cause error, now time.Time) *ConnectionError {
	if response == nil {
		reason := ReasonDialNetwork
		var dns *net.DNSError
		var netErr net.Error
		var unknownAuthority x509.UnknownAuthorityError
		var invalidCert x509.CertificateInvalidError
		var hostname x509.HostnameError
		var tlsHeader tls.RecordHeaderError
		switch {
		case errors.As(cause, &dns):
			reason = ReasonDialDNS
		case errors.Is(cause, syscall.ECONNREFUSED):
			reason = ReasonDialRefused
		case errors.As(cause, &unknownAuthority) || errors.As(cause, &invalidCert) || errors.As(cause, &hostname) || errors.As(cause, &tlsHeader):
			reason = ReasonDialTLS
		case errors.As(cause, &netErr) && netErr.Timeout():
			reason = ReasonDialTimeout
		}
		return connectionErrorAt(cause, reason)
	}
	delay := parseRetryAfter(response.Header.Get("Retry-After"), now)
	var out *ConnectionError
	switch {
	case response.StatusCode == http.StatusTooManyRequests:
		out = NewConnectionErrorWithReason(CodeRateLimited, ReasonHTTPRateLimited, cause, delay)
	case response.StatusCode == http.StatusUpgradeRequired:
		out = NewConnectionErrorWithReason(CodeProtocolIncompatible, ReasonHTTPRequiresWSS, cause, 0)
	case response.StatusCode == http.StatusRequestTimeout || response.StatusCode >= 500:
		out = NewConnectionErrorWithReason(CodeRetryable, ReasonHTTPServerError, cause, delay)
	default:
		// An intermediary can return 401/403 without verifying a device token.
		out = NewConnectionErrorWithReason(CodeUnknown, ReasonHTTPUpgradeRejected, cause, delay)
	}
	if response.StatusCode >= 100 && response.StatusCode <= 599 {
		out.HTTPStatus = response.StatusCode
	}
	return out
}

// CredentialReceiptNonce binds a possession receipt to the specific offer.
// The receipt is signed using the normal account/profile-scoped device proof.
func CredentialReceiptNonce(nonce, token string) string {
	digest := sha256.Sum256([]byte(token))
	return "credential-saved:" + nonce + ":" + hex.EncodeToString(digest[:])
}
