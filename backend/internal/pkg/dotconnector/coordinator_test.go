package dotconnector

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testResolver struct {
	binding Binding
	deny    bool
}

func (r *testResolver) Resolve(context.Context, Target) (Binding, error) {
	if r.deny {
		return Binding{}, ErrScope
	}
	return r.binding, nil
}

type testTransport struct {
	sends atomic.Int32
	send  func(Binding, string) (SendReceipt, error)
	read  func(Binding, Record) (Snapshot, error)
}

func (t *testTransport) Send(_ context.Context, b Binding, id, text string) (SendReceipt, error) {
	t.sends.Add(1)
	return t.send(b, id)
}
func (t *testTransport) Observe(_ context.Context, b Binding, r Record) (Snapshot, error) {
	return t.read(b, r)
}

type memoryLedger struct {
	mu sync.Mutex
	r  map[string]Record
}

// Synthetic-only admission. The PostgreSQL integration exercises the real
// account-wide lease/hold, including restart and different rooms.
func (m *memoryLedger) AcquireRead(_ context.Context, b Binding) (ReadPermit, error) {
	return ReadPermit{Scope: b.Scope, Generation: b.Generation, ID: "fixture"}, nil
}
func (m *memoryLedger) CheckReadPermit(context.Context, Binding, ReadPermit, time.Duration) error {
	return nil
}
func (m *memoryLedger) FinishRead(context.Context, Binding, ReadPermit, ReadFailure, time.Duration) error {
	return nil
}

func (m *memoryLedger) Reserve(_ context.Context, s Scope, id string, d [32]byte) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.r[id]; ok {
		if r.digest != d {
			return Record{}, false, ErrConflict
		}
		return r, false, nil
	}
	r := Record{RequestID: id, State: Intent, digest: d}
	m.r[id] = r
	return r, true, nil
}
func (m *memoryLedger) Get(_ context.Context, s Scope, id string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.r[id]
	if !ok {
		return Record{}, sql.ErrNoRows
	}
	return r, nil
}
func (m *memoryLedger) Observe(_ context.Context, s Scope, id string, o Observation) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.r[id]
	if !ok {
		return Record{}, sql.ErrNoRows
	}
	updated, err := next(r, o)
	if err == nil {
		m.r[id] = updated
	}
	return updated, err
}
func fixtureBinding() Binding {
	return Binding{Scope: testScope(), Generation: "generation1", Key: [32]byte{1}}
}
func fixtureTarget(b Binding) Target { return Target{b.Scope.AccountID, b.Scope.DotID, b.Scope.RoomID} }
func TestCoordinatorRecoveryAndLateTask(t *testing.T) {
	ctx := context.Background()
	b := fixtureBinding()
	r := &testResolver{binding: b}
	target := fixtureTarget(b)
	l := &memoryLedger{r: map[string]Record{}}
	tr := &testTransport{send: func(Binding, string) (SendReceipt, error) { return SendReceipt{}, context.DeadlineExceeded }}
	c, err := NewCoordinator(r, l, tr)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Submit(ctx, target, "request", "synthetic")
	if !errors.Is(err, ErrUncertain) || got.State != Unknown {
		t.Fatalf("%+v %v", got, err)
	}
	// No dispatch after restart, even if request didn't receive its ack.
	c, _ = NewCoordinator(r, l, tr)
	got, err = c.Submit(ctx, target, "request", "synthetic")
	if !errors.Is(err, ErrUncertain) || got.State != Unknown || tr.sends.Load() != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	_, err = c.Submit(ctx, target, "request", "changed")
	if !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	snapshot := Snapshot{Scope: b.Scope, Generation: b.Generation, RequestID: "request", State: Completed, MessageID: "message", EvidenceRef: "evidence"}
	tr.read = func(Binding, Record) (Snapshot, error) { return snapshot, nil }
	if _, err = c.Refresh(ctx, target, "request"); !errors.Is(err, ErrEvidence) {
		t.Fatal("completion without acceptance", err)
	}
	snapshot.State = Accepted
	snapshot.EvidenceRef = ""
	got, err = c.Refresh(ctx, target, "request")
	if err != nil || got.State != Accepted {
		t.Fatalf("%+v %v", got, err)
	}
	snapshot.TaskID = "task"
	got, err = c.Refresh(ctx, target, "request")
	if err != nil || got.TaskID != "task" {
		t.Fatalf("%+v %v", got, err)
	}
	snapshot.TaskID = "wrong-task"
	snapshot.State = Completed
	snapshot.EvidenceRef = "result"
	if _, err = c.Refresh(ctx, target, "request"); !errors.Is(err, ErrEvidence) {
		t.Fatal(err)
	}
	snapshot.TaskID = "task"
	snapshot.Generation = "wrong-generation"
	if _, err = c.Refresh(ctx, target, "request"); !errors.Is(err, ErrEvidence) {
		t.Fatal(err)
	}
	snapshot.Generation = b.Generation
	got, err = c.Refresh(ctx, target, "request")
	if err != nil || got.State != Completed || got.EvidenceRef != "result" {
		t.Fatalf("%+v %v", got, err)
	}
	if tr.sends.Load() != 1 {
		t.Fatal("resent")
	}
	r.deny = true
	if _, err = c.Status(ctx, target, "request"); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
}

