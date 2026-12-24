// Package dotconnector contains local orchestration state only. It has no
// concrete upstream transport, credentials, background worker, or mounted public route.
package dotconnector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dotidentity"
)

var (
	ErrScope      = errors.New("dot journal: unverified or inactive binding")
	ErrConflict   = errors.New("dot journal: request conflict")
	ErrBusy       = errors.New("dot journal: unresolved request in the room")
	ErrTransition = errors.New("dot journal: invalid state transition")
)

// Scope must be populated by a trusted server-side identity verifier, never
// copied from OpenCode or a request body. The journal additionally checks the
// persisted Browser Agent binding under a transaction lock. Verification of
// DotID/RoomID by an authorized transport is a separate required gate.
type Scope struct {
	AgentID            string
	AccountID, AdminID int64
	ProfileID          string
	IdentityHash       [32]byte
	IdentityKeyVersion string
	DotID, RoomID      string
}

type State string

const (
	Intent    State = "intent"
	Unknown   State = "unknown"
	Rejected  State = "rejected"
	Accepted  State = "accepted"
	Completed State = "completed"
	Failed    State = "failed"
)

type Record struct {
	RequestID                      string
	State                          State
	MessageID, TaskID, EvidenceRef string
	CreatedAt, UpdatedAt           time.Time
	digest                         [32]byte
}

// Observation is supplied only by the trusted transport after confirmation of
// the same account, room, message, and (where applicable) task. A timeout,
// text stability, or a locally generated receipt is not a completion signal.
type Observation struct {
	State                          State
	MessageID, TaskID, EvidenceRef string
}

type Journal struct{ db *sql.DB }

func NewJournal(db *sql.DB) *Journal { return &Journal{db: db} }

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)
var profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
var agentPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func validID(s string) bool { return idPattern.MatchString(s) }
func (s Scope) valid() bool {
	return s.AccountID > 0 && s.AdminID > 0 && agentPattern.MatchString(s.AgentID) && profilePattern.MatchString(s.ProfileID) && s.IdentityHash != [32]byte{} && profilePattern.MatchString(s.IdentityKeyVersion) && dotidentity.Valid(s.DotID) && validID(s.RoomID)
}
func (s Scope) args() []any {
	return []any{s.AgentID, s.AccountID, s.AdminID, s.ProfileID, s.IdentityHash[:], s.IdentityKeyVersion, s.DotID, s.RoomID}
}

const scopeWhere = `agent_id=$1 AND account_id=$2 AND admin_id=$3 AND profile_id=$4 AND identity_hash=$5 AND identity_key_version=$6 AND dot_id=$7 AND room_id=$8`

