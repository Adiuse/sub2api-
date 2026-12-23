package dotconnector

import (
	"context"
	"database/sql"
	"errors"
)

var ErrProbeCooldown = errors.New("dot UI probe cooldown")

// ReserveProbeHold atomically reserves one bounded read-only navigation for
// the currently active native binding. The hold is per account, not per
// connection or Gateway instance. It grants no upstream access on its own.
func ReserveProbeHold(ctx context.Context, db *sql.DB, accountID, adminID int64, agentID, profileID string) error {
	if ctx == nil || db == nil || accountID <= 0 || adminID <= 0 || agentID == "" || profileID == "" {
		return ErrScope
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM chatgpt_browser_agents
 WHERE id=$1 AND account_id=$2 AND created_by_admin_id=$3 AND profile_id=$4
 FOR UPDATE`, agentID, accountID, adminID, profileID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScope
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM chatgpt_browser_agents
 WHERE id=$1 AND status='active' AND identity_confirmed_at IS NOT NULL AND lease_expires_at>clock_timestamp()`, agentID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScope
	}
	if err != nil {
		return err
	}
	var held bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dot_connector_read_holds WHERE account_id=$1 AND not_before>clock_timestamp())`, accountID).Scan(&held)
	if err != nil {
		return err
	}
	if held {
		return ErrReadHeld
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO dot_connector_probe_holds(account_id,not_before)
 VALUES($1,clock_timestamp()+INTERVAL '10 seconds')
 ON CONFLICT(account_id) DO UPDATE SET not_before=clock_timestamp()+INTERVAL '10 seconds'
 WHERE dot_connector_probe_holds.not_before<=clock_timestamp()
 RETURNING 1`, accountID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProbeCooldown
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
