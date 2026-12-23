package dotconnector

import (
	"context"
	"database/sql"
	"errors"
)

func readApproval(ctx context.Context, tx *sql.Tx, s Scope, id string) (ApprovalRecord, error) {
	var r ApprovalRecord
	var digest []byte
	err := tx.QueryRowContext(ctx, `SELECT approval_id,state,COALESCE(receipt_id,''),decision_digest FROM dot_connector_approval_journal WHERE `+scopeWhere+` AND approval_id=$9`, append(s.args(), id)...).Scan(&r.ID, &r.State, &r.ReceiptID, &digest)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if len(digest) != 32 {
		return ApprovalRecord{}, ErrEvidence
	}
	copy(r.digest[:], digest)
	return r, nil
}
func (j *Journal) ReserveApproval(ctx context.Context, s Scope, id string, digest [32]byte) (ApprovalRecord, bool, error) {
	if !validID(id) || digest == [32]byte{} {
		return ApprovalRecord{}, false, ErrConflict
	}
	var result ApprovalRecord
	fresh := false
	err := j.transaction(ctx, s, func(tx *sql.Tx) error {
		prior, e := readApproval(ctx, tx, s, id)
		if e == nil {
			if prior.digest != digest {
				return ErrConflict
			}
			result = prior
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// Stable account/room key deliberately survives deletion of a native agent.
		var one int
		e = tx.QueryRowContext(ctx, `SELECT 1 FROM dot_connector_approval_journal WHERE account_id=$1 AND dot_id=$2 AND room_id=$3 AND approval_id=$4`, s.AccountID, s.DotID, s.RoomID, id).Scan(&one)
		if e == nil {
			return ErrConflict
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO dot_connector_approval_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,approval_id,decision_digest) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, append(s.args(), id, digest[:])...)
		if e != nil {
			return e
		}
		result, e = readApproval(ctx, tx, s, id)
		fresh = e == nil
		return e
	})
	if err != nil {
		return ApprovalRecord{}, false, err
	}
	return result, fresh, nil
}
func (j *Journal) ApprovalStatus(ctx context.Context, s Scope, id string) (ApprovalRecord, error) {
	if !validID(id) {
		return ApprovalRecord{}, ErrConflict
	}
	var result ApprovalRecord
	err := j.transaction(ctx, s, func(tx *sql.Tx) error { var e error; result, e = readApproval(ctx, tx, s, id); return e })
	if err != nil {
		return ApprovalRecord{}, err
	}
	return result, nil
}
func (j *Journal) FinishApproval(ctx context.Context, s Scope, id string, state ApprovalState, receipt string) (ApprovalRecord, error) {
	if !validID(id) || (state != ApprovalApplied && state != ApprovalUnknown) || (state == ApprovalApplied && !validID(receipt)) || (state == ApprovalUnknown && receipt != "") {
		return ApprovalRecord{}, ErrTransition
	}
	var result ApprovalRecord
	err := j.transaction(ctx, s, func(tx *sql.Tx) error {
		prior, e := readApproval(ctx, tx, s, id)
		if e != nil {
			return e
		}
		if prior.State == state && prior.ReceiptID == receipt {
			result = prior
			return nil
		}
		if prior.State != ApprovalIntent && (prior.State != ApprovalUnknown || state != ApprovalApplied) {
			return ErrTransition
		}
		_, e = tx.ExecContext(ctx, `UPDATE dot_connector_approval_journal SET state=$10,receipt_id=NULLIF($11,''),updated_at=NOW() WHERE `+scopeWhere+` AND approval_id=$9`, append(s.args(), id, state, receipt)...)
		if e != nil {
			return e
		}
		result, e = readApproval(ctx, tx, s, id)
		return e
	})
	if err != nil {
		return ApprovalRecord{}, err
	}
	return result, nil
}
