package dotconnector

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// ApprovalRequest is a normalized, verified pending decision. Revision must
// identify the exact observed definition (not just a request's title).
// It carries no privileged token and does not infer a provider wire schema.
type ApprovalRequest struct {
	Scope                    Scope
	Generation, ID, Revision string
	Options                  []string
	ExpiresAt                time.Time
}
type OwnerDecision struct {
	Scope                            Scope
	AdminID                          int64
	Generation, ID, Revision, Choice string
	ExpiresAt                        time.Time
	Explicit                         bool
}
type ApprovalReceipt struct {
	Scope                                       Scope
	Generation, ID, Revision, Choice, ReceiptID string
}
type ApprovalState string

const (
	ApprovalIntent  ApprovalState = "intent"
	ApprovalUnknown ApprovalState = "unknown"
	ApprovalApplied ApprovalState = "applied"
)

type ApprovalRecord struct {
	ID        string
	State     ApprovalState
	ReceiptID string
	digest    [32]byte
}

var ErrApprovalDenied = errors.New("dot connector: explicit owner decision unavailable")

// Only a trusted, authenticated owner-facing confirmation implementation may
// supply OwnerDecision. A model/tool argument, text or permissive default is
// never a decision. No public approval handler is registered.
type ApprovalAuthorizer interface {
	AuthorizeDecision(context.Context, ApprovalRequest, string) (OwnerDecision, error)
}
type ApprovalTransport interface {
	ObserveApproval(context.Context, Scope, string, string) (ApprovalRequest, error)
	// Adapter must atomically recheck the current revision, owner, scope and
	// explicit decision immediately before any actual upstream action.
	ApplyApproval(context.Context, ApprovalRequest, OwnerDecision) (ApprovalReceipt, error)
}
type ApprovalStore interface {
	ReadAdmission
	ReserveApproval(context.Context, Scope, string, [32]byte) (ApprovalRecord, bool, error)
	ApprovalStatus(context.Context, Scope, string) (ApprovalRecord, error)
	FinishApproval(context.Context, Scope, string, ApprovalState, string) (ApprovalRecord, error)
}
type ApprovalCoordinator struct {
	bindings  *Coordinator
	store     ApprovalStore
	transport ApprovalTransport
	owner     ApprovalAuthorizer
}

func NewApprovalCoordinator(c *Coordinator, store ApprovalStore, t ApprovalTransport, owner ApprovalAuthorizer) (*ApprovalCoordinator, error) {
	if c == nil || store == nil || t == nil || owner == nil {
		return nil, ErrUnavailable
	}
	return &ApprovalCoordinator{c, store, t, owner}, nil
}

func validApproval(b Binding, r ApprovalRequest, id, revision, choice string, now time.Time) bool {
	if !b.valid() || r.Scope != b.Scope || r.Generation != b.Generation || r.ID != id || r.Revision != revision ||
		!validID(id) || !validID(revision) || !validID(choice) || !now.Before(r.ExpiresAt) || len(r.Options) < 1 || len(r.Options) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, option := range r.Options {
		if !validID(option) || seen[option] {
			return false
		}
		seen[option] = true
	}
	return seen[choice]
}
func matchesOwner(b Binding, r ApprovalRequest, choice string, d OwnerDecision, now time.Time) bool {
	return d.Explicit && d.Scope == b.Scope && d.AdminID == b.Scope.AdminID && d.Generation == b.Generation && d.ID == r.ID && d.Revision == r.Revision && d.Choice == choice && now.Before(d.ExpiresAt) && !d.ExpiresAt.After(r.ExpiresAt)
}
func sameApproval(a, b ApprovalRequest) bool {
	return a.Scope == b.Scope && a.Generation == b.Generation && a.ID == b.ID && a.Revision == b.Revision && a.ExpiresAt.Equal(b.ExpiresAt) && slices.Equal(a.Options, b.Options)
}
func (a *ApprovalCoordinator) observe(ctx context.Context, b Binding, id, revision, choice string) (ApprovalRequest, error) {
	permit, err := a.store.AcquireRead(ctx, b)
	if err != nil {
		return ApprovalRequest{}, err
	}
	if err = a.store.CheckReadPermit(ctx, b, permit, 17*time.Second); err != nil {
		_ = finishReservation(ctx, a.store, b, permit, Incompatible, 0)
		return ApprovalRequest{}, err
	}
	c, cancel := context.WithTimeout(ctx, readTimeout)
	r, err := a.transport.ObserveApproval(c, b.Scope, b.Generation, id)
	readErr := c.Err()
	cancel()
	kind, after := ReadFailure(0), time.Duration(0)
	if err != nil || readErr != nil {
		kind, after = observationFailure(err, readErr)
	}
	if kind == 0 && !validApproval(b, r, id, revision, choice, time.Now()) {
		kind = Incompatible
		err = ErrEvidence
	}
	if e := finishReservation(ctx, a.store, b, permit, kind, after); e != nil {
		return ApprovalRequest{}, e
	}
	if readErr != nil {
		return ApprovalRequest{}, readErr
	}
	if err != nil {
		return ApprovalRequest{}, err
	}
	r.Options = slices.Clone(r.Options)
	return r, nil
}
func (a *ApprovalCoordinator) Status(ctx context.Context, target Target, id string) (ApprovalRecord, error) {
	if a == nil || !validID(id) {
		return ApprovalRecord{}, ErrConflict
	}
	b, err := a.bindings.binding(ctx, target)
	if err != nil {
		return ApprovalRecord{}, err
	}
	rec, err := a.store.ApprovalStatus(ctx, b.Scope, id)
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	return rec, err
}

