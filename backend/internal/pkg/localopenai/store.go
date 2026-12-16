// Package localopenai stores API objects locally, independent of upstream accounts.
package localopenai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

const (
	MaxFileBytes     = 25 << 20
	MaxMetadataBytes = 2 << 20
	maxOwnerBytes    = 128 << 20
	maxOwnerObjects  = 1000
)

var (
	ErrNotFound = errors.New("object not found")
	ErrLimit    = errors.New("local storage limit exceeded")
	ErrInvalid  = errors.New("invalid object operation")
)

type Owner struct{ KeyID, GroupID, BrowserAccountID int64 }
type Object struct {
	ID       string
	Kind     string
	Metadata json.RawMessage
	Content  []byte
	Created  time.Time
	Expires  *time.Time
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

func ID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

func scan(row interface{ Scan(...any) error }) (Object, error) {
	var o Object
	err := row.Scan(&o.ID, &o.Kind, &o.Metadata, &o.Content, &o.Created, &o.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return o, err
}

const columns = "id, kind, metadata, content, created_at, expires_at"
const owned = "api_key_id=$1 AND group_id=$2"
const alive = " AND (expires_at IS NULL OR expires_at > NOW())"

func (s *Store) Get(ctx context.Context, owner Owner, kind, id string) (Object, error) {
	return scan(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM local_openai_objects WHERE "+owned+" AND kind=$3 AND id=$4 AND browser_account_id=$5"+alive, owner.KeyID, owner.GroupID, kind, id, owner.BrowserAccountID))
}

// ConversationItem resolves only locally owned, live conversation snapshots.
// It does not look up upstream IDs or cross key/group boundaries.
func (s *Store) ConversationItem(ctx context.Context, owner Owner, id string) (json.RawMessage, error) {
	// database/sql supports both textual and []byte JSONB driver values
	// through a byte slice; RawMessage aliases jsontext.Value in newer Go.
	var item []byte
	err := s.db.QueryRowContext(ctx, `SELECT i.item FROM local_openai_objects o
        CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(o.metadata->'items')='array' THEN o.metadata->'items' ELSE '[]'::jsonb END) AS i(item)
        WHERE o.api_key_id=$1 AND o.group_id=$2 AND o.kind='conversation'
        AND (o.expires_at IS NULL OR o.expires_at>NOW()) AND i.item->>'id'=$3 AND o.browser_account_id=$4 LIMIT 1`, owner.KeyID, owner.GroupID, id, owner.BrowserAccountID).Scan(&item)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return json.RawMessage(item), err
}

// List does not load file contents into memory. A stable cursor is optional.
func (s *Store) List(ctx context.Context, owner Owner, kind, after string, limit int) ([]json.RawMessage, error) {
	if limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	return s.list(ctx, owner, kind, after, "", "desc", limit)
}

// ListFiles implements the Files API's independent purpose/order/limit options.
func (s *Store) ListFiles(ctx context.Context, owner Owner, after, purpose, order string, limit int) ([]json.RawMessage, error) {
	if limit < 1 || limit > 10001 {
		return nil, ErrInvalid
	}
	return s.list(ctx, owner, "file", after, purpose, order, limit)
}

func (s *Store) list(ctx context.Context, owner Owner, kind, after, purpose, order string, limit int) ([]json.RawMessage, error) {
	var comparator, direction string
	switch order {
	case "asc":
		comparator, direction = ">", "ASC"
	case "desc":
		comparator, direction = "<", "DESC"
	default:
		return nil, ErrInvalid
	}
	filter := " AND ($5='' OR metadata->>'purpose'=$5)"
	if after != "" {
		var exists bool
		err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM local_openai_objects WHERE "+owned+" AND kind=$3 AND id=$4 AND browser_account_id=$6"+alive+filter+")", owner.KeyID, owner.GroupID, kind, after, purpose, owner.BrowserAccountID).Scan(&exists)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNotFound
		}
	}
	filter += " AND browser_account_id=$7"
	rows, err := s.db.QueryContext(ctx, "SELECT metadata FROM local_openai_objects WHERE "+owned+" AND kind=$3"+alive+filter+" AND ($4='' OR (created_at,id)"+comparator+"(SELECT created_at,id FROM local_openai_objects WHERE "+owned+" AND kind=$3 AND id=$4"+alive+filter+")) ORDER BY created_at "+direction+",id "+direction+" LIMIT $6", owner.KeyID, owner.GroupID, kind, after, purpose, limit, owner.BrowserAccountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]json.RawMessage, 0)
	for rows.Next() {
		var raw json.RawMessage
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, rows.Err()
}

// Mutations serialize per key through the existing PostgreSQL owner row.
// The transaction also verifies that a key has not been deleted or moved.
func (s *Store) Mutate(ctx context.Context, owner Owner, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM api_keys WHERE id=$1 AND group_id=$2 AND deleted_at IS NULL AND status='active' FOR UPDATE", owner.KeyID, owner.GroupID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM local_openai_objects WHERE "+owned+" AND expires_at <= NOW()", owner.KeyID, owner.GroupID); err != nil {
		return err
	}
	if err = fn(&Tx{ctx: ctx, tx: tx, owner: owner}); err != nil {
		return err
	}
	return tx.Commit()
}

