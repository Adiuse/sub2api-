package dotconnector

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"
)

// Audit references are keyed and domain-separated, never the request text,
// attachment filename, ID supplied by an outside caller, or credential.
func auditReference(b Binding, id string) string {
	if !b.valid() || !validID(id) {
		return ""
	}
	digest, e := Digest(b.Key[:], append([]byte("dot-audit-ref-v1\x00"), []byte(id)...))
	if e != nil {
		return ""
	}
	return hex.EncodeToString(digest[:16])
}
func auditCode(err error) string {
	var normalized *ReadObservationError
	if errors.As(err, &normalized) && normalized != nil {
		switch normalized.Kind {
		case Temporary:
			return "temporary_read_failure"
		case RateLimited:
			return "rate_limited"
		case Unauthorized:
			return "upstream_unauthorized"
		case InteractionRequired:
			return "interaction_required"
		case Incompatible:
			return "incompatible_schema"
		}
	}
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrScope):
		return "scope_denied"
	case errors.Is(err, ErrApprovalDenied):
		return "approval_denied"
	case errors.Is(err, ErrReadHeld):
		return "rate_hold"
	case errors.Is(err, ErrUncertain):
		return "delivery_uncertain"
	case errors.Is(err, ErrConflict) || errors.Is(err, ErrBusy):
		return "conflict"
	case errors.Is(err, ErrGap):
		return "feed_gap"
	case errors.Is(err, ErrEvidence) || errors.Is(err, ErrTransition):
		return "invalid_evidence"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "unavailable"
	}
}
func startAudit(ctx context.Context, b Binding, operation, id string) func(error, string) {
	started := time.Now()
	ref := auditReference(b, id)
	return func(err error, receipt string) {
		slog.InfoContext(ctx, "dot_connector_operation", "component", "audit.dot_connector", "operation", operation,
			"account_id", b.Scope.AccountID, "request_ref", ref, "receipt_ref", auditReference(b, receipt), "code", auditCode(err), "duration_ms", time.Since(started).Milliseconds())
	}
}
