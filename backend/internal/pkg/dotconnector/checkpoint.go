package dotconnector

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

// Ingest advances only by one verified page. The scope lock serializes
// concurrent readers and the cursor and dedup set commit atomically. Exact
// retries of the most recently committed page are no-ops; older or modified
// replays are rejected. The caller must not execute any content as a command;
// consumer delivery/ack is separate from this metadata checkpoint.
func (j *Journal) Ingest(ctx context.Context, b Binding, p FeedPage) (Checkpoint, bool, error) {
	if err := ValidatePage(b, p.After, p); err != nil {
		return Checkpoint{}, false, err
	}
	// Avoid persisting page or raw hash of private message text.
	// Generation is verified above but not part of the digest: a reconnect
	// with an otherwise identical page must not be interpreted as new data.
	raw, err := json.Marshal(struct {
		After, Next string
		Items       []FeedItem
		More        bool
	}{p.After, p.Next, p.Items, p.More})
	if err != nil {
		return Checkpoint{}, false, ErrEvidence
	}
	digest, err := Digest(b.Key[:], append([]byte("dot-feed-checkpoint-v1\x00"), raw...))
	if err != nil {
		return Checkpoint{}, false, err
	}
	var c Checkpoint
	fresh := false
	err = j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		args := b.Scope.args()
		_, err := tx.ExecContext(ctx, "INSERT INTO dot_connector_feed_cursors(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING", args...)
		if err != nil {
			return err
		}
		var prior string
		var recorded []byte
		err = tx.QueryRowContext(ctx, "SELECT cursor_id,item_count,previous_cursor_id,page_digest FROM dot_connector_feed_cursors WHERE "+scopeWhere, args...).Scan(&c.Cursor, &c.Count, &prior, &recorded)
		if err != nil {
			return err
		}
		if len(p.Items) == 0 {
			if p.After != c.Cursor {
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
		_, err = tx.ExecContext(ctx, "UPDATE dot_connector_feed_cursors SET cursor_id=$9,previous_cursor_id=$10,page_digest=$11,item_count=$12,updated_at=NOW() WHERE "+scopeWhere, append(b.Scope.args(), p.Next, p.After, digest[:], c.Count+len(p.Items))...)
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
