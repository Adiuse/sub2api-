package dotconnector

import (
	"context"
	"crypto/hmac"
	"encoding/json"
)

// PageDelivery identifies an exact normalized page, not an upstream receipt.
// The stable digest permits idempotent delivery after a reconnect; the
// acknowledgement itself must still belong to the current verified generation.
// Neither the key nor the digest is a bearer credential.
type PageDelivery struct {
	Scope                   Scope
	Generation, After, Next string
	Digest                  [32]byte
}

type PageAcknowledgement struct {
	Page PageDelivery
	// Durable is supplied only by the trusted consumer after it has
	// durably accepted all items. Never deserialize this as caller consent.
	Durable bool
}

func (ack PageAcknowledgement) matches(p PageDelivery) bool {
	return ack.Durable && ack.Page.Scope == p.Scope &&
		ack.Page.Generation == p.Generation && ack.Page.After == p.After &&
		ack.Page.Next == p.Next && hmac.Equal(ack.Page.Digest[:], p.Digest[:])
}

func DescribePage(b Binding, p FeedPage) (PageDelivery, error) {
	if err := ValidatePage(b, p.After, p); err != nil {
		return PageDelivery{}, err
	}
	// The page is normalized, scope-bound, and HMAC'd; do not persist
	// plaintext, a raw content hash, or an authentication token.
	raw, err := json.Marshal(struct {
		After, Next string
		Items       []FeedItem
		More        bool
	}{p.After, p.Next, p.Items, p.More})
	if err != nil {
		return PageDelivery{}, ErrEvidence
	}
	digest, err := Digest(b.Key[:], append([]byte("dot-feed-checkpoint-v1\x00"), raw...))
	if err != nil {
		return PageDelivery{}, err
	}
	return PageDelivery{Scope: b.Scope, Generation: b.Generation, After: p.After, Next: p.Next, Digest: digest}, nil
}

// FeedConsumer does not receive the journal key. It is a local trusted
// interface. Implementations must deduplicate
// by delivery digest (and per-item ID) and acknowledge only durable acceptance.
// A local fixture cannot establish an external client or upstream feed.
type FeedConsumer interface {
	Deliver(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error)
}

type FeedCheckpointStore interface {
	PreparePage(context.Context, Binding, FeedPage) (Checkpoint, bool, error)
	AcknowledgePage(context.Context, Binding, FeedPage, PageAcknowledgement) (Checkpoint, bool, error)
}

// DeliverPage performs one bounded delivery and commits only after a correlated
// acknowledgement and fresh binding lookup. It never fetches a page, sends a
// message or switches accounts. Intended for an eventual authorized adapter.
func (c *Coordinator) DeliverPage(ctx context.Context, target Target, p FeedPage, store FeedCheckpointStore, consumer FeedConsumer) (Checkpoint, bool, error) {
	if store == nil || consumer == nil {
		return Checkpoint{}, false, ErrUnavailable
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return Checkpoint{}, false, err
	}
	delivery, err := DescribePage(b, p)
	if err != nil {
		return Checkpoint{}, false, err
	}
	cp, already, err := store.PreparePage(ctx, b, p)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if already {
		if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
			return Checkpoint{}, false, ErrScope
		}
		return cp, false, nil
	}
	if current, err := c.binding(ctx, target); err != nil || current != b {
		return Checkpoint{}, false, ErrScope
	}
	callCtx, cancel := context.WithTimeout(ctx, readTimeout)
	ack, err := consumer.Deliver(callCtx, delivery, p)
	callErr := callCtx.Err()
	cancel()
	if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
		return Checkpoint{}, false, ErrScope
	}
	if err != nil {
		return Checkpoint{}, false, err
	}
	if callErr != nil {
		return Checkpoint{}, false, callErr
	}
	if !ack.matches(delivery) {
		return Checkpoint{}, false, ErrEvidence
	}
	result, fresh, err := store.AcknowledgePage(ctx, b, p, ack)
	if current, bindErr := c.binding(ctx, target); bindErr != nil || current != b {
		return Checkpoint{}, false, ErrScope
	}
	return result, fresh, err
}
