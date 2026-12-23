package dotconnector

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dotidentity"
	"unicode/utf8"
)

var (
	ErrUnavailable = errors.New("dot connector: authorized transport unavailable")
	ErrUncertain   = errors.New("dot connector: delivery uncertain; reconcile, do not resend")
	ErrEvidence    = errors.New("dot connector: invalid or uncorrelated transport evidence")
)

// Binding is returned by a trusted server-side resolver, not decoded from a
// client request. Generation pins it to the currently verified connection.
// Key is a dedicated per-binding journal key, never a browser credential.
type Binding struct {
	Scope      Scope
	Generation string
	Key        [32]byte
}

func (b Binding) valid() bool {
	return b.Scope.valid() && validID(b.Generation) && b.Key != [32]byte{}
}

// Target selects an explicitly authorized room. Caller identity must be
// obtained from the gateway's authenticated request context, never a user ID
// supplied in Target. A resolver must reject revoked grants and stale sessions.
type Target struct {
	AccountID     int64
	DotID, RoomID string
}

type BindingResolver interface {
	Resolve(context.Context, Target) (Binding, error)
}

// SendReceipt is evidence from the authorized transport, not a local ID.
// Rejected may only be set if no send was dispatched. Errors, timeouts and
// missing acknowledgments are always uncertain.
type SendReceipt struct {
	Scope                                    Scope
	Generation, RequestID, MessageID, TaskID string
	Rejected                                 bool
}

// Snapshot is a read-only observation. Terminal states require explicit
// task-specific evidence from the same authorized source; text stability,
// message count and time elapsed do not imply completion.
type Snapshot struct {
	Scope                          Scope
	Generation, RequestID          string
	MessageID, TaskID, EvidenceRef string
	State                          State
}

// Transport is the boundary for a reviewed, authorized real adapter. The
// adapter must recheck the Binding and connection generation at dispatch and
// must never switch account, replay a send or use another model. The interface
// does not define or implement any private upstream endpoint.
type Transport interface {
	Send(context.Context, Binding, string, string) (SendReceipt, error)
	Observe(context.Context, Binding, Record) (Snapshot, error)
}

type Ledger interface {
	ReadAdmission
	Reserve(context.Context, Scope, string, [32]byte) (Record, bool, error)
	Get(context.Context, Scope, string) (Record, error)
	Observe(context.Context, Scope, string, Observation) (Record, error)
}

type Coordinator struct {
	resolver  BindingResolver
	ledger    Ledger
	transport Transport
}

func NewCoordinator(resolver BindingResolver, journal Ledger, transport Transport) (*Coordinator, error) {
	if resolver == nil || journal == nil || transport == nil {
		return nil, ErrUnavailable
	}
	return &Coordinator{resolver: resolver, ledger: journal, transport: transport}, nil
}

func (c *Coordinator) binding(ctx context.Context, target Target) (Binding, error) {
	if c == nil || ctx == nil || target.AccountID <= 0 || !dotidentity.Valid(target.DotID) || !validID(target.RoomID) {
		return Binding{}, ErrScope
	}
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	b, err := c.resolver.Resolve(ctx, target)
	if err != nil {
		return Binding{}, err
	}
	if !b.valid() || b.Scope.AccountID != target.AccountID || b.Scope.DotID != target.DotID || b.Scope.RoomID != target.RoomID {
		return Binding{}, ErrScope
	}
	return b, nil
}

const maxMessageBytes = 64 << 10
const sendTimeout = 30 * time.Second
const readTimeout = 15 * time.Second

