package dotconnector

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type approvalTransportFixture struct {
	request  ApprovalRequest
	observed atomic.Int32
	applies  atomic.Int32
	apply    func(ApprovalRequest, OwnerDecision) (ApprovalReceipt, error)
	observe  func() ApprovalRequest
}

func (t *approvalTransportFixture) ObserveApproval(context.Context, Scope, string, string) (ApprovalRequest, error) {
	t.observed.Add(1)
	if t.observe != nil {
		return t.observe(), nil
	}
	return t.request, nil
}
func (t *approvalTransportFixture) ApplyApproval(_ context.Context, r ApprovalRequest, d OwnerDecision) (ApprovalReceipt, error) {
	t.applies.Add(1)
	return t.apply(r, d)
}

type authorizerFunc func(context.Context, ApprovalRequest, string) (OwnerDecision, error)

func (f authorizerFunc) AuthorizeDecision(ctx context.Context, r ApprovalRequest, choice string) (OwnerDecision, error) {
	return f(ctx, r, choice)
}
func fixtureApproval(b Binding, id string) ApprovalRequest {
	return ApprovalRequest{Scope: b.Scope, Generation: b.Generation, ID: id, Revision: "rev-1", Options: []string{"yes", "no"}, ExpiresAt: time.Now().Add(time.Hour)}
}
func fixtureDecision(_ context.Context, r ApprovalRequest, choice string) (OwnerDecision, error) {
	return OwnerDecision{Scope: r.Scope, AdminID: r.Scope.AdminID, Generation: r.Generation, ID: r.ID, Revision: r.Revision, Choice: choice, ExpiresAt: r.ExpiresAt.Add(-time.Minute), Explicit: true}, nil
}
func fixtureApply(r ApprovalRequest, d OwnerDecision) (ApprovalReceipt, error) {
	return ApprovalReceipt{Scope: r.Scope, Generation: r.Generation, ID: r.ID, Revision: r.Revision, Choice: d.Choice, ReceiptID: "receipt-" + r.ID}, nil
}

type approvalOutcomeFunc func(context.Context, Scope, string, string) (ApprovalReceipt, error)

func (f approvalOutcomeFunc) AppliedDecision(ctx context.Context, s Scope, g, id string) (ApprovalReceipt, error) {
	return f(ctx, s, g, id)
}

func TestApprovalValidationRejectsForgedOrExpiredDecision(t *testing.T) {
	b := fixtureBinding()
	r := fixtureApproval(b, "approval")
	d, _ := fixtureDecision(t.Context(), r, "yes")
	if !validApproval(b, r, r.ID, r.Revision, "yes", time.Now()) || !matchesOwner(b, r, "yes", d, time.Now()) {
		t.Fatal("valid decision rejected")
	}
	for _, change := range []func(*OwnerDecision){
		func(x *OwnerDecision) { x.Explicit = false }, func(x *OwnerDecision) { x.AdminID++ }, func(x *OwnerDecision) { x.Scope.RoomID = "other" },
		func(x *OwnerDecision) { x.Generation = "old" }, func(x *OwnerDecision) { x.Revision = "changed" }, func(x *OwnerDecision) { x.Choice = "no" },
		func(x *OwnerDecision) { x.ExpiresAt = time.Now().Add(-time.Second) }, func(x *OwnerDecision) { x.ExpiresAt = r.ExpiresAt.Add(time.Second) },
	} {
		bad := d
		change(&bad)
		if matchesOwner(b, r, "yes", bad, time.Now()) {
			t.Fatal("forged decision admitted")
		}
	}
	changed := r
	changed.Options = []string{"yes", "yes"}
	if validApproval(b, changed, r.ID, r.Revision, "yes", time.Now()) || sameApproval(r, changed) {
		t.Fatal("duplicate/changed options admitted")
	}
	if validApproval(b, r, r.ID, r.Revision, "other", time.Now()) {
		t.Fatal("unknown choice")
	}
}
