package dotconnector

import (
	"context"
	"errors"
	"testing"
	"time"
)

type feedReaderFunc func(context.Context, Scope, string, string) (FeedPage, error)

func (f feedReaderFunc) ReadPage(ctx context.Context, s Scope, g, after string) (FeedPage, error) {
	return f(ctx, s, g, after)
}

type recoveryTestStore struct {
	fakeDeliveryStore
	held     bool
	finishes []ReadFailure
}

func (s *recoveryTestStore) Checkpoint(context.Context, Binding) (Checkpoint, error) {
	return s.cp, nil
}
func (s *recoveryTestStore) AcquireRead(_ context.Context, b Binding) (ReadPermit, error) {
	if s.held {
		return ReadPermit{}, ErrReadHeld
	}
	s.held = true
	return ReadPermit{Scope: b.Scope, Generation: b.Generation, ID: "synthetic"}, nil
}
func (s *recoveryTestStore) CheckReadPermit(context.Context, Binding, ReadPermit, time.Duration) error {
	return nil
}
func (s *recoveryTestStore) FinishRead(_ context.Context, _ Binding, _ ReadPermit, kind ReadFailure, _ time.Duration) error {
	s.finishes = append(s.finishes, kind)
	s.held = kind != 0
	return nil
}
func TestRecoverFeedRejectsGapCrossScopeAndUncorrelatedPage(t *testing.T) {
	b := fixtureBinding()
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	for _, tc := range []struct {
		name     string
		makePage func() FeedPage
		want     error
	}{
		{"gap", func() FeedPage { p := testPage(b, "", false, FeedItem{ID: "m", Role: Dot}); p.Gap = true; return p }, ErrGap},
		{"wrong cursor", func() FeedPage { return testPage(b, "other", false, FeedItem{ID: "m", Role: Dot}) }, ErrEvidence},
		{"wrong scope", func() FeedPage {
			p := testPage(b, "", false, FeedItem{ID: "m", Role: Dot})
			p.Scope.RoomID = "other"
			return p
		}, ErrEvidence},
		{"wrong generation", func() FeedPage {
			p := testPage(b, "", false, FeedItem{ID: "m", Role: Dot})
			p.Generation = "old"
			return p
		}, ErrEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &recoveryTestStore{}
			deliveries := 0
			reader := feedReaderFunc(func(context.Context, Scope, string, string) (FeedPage, error) { return tc.makePage(), nil })
			consumer := consumerFunc(func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
				deliveries++
				return PageAcknowledgement{}, nil
			})
			_, err := c.RecoverFeed(t.Context(), fixtureTarget(b), 3, store, reader, consumer)
			if !errors.Is(err, tc.want) || deliveries != 0 || store.commits != 0 || len(store.finishes) != 1 || store.finishes[0] != Incompatible {
				t.Fatal(err, deliveries, store.finishes)
			}
		})
	}
}
func TestRecoverFeedRateLimitDoesNotRetryOrSwapAccount(t *testing.T) {
	b := fixtureBinding()
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	store := &recoveryTestStore{}
	reads := 0
	reader := feedReaderFunc(func(context.Context, Scope, string, string) (FeedPage, error) {
		reads++
		return FeedPage{}, &ReadObservationError{Kind: RateLimited, RetryAfter: time.Hour}
	})
	consumer := consumerFunc(func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
		t.Fatal("unexpected delivery")
		return PageAcknowledgement{}, nil
	})
	if _, err := c.RecoverFeed(t.Context(), fixtureTarget(b), 5, store, reader, consumer); err == nil {
		t.Fatal("missing limit")
	}
	if _, err := c.RecoverFeed(t.Context(), fixtureTarget(b), 5, store, reader, consumer); !errors.Is(err, ErrReadHeld) {
		t.Fatal(err)
	}
	if reads != 1 || store.commits != 0 || len(store.finishes) != 1 || store.finishes[0] != RateLimited {
		t.Fatal(reads, store.finishes)
	}
}

func TestFeedSignalOnlyTriggersSameScopeRecovery(t *testing.T) {
	b := fixtureBinding()
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	store := &recoveryTestStore{}
	reads := 0
	reader := feedReaderFunc(func(_ context.Context, s Scope, g, after string) (FeedPage, error) {
		reads++
		return testPage(b, "", false), nil
	})
	consumer := consumerFunc(func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
		return PageAcknowledgement{}, nil
	})
	signal := FeedSignal{Scope: b.Scope, Generation: b.Generation, Kind: "feed_changed"}
	wrong := signal
	wrong.Scope.RoomID = "other"
	if _, err := c.HandleFeedSignal(t.Context(), fixtureTarget(b), wrong, 1, store, reader, consumer); !errors.Is(err, ErrEvidence) || reads != 0 {
		t.Fatal(err, reads)
	}
	wrong = signal
	wrong.Kind = "send_command"
	if _, err := c.HandleFeedSignal(t.Context(), fixtureTarget(b), wrong, 1, store, reader, consumer); !errors.Is(err, ErrEvidence) || reads != 0 {
		t.Fatal(err, reads)
	}
}

type changingResolver struct {
	first, after Binding
	calls        int
}

func (r *changingResolver) Resolve(context.Context, Target) (Binding, error) {
	r.calls++
	if r.calls == 1 {
		return r.first, nil
	}
	return r.after, nil
}
func TestFeedSignalCannotBeReboundBeforeRecovery(t *testing.T) {
	b := fixtureBinding()
	changed := b
	changed.Generation = "new"
	c, _ := NewCoordinator(&changingResolver{first: b, after: changed}, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	r := feedReaderFunc(func(context.Context, Scope, string, string) (FeedPage, error) {
		t.Fatal("stale signal caused a read")
		return FeedPage{}, nil
	})
	s := &recoveryTestStore{}
	consumer := consumerFunc(func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
		t.Fatal("stale signal delivered")
		return PageAcknowledgement{}, nil
	})
	if _, err := c.HandleFeedSignal(t.Context(), fixtureTarget(b), FeedSignal{Scope: b.Scope, Generation: b.Generation, Kind: "connection_restored"}, 1, s, r, consumer); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
}