// Decide requires exact current request evidence and a separately verified
// explicit owner choice, reserves intent before the single external attempt,
// and preserves ambiguous delivery. It is local orchestration only.
func (a *ApprovalCoordinator) Decide(ctx context.Context, target Target, id, revision, choice string) (record ApprovalRecord, resultErr error) {
	if a == nil || !validID(id) || !validID(revision) || !validID(choice) {
		return ApprovalRecord{}, ErrConflict
	}
	b, err := a.bindings.binding(ctx, target)
	if err != nil {
		return ApprovalRecord{}, err
	}
	doneAudit := startAudit(ctx, b, "approval_decision", id)
	defer func() { doneAudit(resultErr, record.ReceiptID) }()
	r, err := a.observe(ctx, b, id, revision, choice)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if !validApproval(b, r, id, revision, choice, time.Now()) {
		return ApprovalRecord{}, ErrEvidence
	}
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	offered := r
	offered.Options = slices.Clone(r.Options)
	d, err := a.owner.AuthorizeDecision(ctx, offered, choice)
	if err != nil || !matchesOwner(b, r, choice, d, time.Now()) {
		return ApprovalRecord{}, ErrApprovalDenied
	}
	current, e := a.bindings.binding(ctx, target)
	if e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	freshRequest, err := a.observe(ctx, b, id, revision, choice)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if !sameApproval(r, freshRequest) || !validApproval(b, freshRequest, id, revision, choice, time.Now()) || !matchesOwner(b, r, choice, d, time.Now()) {
		return ApprovalRecord{}, ErrEvidence
	}
	current, e = a.bindings.binding(ctx, target)
	if e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	digest, err := approvalDigest(b, id, revision, choice)
	if err != nil {
		return ApprovalRecord{}, err
	}
	permit, err := a.store.AcquireRead(ctx, b)
	if err != nil {
		return ApprovalRecord{}, err
	}
	finishKind, finishAfter := ReadFailure(0), time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, a.store, b, permit, finishKind, finishAfter); e != nil && resultErr == nil {
			record = ApprovalRecord{ID: id, State: ApprovalUnknown}
			resultErr = ErrUncertain
		}
	}()
	rec, isNew, err := a.store.ReserveApproval(ctx, b.Scope, id, digest)
	if err != nil {
		return ApprovalRecord{}, err
	}
	uncertain := func() (ApprovalRecord, error) {
		if finishKind == 0 {
			finishKind = Incompatible
		}
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if got, e := a.store.FinishApproval(persist, b.Scope, id, ApprovalUnknown, ""); e == nil {
			rec = got
		}
		rec.ReceiptID = ""
		return rec, ErrUncertain
	}
	if !isNew {
		if current, e = a.bindings.binding(ctx, target); e != nil || current != b {
			return ApprovalRecord{}, ErrScope
		}
		if rec.State != ApprovalApplied {
			return rec, ErrUncertain
		}
		return rec, nil
	}
	current, e = a.bindings.binding(ctx, target)
	if e != nil || current != b || !matchesOwner(b, r, choice, d, time.Now()) {
		return uncertain()
	}
	if err = a.store.CheckReadPermit(ctx, b, permit, 32*time.Second); err != nil {
		return uncertain()
	}
	call, cancel := context.WithTimeout(ctx, sendTimeout)
	receipt, err := a.transport.ApplyApproval(call, r, d)
	callErr := call.Err()
	cancel()
	if err != nil || callErr != nil {
		finishKind, finishAfter = observationFailure(err, callErr)
	}
	if err != nil || callErr != nil || receipt.Scope != b.Scope || receipt.Generation != b.Generation || receipt.ID != id || receipt.Revision != revision || receipt.Choice != choice || !validID(receipt.ReceiptID) {
		return uncertain()
	}
	if current, e = a.bindings.binding(ctx, target); e != nil || current != b {
		return uncertain()
	}
	result, err := a.store.FinishApproval(ctx, b.Scope, id, ApprovalApplied, receipt.ReceiptID)
	if err != nil {
		return uncertain()
	}
	if current, e = a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{ID: id, State: ApprovalUnknown}, ErrUncertain
	}
	return result, nil
}