func TestCoordinatorConcurrencyAndBinding(t *testing.T) {
	ctx := context.Background()
	b := fixtureBinding()
	r := &testResolver{binding: b}
	target := fixtureTarget(b)
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
	}}
	c, _ := NewCoordinator(r, &memoryLedger{r: map[string]Record{}}, tr)
	var wg sync.WaitGroup
	errs := make(chan error, 24)
	for range 24 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := c.Submit(ctx, target, "request", "synthetic"); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, ErrUncertain) {
			t.Fatal(err)
		}
	}
	if tr.sends.Load() != 1 {
		t.Fatalf("%d sends", tr.sends.Load())
	}
	other := target
	other.AccountID++
	if _, err := c.Submit(ctx, other, "another", "synthetic"); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
	other = target
	other.RoomID = "other"
	if _, err := c.Status(ctx, other, "request"); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
	if _, err := NewCoordinator(r, nil, tr); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCoordinatorForgedReceipt(t *testing.T) {
	b := fixtureBinding()
	r := &testResolver{binding: b}
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		scope := b.Scope
		scope.RoomID = "other"
		return SendReceipt{Scope: scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
	}}
	c, _ := NewCoordinator(r, &memoryLedger{r: map[string]Record{}}, tr)
	got, err := c.Submit(context.Background(), fixtureTarget(b), "request", "synthetic")
	if !errors.Is(err, ErrUncertain) || got.State != Unknown {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCoordinatorUnknownAfterRevocation(t *testing.T) {
	b := fixtureBinding()
	resolver := &testResolver{binding: b}
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
	}}
	c, _ := NewCoordinator(resolver, &memoryLedger{r: map[string]Record{}}, tr)
	if _, err := c.Submit(t.Context(), fixtureTarget(b), "request", "synthetic"); err != nil {
		t.Fatal(err)
	}
	tr.read = func(b Binding, r Record) (Snapshot, error) {
		resolver.deny = true
		return Snapshot{Scope: b.Scope, Generation: b.Generation, RequestID: r.RequestID, State: Unknown}, nil
	}
	if rec, err := c.Refresh(t.Context(), fixtureTarget(b), "request"); !errors.Is(err, ErrScope) || rec.RequestID != "" {
		t.Fatalf("stale observation returned: %+v %v", rec, err)
	}
}

// A revocation racing between the final resolver check and ledger commit
// must not expose accepted/terminal metadata through the old binding.
type revokeOnObserveLedger struct {
	Ledger
	resolve *testResolver
}

func (l *revokeOnObserveLedger) Observe(ctx context.Context, s Scope, id string, obs Observation) (Record, error) {
	result, err := l.Ledger.Observe(ctx, s, id, obs)
	l.resolve.deny = true
	return result, err
}
func TestCoordinatorRevocationAtCommit(t *testing.T) {
	b := fixtureBinding()
	r := &testResolver{binding: b}
	memory := &memoryLedger{r: map[string]Record{}}
	tr := &testTransport{
		send: func(b Binding, id string) (SendReceipt, error) {
			return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
		},
		read: func(b Binding, rec Record) (Snapshot, error) {
			return Snapshot{Scope: b.Scope, Generation: b.Generation, RequestID: rec.RequestID, MessageID: rec.MessageID, State: Completed, EvidenceRef: "result"}, nil
		},
	}
	c, _ := NewCoordinator(r, &revokeOnObserveLedger{Ledger: memory, resolve: r}, tr)
	got, err := c.Submit(context.Background(), fixtureTarget(b), "request", "synthetic")
	if !errors.Is(err, ErrUncertain) || got.State != Unknown || got.MessageID != "" || tr.sends.Load() != 1 {
		t.Fatal(got, err)
	}
	r.deny = false
	got, err = c.Submit(context.Background(), fixtureTarget(b), "request", "synthetic")
	if err != nil || got.State != Accepted || tr.sends.Load() != 1 {
		t.Fatal(got, err)
	}
	got, err = c.Refresh(context.Background(), fixtureTarget(b), "request")
	if !errors.Is(err, ErrScope) || got.MessageID != "" || got.EvidenceRef != "" {
		t.Fatal(got, err)
	}
}

// Test-only override of the local store's operation admission, to ensure the
// coordinator does not dispatch a new message when a durable hold rejects it.
type heldLedger struct{ Ledger }

func (h heldLedger) AcquireRead(context.Context, Binding) (ReadPermit, error) {
	return ReadPermit{}, ErrReadHeld
}
func TestCoordinatorAccountHoldPreventsDispatch(t *testing.T) {
	b := fixtureBinding()
	l := heldLedger{Ledger: &memoryLedger{r: map[string]Record{}}}
	tr := &testTransport{}
	c, _ := NewCoordinator(&testResolver{binding: b}, l, tr)
	r, err := c.Submit(t.Context(), fixtureTarget(b), "held", "synthetic")
	if !errors.Is(err, ErrReadHeld) || r.State != Rejected || tr.sends.Load() != 0 {
		t.Fatal(r, err, tr.sends.Load())
	}
	got, err := c.Status(t.Context(), fixtureTarget(b), "held")
	if err != nil || got.State != Rejected {
		t.Fatal(got, err)
	}
}

type finishFailureLedger struct{ Ledger }

func (f finishFailureLedger) FinishRead(context.Context, Binding, ReadPermit, ReadFailure, time.Duration) error {
	return errors.New("synthetic hold write failure")
}
func TestCoordinatorDoesNotClaimSuccessIfAdmissionPersistenceFails(t *testing.T) {
	b := fixtureBinding()
	l := finishFailureLedger{Ledger: &memoryLedger{r: map[string]Record{}}}
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
	}}
	c, _ := NewCoordinator(&testResolver{binding: b}, l, tr)
	got, err := c.Submit(t.Context(), fixtureTarget(b), "request", "synthetic")
	if !errors.Is(err, ErrUncertain) || got.State != Unknown || got.MessageID != "" || tr.sends.Load() != 1 {
		t.Fatal(got, err)
	}
	got, err = c.Status(t.Context(), fixtureTarget(b), "request")
	if err != nil || got.State != Accepted || got.MessageID != "m" {
		t.Fatal("durable receipt lost", got, err)
	}
}
