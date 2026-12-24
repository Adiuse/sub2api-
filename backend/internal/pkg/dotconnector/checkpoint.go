package dotconnector

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
)

const maxSeenItems = 10000

var ErrFeedLimit = errors.New("dot connector: checkpoint capacity exhausted; explicit maintenance required")

// Checkpoint is the last contiguous metadata page. It is not a guarantee of
// upstream history completeness unless the authorized adapter proves cursor
// continuity. No plaintext content is persisted.
type Checkpoint struct {
	Cursor string
	Count  int
}

func (j *Journal) Checkpoint(ctx context.Context, b Binding) (Checkpoint, error) {
	if !b.valid() {
		return Checkpoint{}, ErrScope
	}
	var c Checkpoint
	err := j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT cursor_id,item_count FROM dot_connector_feed_cursors WHERE "+scopeWhere, b.Scope.args()...).Scan(&c.Cursor, &c.Count)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return Checkpoint{}, err
	}
	return c, nil
}

// PreparePage freezes one exact verified page before consumer delivery.
// A reconnect can repeat an identical pending page; a changed page, a gap,
// an older item, or a full checkpoint never reaches the consumer. No cursor
// or seen item advances until acknowledgement.
func (j *Journal) PreparePage(ctx context.Context, b Binding, p FeedPage) (Checkpoint, bool, error) {
	delivery, err := DescribePage(b, p)
	if err != nil {
		return Checkpoint{}, false, err
	}
	var c Checkpoint
	already := false
	err = j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		args := b.Scope.args()
		_, err := tx.ExecContext(ctx, "INSERT INTO dot_connector_feed_cursors(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING", args...)
		if err != nil {
			return err
		}
		var prior string
		var recorded, pending []byte
		err = tx.QueryRowContext(ctx, "SELECT cursor_id,item_count,previous_cursor_id,page_digest,pending_page_digest FROM dot_connector_feed_cursors WHERE "+scopeWhere, args...).Scan(&c.Cursor, &c.Count, &prior, &recorded, &pending)
		if err != nil {
			return err
		}
		if len(p.Items) == 0 {
			if p.After != c.Cursor || len(pending) != 0 {
				return ErrGap
			}
			already = true
			return nil
		}
		if p.Next == c.Cursor {
			if p.After == prior && bytes.Equal(recorded, delivery.Digest[:]) {
				already = true
				return nil
			}
			return ErrEvidence
		}
		if p.After != c.Cursor {
			return ErrGap
		}
		if c.Count > maxSeenItems-len(p.Items) {
			return ErrFeedLimit
		}
		if len(pending) != 0 {
			if !bytes.Equal(pending, delivery.Digest[:]) {
				return ErrEvidence
			}
			return nil
		}
		for _, item := range p.Items {
			var one int
			err = tx.QueryRowContext(ctx, "SELECT 1 FROM dot_connector_feed_seen WHERE "+scopeWhere+" AND item_id=$9", append(b.Scope.args(), item.ID)...).Scan(&one)
			if err == nil {
				return ErrGap
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE dot_connector_feed_cursors SET pending_page_digest=$9,updated_at=NOW() WHERE "+scopeWhere, append(b.Scope.args(), delivery.Digest[:])...)
		return err
	})
	if err != nil {
		return Checkpoint{}, false, err
	}
	return c, already, nil
}

// AcknowledgePage advances only after the trusted consumer acknowledges the
// exact verified page. A lost acknowledgment leaves the old cursor available
// for retrieval again. A repeated delivery must be idempotent at the consumer;
// the checkpoint never claims exactly-once external delivery.
func (j *Journal) AcknowledgePage(ctx context.Context, b Binding, p FeedPage, ack PageAcknowledgement) (Checkpoint, bool, error) {
	delivery, err := DescribePage(b, p)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if !ack.matches(delivery) {
		return Checkpoint{}, false, ErrEvidence
	}
	digest := delivery.Digest
	var c Checkpoint
	fresh := false
	err = j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		args := b.Scope.args()
		_, err := tx.ExecContext(ctx, "INSERT INTO dot_connector_feed_cursors(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING", args...)
		if err != nil {
			return err
		}
		var prior string
		var recorded, pending []byte
		err = tx.QueryRowContext(ctx, "SELECT cursor_id,item_count,previous_cursor_id,page_digest,pending_page_digest FROM dot_connector_feed_cursors WHERE "+scopeWhere, args...).Scan(&c.Cursor, &c.Count, &prior, &recorded, &pending)
		if err != nil {
			return err
		}
		if len(p.Items) == 0 {
			if p.After != c.Cursor || len(pending) != 0 {
				return ErrGap
			}
			return nil
		}
		if p.Next == c.Cursor {
			if p.After == prior && bytes.Equal(recorded, digest[:]) {
				return nil
			}
			return ErrEvidence
		}
		if p.After != c.Cursor {
			return ErrGap
		}
		if !bytes.Equal(pending, digest[:]) {
			return ErrEvidence
		}
		if c.Count > maxSeenItems-len(p.Items) {
			return ErrFeedLimit
		}
		for _, item := range p.Items {
			res, err := tx.ExecContext(ctx, "INSERT INTO dot_connector_feed_seen(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,item_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING", append(b.Scope.args(), item.ID)...)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrGap
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE dot_connector_feed_cursors SET cursor_id=$9,previous_cursor_id=$10,page_digest=$11,item_count=$12,pending_page_digest=NULL,updated_at=NOW() WHERE "+scopeWhere, append(b.Scope.args(), p.Next, p.After, digest[:], c.Count+len(p.Items))...)
		if err != nil {
			return err
		}
		c.Cursor, c.Count, fresh = p.Next, c.Count+len(p.Items), true
		return nil
	})
	if err != nil {
		return Checkpoint{}, false, err
	}
	return c, fresh, nil
}