func approvalDigest(b Binding, id, revision, choice string) ([32]byte, error) {
	raw, _ := json.Marshal([]string{id, revision, choice})
	return Digest(b.Key[:], append([]byte("dot-owner-decision-v1\x00"), raw...))
}

// ApprovalOutcomeReader is a separate read-only contract for a verified
// applied decision. It must not infer application from disappearance of a
// prompt, timeout, or a checkbox in the client.
type ApprovalOutcomeReader interface {
	AppliedDecision(context.Context, Scope, string, string) (ApprovalReceipt, error)
}

// Reconcile never invokes ApplyApproval; it can only close a prior intent/
// unknown if the authorized source proves the exact previously reserved choice.
func (a *ApprovalCoordinator) Reconcile(ctx context.Context, target Target, id string, reader ApprovalOutcomeReader) (record ApprovalRecord, resultErr error) {
	if a == nil || reader == nil || !validID(id) {
		return ApprovalRecord{}, ErrUnavailable
	}
	b, err := a.bindings.binding(ctx, target)
	if err != nil {
		return ApprovalRecord{}, err
	}
	doneAudit := startAudit(ctx, b, "approval_reconcile", id)
	defer func() { doneAudit(resultErr, record.ReceiptID) }()
	rec, err := a.store.ApprovalStatus(ctx, b.Scope, id)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	if rec.State == ApprovalApplied {
		return rec, nil
	}
	permit, err := a.store.AcquireRead(ctx, b)
	if err != nil {
		return ApprovalRecord{}, err
	}
	kind, after := Incompatible, time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, a.store, b, permit, kind, after); e != nil && resultErr == nil {
			record = ApprovalRecord{}
			resultErr = e
		}
	}()
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	if err = a.store.CheckReadPermit(ctx, b, permit, 17*time.Second); err != nil {
		return ApprovalRecord{}, err
	}
	call, cancel := context.WithTimeout(ctx, readTimeout)
	receipt, err := reader.AppliedDecision(call, b.Scope, b.Generation, id)
	callErr := call.Err()
	cancel()
	if err != nil || callErr != nil {
		kind, after = observationFailure(err, callErr)
		if err != nil {
			return ApprovalRecord{}, err
		}
		return ApprovalRecord{}, callErr
	}
	if receipt.Scope != b.Scope || receipt.Generation != b.Generation || receipt.ID != id || !validID(receipt.Revision) || !validID(receipt.Choice) || !validID(receipt.ReceiptID) {
		return ApprovalRecord{}, ErrEvidence
	}
	digest, err := approvalDigest(b, id, receipt.Revision, receipt.Choice)
	if err != nil || digest != rec.digest {
		return ApprovalRecord{}, ErrEvidence
	}
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	result, err := a.store.FinishApproval(ctx, b.Scope, id, ApprovalApplied, receipt.ReceiptID)
	if current, e := a.bindings.binding(ctx, target); e != nil || current != b {
		return ApprovalRecord{}, ErrScope
	}
	if err == nil {
		kind = 0
	}
	return result, err
}