func (j *Journal) transaction(ctx context.Context, s Scope, fn func(*sql.Tx) error) error {
	if ctx == nil || j == nil || j.db == nil || !s.valid() {
		return ErrScope
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize operations and recheck the native binding. No alternative
	// account, OAuth, or GPT path. Do not select any account secrets.
	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM chatgpt_browser_agents
 WHERE id=$1 AND account_id=$2 AND created_by_admin_id=$3 AND profile_id=$4
 AND chatgpt_user_id_hash=$5 AND identity_key_version=$6 FOR UPDATE`, s.args()[:6]...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScope
	}
	if err != nil {
		return err
	}
	// A transaction's NOW() is its start time, so recheck the lease using
	// actual wall-clock time after acquiring the binding lock.
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM chatgpt_browser_agents WHERE id=$1 AND status='active' AND identity_confirmed_at IS NOT NULL AND lease_expires_at>clock_timestamp()`, s.AgentID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScope
	}
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func read(ctx context.Context, tx *sql.Tx, s Scope, requestID string) (Record, error) {
	var r Record
	var digest []byte
	err := tx.QueryRowContext(ctx, `SELECT request_id,state,payload_digest,COALESCE(message_id,''),COALESCE(task_id,''),COALESCE(evidence_ref,''),created_at,updated_at FROM dot_connector_journal WHERE `+scopeWhere+` AND request_id=$9`, append(s.args(), requestID)...).Scan(&r.RequestID, &r.State, &digest, &r.MessageID, &r.TaskID, &r.EvidenceRef, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return Record{}, err
	}
	if len(digest) != len(r.digest) {
		return Record{}, ErrConflict
	}
	copy(r.digest[:], digest)
	return r, nil
}

// Reserve records the intent BEFORE any external action. A repeated request
// returns its existing record with fresh=false, even if it is still intent.
// A crash or uncertain commit never grants permission to resend blindly.
// This is an orchestration primitive, not permission to send to an upstream.
func (j *Journal) Reserve(ctx context.Context, s Scope, requestID string, payloadDigest [32]byte) (Record, bool, error) {
	if !validID(requestID) || payloadDigest == [32]byte{} {
		return Record{}, false, ErrConflict
	}
	var out Record
	fresh := false
	err := j.transaction(ctx, s, func(tx *sql.Tx) error {
		existing, err := read(ctx, tx, s, requestID)
		if err == nil {
			if existing.digest != payloadDigest {
				return ErrConflict
			}
			out = existing
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Native re-pairing deletes the former journal. The stable account/room
		// guard survives without preserving private message text or credentials.
		var one int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM dot_connector_dispatch_guards
 WHERE account_id=$1 AND dot_id=$2 AND room_id=$3 AND request_id=$4`, s.AccountID, s.DotID, s.RoomID, requestID).Scan(&one)
		if err == nil {
			return ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM dot_connector_dispatch_guards
 WHERE account_id=$1 AND dot_id=$2 AND room_id=$3 AND unresolved LIMIT 1`, s.AccountID, s.DotID, s.RoomID).Scan(&one)
		if err == nil {
			return ErrBusy
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO dot_connector_journal (agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,request_id,payload_digest) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, append(s.args(), requestID, payloadDigest[:])...)
		if err != nil {
			return err
		}
		out, err = read(ctx, tx, s, requestID)
		fresh = err == nil
		return err
	})
	if err != nil {
		return Record{}, false, err
	}
	return out, fresh, nil
}

func (j *Journal) Get(ctx context.Context, s Scope, requestID string) (Record, error) {
	if !validID(requestID) {
		return Record{}, ErrConflict
	}
	var out Record
	err := j.transaction(ctx, s, func(tx *sql.Tx) error { var err error; out, err = read(ctx, tx, s, requestID); return err })
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

func next(current Record, obs Observation) (Record, error) {
	if current.State == obs.State && current.MessageID == obs.MessageID && current.TaskID == obs.TaskID && current.EvidenceRef == obs.EvidenceRef {
		return current, nil
	}
	if (obs.MessageID != "" && !validID(obs.MessageID)) || (obs.TaskID != "" && !validID(obs.TaskID)) || (obs.EvidenceRef != "" && !validID(obs.EvidenceRef)) {
		return Record{}, ErrTransition
	}
	switch obs.State {
	case Unknown:
		if current.State != Intent || obs.MessageID != "" || obs.TaskID != "" || obs.EvidenceRef != "" {
			return Record{}, ErrTransition
		}
	case Rejected:
		// Only definite, pre-dispatch rejection. A lost ack is not rejection.
		if current.State != Intent || obs.MessageID != "" || obs.TaskID != "" || obs.EvidenceRef != "" {
			return Record{}, ErrTransition
		}
	case Accepted:
		if current.State == Accepted && current.MessageID == obs.MessageID && current.TaskID == "" && obs.TaskID != "" && obs.EvidenceRef == "" {
			break
		}
		if (current.State != Intent && current.State != Unknown) || obs.MessageID == "" || obs.EvidenceRef != "" {
			return Record{}, ErrTransition
		}
	case Completed, Failed:
		if current.State != Accepted || obs.MessageID == "" || obs.MessageID != current.MessageID || obs.EvidenceRef == "" || (current.TaskID != "" && obs.TaskID != current.TaskID) {
			return Record{}, ErrTransition
		}
	default:
		return Record{}, ErrTransition
	}
	current.State, current.MessageID, current.TaskID, current.EvidenceRef = obs.State, obs.MessageID, obs.TaskID, obs.EvidenceRef
	return current, nil
}

// Observe applies a monotone, idempotent transition. It must not be exposed as
// a user-controlled endpoint; only the transport verifier can supply evidence.
func (j *Journal) Observe(ctx context.Context, s Scope, requestID string, obs Observation) (Record, error) {
	if !validID(requestID) {
		return Record{}, ErrConflict
	}
	var out Record
	err := j.transaction(ctx, s, func(tx *sql.Tx) error {
		current, err := read(ctx, tx, s, requestID)
		if err != nil {
			return err
		}
		updated, err := next(current, obs)
		if err != nil {
			return err
		}
		if current == updated {
			out = current
			return nil
		}
		res, err := tx.ExecContext(ctx, `UPDATE dot_connector_journal SET state=$10,message_id=NULLIF($11,''),task_id=NULLIF($12,''),evidence_ref=NULLIF($13,''),updated_at=NOW() WHERE `+scopeWhere+` AND request_id=$9`, append(s.args(), requestID, updated.State, updated.MessageID, updated.TaskID, updated.EvidenceRef)...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("%w: journal row changed", ErrConflict)
		}
		out, err = read(ctx, tx, s, requestID)
		return err
	})
	if err != nil {
		return Record{}, err
	}
	return out, nil
}

// Digest binds the request bytes to its caller-chosen idempotency key without
// persisting the content. Use a dedicated per-binding key, separate from
// authentication. The digest is internal metadata, never a log field.
func Digest(key, payload []byte) ([32]byte, error) {
	var out [32]byte
	if len(key) < 32 {
		return out, ErrConflict
	}
	mac := hmac.New(sha256.New, key)
	if _, err := mac.Write([]byte("dot-journal-payload-v1\x00")); err != nil {
		return out, err
	}
	if _, err := mac.Write(payload); err != nil {
		return out, err
	}
	copy(out[:], mac.Sum(nil))
	return out, nil
}