// Submit records intent, then submits once. It returns immediately after
// acceptance (not completion). On any ambiguous failure after reservation the
// record stays non-retryable, including a crash before recording Unknown.
func (c *Coordinator) Submit(ctx context.Context, target Target, requestID, text string) (record Record, resultErr error) {
	if !validID(requestID) || len(text) == 0 || len(text) > maxMessageBytes || !utf8.ValidString(text) {
		return Record{}, ErrConflict
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return Record{}, err
	}
	doneAudit := startAudit(ctx, b, "submit", requestID)
	defer func() { doneAudit(resultErr, record.MessageID) }()
	digest, err := Digest(b.Key[:], []byte(text))
	if err != nil {
		return Record{}, err
	}
	r, fresh, err := c.ledger.Reserve(ctx, b.Scope, requestID, digest)
	if err != nil {
		return Record{}, err
	}
	if !fresh {
		// An existing unresolved intent is not a successful receipt. A caller
		// retrying after restart must get an explicit uncertain response.
		if current, err := c.binding(ctx, target); err != nil || current != b {
			return Record{}, ErrScope
		}
		if r.State == Intent || r.State == Unknown {
			return r, ErrUncertain
		}
		return r, nil
	}
	permit, err := c.ledger.AcquireRead(ctx, b)
	if err != nil {
		// Admission failed before external dispatch. A real hold is a
		// definite rejection, not an ambiguous receipt or a reason to retry.
		if errors.Is(err, ErrReadHeld) {
			if updated, e := c.ledger.Observe(ctx, b.Scope, requestID, Observation{State: Rejected}); e == nil {
				if current, e := c.binding(ctx, target); e == nil && current == b {
					return updated, ErrReadHeld
				}
			}
		}
		return c.uncertain(ctx, b, r)
	}
	finishKind, finishAfter := Incompatible, time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, c.ledger, b, permit, finishKind, finishAfter); e != nil && resultErr == nil {
			record = Record{RequestID: requestID, State: Unknown}
			resultErr = ErrUncertain
		}
	}()
	// Establish a second binding immediately before dispatch; an adapter
	// must recheck it atomically at the actual send point as well.
	current, err := c.binding(ctx, target)
	if err != nil || current != b {
		return c.uncertain(ctx, b, r)
	}
	if err = c.ledger.CheckReadPermit(ctx, b, permit, 32*time.Second); err != nil {
		return c.uncertain(ctx, b, r)
	}
	callCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	receipt, err := c.transport.Send(callCtx, b, requestID, text)
	callErr := callCtx.Err()
	cancel()
	if err != nil || callErr != nil {
		finishKind, finishAfter = observationFailure(err, callErr)
	}
	if err != nil || callErr != nil || receipt.Scope != b.Scope || receipt.Generation != b.Generation || receipt.RequestID != requestID {
		return c.uncertain(ctx, b, r)
	}
	obs := Observation{State: Accepted, MessageID: receipt.MessageID, TaskID: receipt.TaskID}
	if receipt.Rejected {
		if receipt.MessageID != "" || receipt.TaskID != "" {
			return c.uncertain(ctx, b, r)
		}
		obs = Observation{State: Rejected}
	} else if !validID(receipt.MessageID) || (receipt.TaskID != "" && !validID(receipt.TaskID)) {
		return c.uncertain(ctx, b, r)
	}
	if current, err := c.binding(ctx, target); err != nil || current != b {
		return c.uncertain(ctx, b, r)
	}
	updated, err := c.ledger.Observe(ctx, b.Scope, requestID, obs)
	if err != nil {
		return c.uncertain(ctx, b, r)
	}
	// The receipt was committed but the permission may have changed during
	// that transaction. Do not expose prior-scope evidence or suggest retry.
	if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
		return Record{RequestID: requestID, State: Unknown}, ErrUncertain
	}
	finishKind = 0
	return updated, nil
}

func (c *Coordinator) uncertain(ctx context.Context, b Binding, r Record) (Record, error) {
	// A canceled request must not leave the caller believing it is safe to
	// retry; reserve already exists. Best-effort bounded journal update.
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	updated, err := c.ledger.Observe(persist, b.Scope, r.RequestID, Observation{State: Unknown})
	if err == nil {
		return updated, ErrUncertain
	}
	return r, ErrUncertain
}

