package dotconnector

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

var ErrReadHeld = errors.New("dot connector: account read hold")

// AcquireRead serializes bounded reads across processes, rooms, and re-pairing.
// The 45 second reservation covers one read + consumer ack. A crash leaves a
// finite hold and never turns pending consumption into an acknowledged cursor.
func (j *Journal) AcquireRead(ctx context.Context, b Binding) (ReadPermit, error) {
	if !b.valid() {
		return ReadPermit{}, ErrScope
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ReadPermit{}, err
	}
	id := hex.EncodeToString(random[:])
	err := j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		var one int
		if e := tx.QueryRowContext(ctx, `INSERT INTO dot_connector_read_holds(account_id,lease_id,not_before)
 VALUES($1,$2,clock_timestamp()+INTERVAL '45 seconds')
 ON CONFLICT(account_id) DO UPDATE SET lease_id=$2,not_before=clock_timestamp()+INTERVAL '45 seconds'
 WHERE dot_connector_read_holds.not_before<=clock_timestamp()
 RETURNING 1`, b.Scope.AccountID, id).Scan(&one); errors.Is(e, sql.ErrNoRows) {
			return ErrReadHeld
		} else {
			return e
		}
	})
	if err != nil {
		return ReadPermit{}, err
	}
	return ReadPermit{Scope: b.Scope, Generation: b.Generation, ID: id}, nil
}

// A reservation can expire while a caller is stalled before network I/O.
// Recheck the exact lease token and enough remaining time, never start a
// new bounded operation using an expired or replaced reservation.
func (j *Journal) CheckReadPermit(ctx context.Context, b Binding, p ReadPermit, minimum time.Duration) error {
	if !b.valid() || p.Scope != b.Scope || p.Generation != b.Generation || len(p.ID) != 32 || minimum < 0 || minimum > 40*time.Second {
		return ErrScope
	}
	return j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		var one int
		ms := minimum.Milliseconds()
		if minimum%time.Millisecond != 0 {
			ms++
		}
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM dot_connector_read_holds WHERE account_id=$1 AND lease_id=$2 AND not_before>clock_timestamp()+($3::bigint*INTERVAL '1 millisecond')`, p.Scope.AccountID, p.ID, ms).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrReadHeld
		}
		return err
	})
}

// FinishRead does not shorten a recorded hold, and cannot finish another
// caller's reservation. Permanent/schema/interaction failures stop the
// current operation, retaining the reservation until it expires. A later
// explicit invocation must pass the native binding/account gate again.
func (j *Journal) FinishRead(ctx context.Context, b Binding, p ReadPermit, kind ReadFailure, retryAfter time.Duration) error {
	if !b.valid() || p.Scope != b.Scope || p.Generation != b.Generation || !validID(p.ID) || len(p.ID) != 32 || retryAfter < 0 || kind > Incompatible {
		return ErrScope
	}
	return j.transaction(ctx, b.Scope, func(tx *sql.Tx) error {
		var attempts int
		err := tx.QueryRowContext(ctx, `SELECT failures FROM dot_connector_read_holds WHERE account_id=$1 AND lease_id=$2`, p.Scope.AccountID, p.ID).Scan(&attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if kind == 0 {
			_, err = tx.ExecContext(ctx, `UPDATE dot_connector_read_holds SET failures=0,lease_id=NULL,not_before=clock_timestamp() WHERE account_id=$1 AND lease_id=$2`, p.Scope.AccountID, p.ID)
			return err
		}
		if kind == Temporary || kind == RateLimited {
			attempts = min(attempts+1, 5)
			delay, ok := ReadRetryDelay(kind, attempts, retryAfter, time.Duration(1<<63-1))
			if !ok {
				delay = max(retryAfter, 5*time.Minute)
			}
			// Round upwards to milliseconds; never shorten upstream Retry-After.
			ms := delay.Milliseconds()
			if delay%time.Millisecond != 0 {
				ms++
			}
			_, err = tx.ExecContext(ctx, `UPDATE dot_connector_read_holds SET failures=$3,lease_id=NULL,not_before=GREATEST(not_before,clock_timestamp()+($4::bigint*INTERVAL '1 millisecond')) WHERE account_id=$1 AND lease_id=$2`, p.Scope.AccountID, p.ID, attempts, ms)
			return err
		}
		// No automatic retry for unauthorized, interaction or incompatible.
		ms := retryAfter.Milliseconds()
		if retryAfter%time.Millisecond != 0 {
			ms++
		}
		_, err = tx.ExecContext(ctx, `UPDATE dot_connector_read_holds SET lease_id=NULL,not_before=GREATEST(not_before,clock_timestamp()+($3::bigint*INTERVAL '1 millisecond')) WHERE account_id=$1 AND lease_id=$2`, p.Scope.AccountID, p.ID, ms)
		return err
	})
}
