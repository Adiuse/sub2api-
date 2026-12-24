package dotconnector

import (
	"context"
	"time"
)

// A task result is bound to the exact terminal observation stored in the
// existing journal. No completion or result is inferred from message text.
type TaskResultEvidence struct {
	Scope                                                 Scope
	Generation, RequestID, MessageID, TaskID, EvidenceRef string
	Pages                                                 []FeedPage
}
type TaskResultReader interface {
	ReadTaskResult(context.Context, Scope, string, string, string, string) (TaskResultEvidence, error)
}

// ReadTaskResult retrieves a bounded verified result from an authorized
// adapter; this is not a private upstream implementation. Large results
// must use the separately paginated feed/attachment paths.
func (c *Coordinator) ReadTaskResult(ctx context.Context, target Target, requestID string, reader TaskResultReader) (partsResult []FeedItem, resultErr error) {
	if reader == nil || !validID(requestID) {
		return nil, ErrUnavailable
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return nil, err
	}
	doneAudit := startAudit(ctx, b, "task_result", requestID)
	defer func() { doneAudit(resultErr, "") }()
	rec, err := c.ledger.Get(ctx, b.Scope, requestID)
	if err != nil {
		return nil, err
	}
	if rec.State != Completed || !validID(rec.TaskID) || !validID(rec.MessageID) || !validID(rec.EvidenceRef) {
		return nil, ErrEvidence
	}
	permit, err := c.ledger.AcquireRead(ctx, b)
	if err != nil {
		return nil, err
	}
	kind, after := Incompatible, time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, c.ledger, b, permit, kind, after); e != nil && resultErr == nil {
			partsResult = nil
			resultErr = e
		}
	}()
	if current, e := c.binding(ctx, target); e != nil || current != b {
		return nil, ErrScope
	}
	if err = c.ledger.CheckReadPermit(ctx, b, permit, 17*time.Second); err != nil {
		return nil, err
	}
	call, cancel := context.WithTimeout(ctx, readTimeout)
	result, err := reader.ReadTaskResult(call, b.Scope, b.Generation, rec.RequestID, rec.TaskID, rec.EvidenceRef)
	callErr := call.Err()
	cancel()
	if err != nil || callErr != nil {
		kind, after = observationFailure(err, callErr)
		if err != nil {
			return nil, err
		}
		return nil, callErr
	}
	if result.Scope != b.Scope || result.Generation != b.Generation || result.RequestID != requestID || result.MessageID != rec.MessageID || result.TaskID != rec.TaskID || result.EvidenceRef != rec.EvidenceRef {
		return nil, ErrEvidence
	}
	parts, err := ReplyParts(b, rec.MessageID, result.Pages...)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, ErrEvidence
	}
	total := 0
	for _, part := range parts {
		total += len(part.Text)
		if total > maxDotAttachmentBytes {
			return nil, ErrFeedLimit
		}
	}
	if current, e := c.binding(ctx, target); e != nil || current != b {
		return nil, ErrScope
	}
	// The recorded result is immutable, but recheck access after network I/O.
	now, err := c.ledger.Get(ctx, b.Scope, requestID)
	if err != nil || now.State != Completed || now.TaskID != rec.TaskID || now.EvidenceRef != rec.EvidenceRef || now.MessageID != rec.MessageID {
		return nil, ErrEvidence
	}
	if current, e := c.binding(ctx, target); e != nil || current != b {
		return nil, ErrScope
	}
	kind = 0
	return parts, nil
}
