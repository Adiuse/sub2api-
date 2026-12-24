package dotconnector

import (
	"context"
	"errors"
	"time"
)

// ReadObservationError is a normalized, content-free result from an authorized
// upstream reader. It is not a parser for any undocumented endpoint.
type ReadObservationError struct {
	Kind       ReadFailure
	RetryAfter time.Duration
}

func (e *ReadObservationError) Error() string { return "dot connector: read observation unavailable" }

// FeedReader must prove the requested room and cursor continuity. No journal
// key leaves the coordinator, and no caller-selected HTTP endpoint is accepted.
type FeedReader interface {
	ReadPage(context.Context, Scope, string, string) (FeedPage, error)
}
type ReadPermit struct {
	Scope      Scope
	Generation string
	ID         string
}
type ReadAdmission interface {
	AcquireRead(context.Context, Binding) (ReadPermit, error)
	CheckReadPermit(context.Context, Binding, ReadPermit, time.Duration) error
	FinishRead(context.Context, Binding, ReadPermit, ReadFailure, time.Duration) error
}
type RecoveryStore interface {
	FeedCheckpointStore
	ReadAdmission
	Checkpoint(context.Context, Binding) (Checkpoint, error)
}

func observationFailure(err error, deadline error) (ReadFailure, time.Duration) {
	kind, after := Temporary, time.Duration(0)
	var observed *ReadObservationError
	if errors.As(err, &observed) && observed != nil {
		kind, after = observed.Kind, observed.RetryAfter
		if kind < Temporary || kind > Incompatible || after < 0 {
			return Incompatible, 0
		}
	} else if deadline == nil {
		kind = Incompatible
	}
	return kind, after
}
func finishReservation(ctx context.Context, store ReadAdmission, b Binding, p ReadPermit, kind ReadFailure, after time.Duration) error {
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return store.FinishRead(persist, b, p, kind, after)
}

type RecoveryProgress struct {
	Checkpoint Checkpoint
	Pages      int
	More       bool
}

