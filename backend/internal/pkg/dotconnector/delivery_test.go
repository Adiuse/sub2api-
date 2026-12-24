package dotconnector

import (
	"context"
	"errors"
	"testing"
)

type fakeDeliveryStore struct {
	cp       Checkpoint
	prepared bool
	commits  int
}

func (s *fakeDeliveryStore) PreparePage(_ context.Context, b Binding, p FeedPage) (Checkpoint, bool, error) {
	if p.After != s.cp.Cursor {
		return Checkpoint{}, false, ErrGap
	}
	s.prepared = true
	return s.cp, false, nil
}
func (s *fakeDeliveryStore) AcknowledgePage(_ context.Context, b Binding, p FeedPage, ack PageAcknowledgement) (Checkpoint, bool, error) {
	d, err := DescribePage(b, p)
	if err != nil || !s.prepared || !ack.matches(d) {
		return Checkpoint{}, false, ErrEvidence
	}
	s.commits++
	s.cp = Checkpoint{Cursor: p.Next, Count: len(p.Items)}
	return s.cp, true, nil
}

type consumerFunc func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error)

func (f consumerFunc) Deliver(ctx context.Context, d PageDelivery, p FeedPage) (PageAcknowledgement, error) {
	return f(ctx, d, p)
}

func TestDeliveryOnlyAfterDurableCorrelatedAck(t *testing.T) {
	b := fixtureBinding()
	resolve := &testResolver{binding: b}
	c, _ := NewCoordinator(resolve, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	p := testPage(b, "", false, FeedItem{ID: "m", Role: Dot, Text: "synthetic"})
	target := fixtureTarget(b)
	for _, tc := range []struct {
		name string
		fn   consumerFunc
		want error
	}{
		{"lost ack", func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
			return PageAcknowledgement{}, context.DeadlineExceeded
		}, context.DeadlineExceeded},
		{"not durable", func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
			return PageAcknowledgement{Page: d}, nil
		}, ErrEvidence},
		{"wrong generation", func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
			d.Generation = "stale"
			return PageAcknowledgement{Page: d, Durable: true}, nil
		}, ErrEvidence},
		{"wrong scope", func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
			d.Scope.RoomID = "other"
			return PageAcknowledgement{Page: d, Durable: true}, nil
		}, ErrEvidence},
		{"wrong digest", func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
			d.Digest[0] ^= 1
			return PageAcknowledgement{Page: d, Durable: true}, nil
		}, ErrEvidence},
		{"revoke before commit", func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
			resolve.deny = true
			return PageAcknowledgement{Page: d, Durable: true}, nil
		}, ErrScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolve.deny = false
			store := &fakeDeliveryStore{}
			if _, _, err := c.DeliverPage(context.Background(), target, p, store, tc.fn); !errors.Is(err, tc.want) || store.commits != 0 {
				t.Fatalf("err=%v commits=%d", err, store.commits)
			}
		})
	}
	resolve.deny = false
	store := &fakeDeliveryStore{}
	good := consumerFunc(func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
		return PageAcknowledgement{Page: d, Durable: true}, nil
	})
	if cp, fresh, err := c.DeliverPage(context.Background(), target, p, store, good); err != nil || !fresh || store.commits != 1 || cp.Cursor != "m" {
		t.Fatal(cp, fresh, err)
	}
}

func TestDeliveryCanceledCallerDoesNotAcknowledge(t *testing.T) {
	b := fixtureBinding()
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	p := testPage(b, "", false, FeedItem{ID: "m", Role: Dot, Text: "synthetic"})
	ctx, cancel := context.WithCancel(t.Context())
	store := &fakeDeliveryStore{}
	consumer := consumerFunc(func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
		cancel()
		return PageAcknowledgement{Page: d, Durable: true}, nil
	})
	if _, _, err := c.DeliverPage(ctx, fixtureTarget(b), p, store, consumer); err == nil || store.commits != 0 {
		t.Fatal(err, store.commits)
	}
}