type Tx struct {
	ctx   context.Context
	tx    *sql.Tx
	owner Owner
}

func (t *Tx) Get(kind, id string) (Object, error) {
	return scan(t.tx.QueryRowContext(t.ctx, "SELECT "+columns+" FROM local_openai_objects WHERE "+owned+" AND kind=$3 AND id=$4 AND browser_account_id=$5"+alive, t.owner.KeyID, t.owner.GroupID, kind, id, t.owner.BrowserAccountID))
}

// usage includes reservations for durable active batches; their final output
// files cannot be crowded out by unrelated writes.
func (t *Tx) usage(excludeID, excludeKind string) (int64, int64, error) {
	var bytes, count int64
	err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(SUM(octet_length(content)+octet_length(metadata::text)),0)+(SELECT COALESCE(SUM(reserved_bytes),0) FROM local_openai_text_batches WHERE api_key_id=$1),COUNT(*)+(SELECT COALESCE(SUM(reserved_objects),0) FROM local_openai_text_batches WHERE api_key_id=$1) FROM local_openai_objects WHERE api_key_id=$1 AND NOT (group_id=$3 AND kind=$4 AND id=$2)", t.owner.KeyID, excludeID, t.owner.GroupID, excludeKind).Scan(&bytes, &count)
	return bytes, count, err
}

func (t *Tx) Put(o Object) error {
	if len(o.Content) > MaxFileBytes || len(o.Metadata) > MaxMetadataBytes || !json.Valid(o.Metadata) {
		return ErrLimit
	}
	bytes, count, err := t.usage(o.ID, o.Kind)
	if err != nil {
		return err
	}
	if bytes+int64(len(o.Content)+len(o.Metadata)) > maxOwnerBytes || count >= maxOwnerObjects {
		return ErrLimit
	}
	if o.Content == nil {
		o.Content = []byte{}
	}
	result, err := t.tx.ExecContext(t.ctx, "INSERT INTO local_openai_objects(id,api_key_id,group_id,kind,metadata,content,created_at,expires_at,browser_account_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(api_key_id,group_id,kind,id) DO UPDATE SET metadata=EXCLUDED.metadata,content=EXCLUDED.content,expires_at=EXCLUDED.expires_at WHERE local_openai_objects.browser_account_id=EXCLUDED.browser_account_id", o.ID, t.owner.KeyID, t.owner.GroupID, o.Kind, string(o.Metadata), o.Content, o.Created, o.Expires, t.owner.BrowserAccountID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrNotFound
	}
	return err
}

func (t *Tx) Delete(kind, id string) error {
	result, err := t.tx.ExecContext(t.ctx, "DELETE FROM local_openai_objects WHERE "+owned+" AND kind=$3 AND id=$4 AND browser_account_id=$5", t.owner.KeyID, t.owner.GroupID, kind, id, t.owner.BrowserAccountID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrNotFound
	}
	return err
}