// Status never performs upstream I/O. It can be polled even while a task is
// long-running. Scope validation is repeated on each call.
func (c *Coordinator) Status(ctx context.Context, target Target, requestID string) (record Record, resultErr error) {
	if !validID(requestID) {
		return Record{}, ErrConflict
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return Record{}, err
	}
	doneAudit := startAudit(ctx, b, "status", requestID)
	defer func() { doneAudit(resultErr, record.MessageID) }()
	r, err := c.ledger.Get(ctx, b.Scope, requestID)
	if err != nil {
		return Record{}, err
	}
	if current, err := c.binding(ctx, target); err != nil || current != b {
		return Record{}, ErrScope
	}
	return r, nil
}

// Refresh performs exactly one bounded read-only observation. In particular,
// recovery of intent/unknown cannot trigger a new Send. It only accepts a
// correlated receipt or an explicit terminal event for an accepted request.
func (c *Coordinator) Refresh(ctx context.Context, target Target, requestID string) (record Record, resultErr error) {
	if !validID(requestID) {
		return Record{}, ErrConflict
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return Record{}, err
	}
	doneAudit := startAudit(ctx, b, "refresh", requestID)
	defer func() { doneAudit(resultErr, record.MessageID) }()
	r, err := c.ledger.Get(ctx, b.Scope, requestID)
	if err != nil {
		return Record{}, err
	}
	if current, err := c.binding(ctx, target); err != nil || current != b {
		return Record{}, ErrScope
	}
	if r.State == Completed || r.State == Failed || r.State == Rejected {
		return r, nil
	}
	permit, err := c.ledger.AcquireRead(ctx, b)
	if err != nil {
		return Record{}, err
	}
	finishKind, finishAfter := Incompatible, time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, c.ledger, b, permit, finishKind, finishAfter); e != nil && resultErr == nil {
			record = Record{}
			resultErr = e
		}
	}()
	if current, e := c.binding(ctx, target); e != nil || current != b {
		return Record{}, ErrScope
	}
	if err = c.ledger.CheckReadPermit(ctx, b, permit, 17*time.Second); err != nil {
		return Record{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, readTimeout)
	snap, err := c.transport.Observe(callCtx, b, r)
	callErr := callCtx.Err()
	cancel()
	if err != nil || callErr != nil {
		finishKind, finishAfter = observationFailure(err, callErr)
	}
	// Recheck even for an UNKNOWN observation or transport error: neither
	// path is allowed to return previous room metadata after a rebind.
	if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
		return Record{}, ErrScope
	}
	if err != nil {
		return r, err
	}
	if callErr != nil {
		return r, callErr
	}
	if snap.Scope != b.Scope || snap.Generation != b.Generation || snap.RequestID != requestID {
		return r, ErrEvidence
	}
	if snap.State == Unknown {
		if snap.MessageID != "" || snap.TaskID != "" || snap.EvidenceRef != "" {
			return r, ErrEvidence
		}
		finishKind = 0
		return r, nil
	}
	if snap.State != Accepted && snap.State != Completed && snap.State != Failed {
		return r, ErrEvidence
	}
	if !validID(snap.MessageID) || (snap.TaskID != "" && !validID(snap.TaskID)) {
		return r, ErrEvidence
	}
	if snap.State == Accepted && snap.EvidenceRef != "" {
		return r, ErrEvidence
	}
	if (snap.State == Completed || snap.State == Failed) && (!validID(snap.EvidenceRef) || r.State != Accepted) {
		return r, ErrEvidence
	}
	if r.MessageID != "" && snap.MessageID != r.MessageID {
		return r, ErrEvidence
	}
	if r.TaskID != "" && snap.TaskID != r.TaskID {
		return r, ErrEvidence
	}
	if current, err := c.binding(ctx, target); err != nil || current != b {
		return Record{}, ErrScope
	}
	// A running task may obtain its task ID after the message is accepted.
	// The Journal transition protects against any subsequent ID change.
	updated, err := c.ledger.Observe(ctx, b.Scope, requestID, Observation{State: snap.State, MessageID: snap.MessageID, TaskID: snap.TaskID, EvidenceRef: snap.EvidenceRef})
	if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
		return Record{}, ErrScope
	}
	if err == nil {
		finishKind = 0
	}
	return updated, err
}