// RecoverFeed performs a bounded, ordered backfill from the last durable
// consumer acknowledgement. A signal/disconnection is only a reason to run
// this read, never evidence of a message or authority to send. On failure it
// leaves the pending page and cursor recoverable; no blind retry or fallback.
func (c *Coordinator) RecoverFeed(ctx context.Context, target Target, limit int, store RecoveryStore, reader FeedReader, consumer FeedConsumer) (RecoveryProgress, error) {
	return c.recoverFeed(ctx, target, nil, limit, store, reader, consumer)
}
func (c *Coordinator) recoverFeed(ctx context.Context, target Target, expected *Binding, limit int, store RecoveryStore, reader FeedReader, consumer FeedConsumer) (progress RecoveryProgress, resultErr error) {
	if store == nil || reader == nil || consumer == nil || limit < 1 || limit > 100 {
		return RecoveryProgress{}, ErrUnavailable
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return RecoveryProgress{}, err
	}
	if expected != nil && b != *expected {
		return RecoveryProgress{}, ErrScope
	}
	doneAudit := startAudit(ctx, b, "recover_feed", "")
	defer func() { doneAudit(resultErr, "") }()
	ctx, cancelBudget := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelBudget()
	cp, err := store.Checkpoint(ctx, b)
	if err != nil {
		return RecoveryProgress{}, err
	}
	result := RecoveryProgress{Checkpoint: cp, More: true}
	fail := func(err error) (RecoveryProgress, error) {
		if current, e := c.binding(ctx, target); e != nil || current != b {
			return RecoveryProgress{}, ErrScope
		}
		return result, err
	}
	for result.Pages < limit {
		current, e := c.binding(ctx, target)
		if e != nil || current != b {
			return RecoveryProgress{}, ErrScope
		}
		permit, e := store.AcquireRead(ctx, b)
		if e != nil {
			return fail(e)
		}
		// Persist the outcome even if the request was canceled. The native
		// binding/lease still gates the write. Unknown attempts retain the hold.
		finish := func(kind ReadFailure, after time.Duration) error {
			return finishReservation(ctx, store, b, permit, kind, after)
		}
		if current, e = c.binding(ctx, target); e != nil || current != b {
			_ = finish(Incompatible, 0)
			return RecoveryProgress{}, ErrScope
		}
		// Another worker may have acknowledged a page before this
		// reservation was acquired. Read the current checkpoint under the
		// reservation rather than requesting an older cursor.
		currentCheckpoint, checkpointErr := store.Checkpoint(ctx, b)
		if checkpointErr != nil {
			_ = finish(Incompatible, 0)
			return fail(checkpointErr)
		}
		if currentCheckpoint.Count < result.Checkpoint.Count {
			_ = finish(Incompatible, 0)
			return fail(ErrGap)
		}
		result.Checkpoint = currentCheckpoint
		if e = store.CheckReadPermit(ctx, b, permit, 35*time.Second); e != nil {
			_ = finish(Incompatible, 0)
			return fail(e)
		}
		readCtx, cancel := context.WithTimeout(ctx, readTimeout)
		page, e := reader.ReadPage(readCtx, b.Scope, b.Generation, result.Checkpoint.Cursor)
		readErr := readCtx.Err()
		cancel()
		if current, bErr := c.binding(ctx, target); bErr != nil || current != b {
			_ = finish(Incompatible, 0)
			return RecoveryProgress{}, ErrScope
		}
		if e != nil || readErr != nil {
			kind, after := observationFailure(e, readErr)
			if holdErr := finish(kind, after); holdErr != nil {
				return fail(holdErr)
			}
			if readErr != nil {
				return fail(readErr)
			}
			return fail(&ReadObservationError{Kind: kind, RetryAfter: after})
		}
		if e = ValidatePage(b, result.Checkpoint.Cursor, page); e != nil {
			_ = finish(Incompatible, 0)
			return fail(e)
		}
		if e = store.CheckReadPermit(ctx, b, permit, 17*time.Second); e != nil {
			_ = finish(Incompatible, 0)
			return fail(e)
		}
		next, _, e := c.DeliverPage(ctx, target, page, store, consumer)
		if e != nil {
			_ = finish(Incompatible, 0)
			if current, bErr := c.binding(ctx, target); bErr != nil || current != b {
				return RecoveryProgress{}, ErrScope
			}
			return fail(e)
		}
		if next.Cursor != page.Next || next.Count != result.Checkpoint.Count+len(page.Items) {
			_ = finish(Incompatible, 0)
			return fail(ErrEvidence)
		}
		if e = finish(0, 0); e != nil {
			return fail(e)
		}
		if current, bErr := c.binding(ctx, target); bErr != nil || current != b {
			return RecoveryProgress{}, ErrScope
		}
		result.Checkpoint = next
		result.Pages++
		result.More = page.More
		if !page.More {
			return result, nil
		}
	}
	// More remains true: the caller may explicitly resume at the durable cursor.
	return result, nil
}

// FeedSignal is an authenticated hint, not a message. The eventual upstream
// subscription must verify it before calling this method. Reordered or
// duplicated signals can at most request bounded, cursor-checked recovery.
type FeedSignal struct {
	Scope            Scope
	Generation, Kind string
}

func (c *Coordinator) HandleFeedSignal(ctx context.Context, target Target, signal FeedSignal, limit int, store RecoveryStore, reader FeedReader, consumer FeedConsumer) (RecoveryProgress, error) {
	b, err := c.binding(ctx, target)
	if err != nil {
		return RecoveryProgress{}, err
	}
	if signal.Scope != b.Scope || signal.Generation != b.Generation || (signal.Kind != "feed_changed" && signal.Kind != "connection_restored") {
		return RecoveryProgress{}, ErrEvidence
	}
	return c.recoverFeed(ctx, target, &b, limit, store, reader, consumer)
}
