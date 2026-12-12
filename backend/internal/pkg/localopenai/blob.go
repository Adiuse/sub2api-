package localopenai

import (
	"context"
	"crypto/md5" // #nosec G501 -- legacy upload integrity checksum, not authentication.
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"strings"
)

const (
	MaxUploadBytes      = int64(8) << 30
	MaxUploadPartBytes  = 64 << 20
	MaxLargeUploadParts = 1000
	blobBlockBytes      = 1 << 20
)

// ReserveLargeBlob is called inside the owner-serialized mutation, after the
// upload object exists. The reservation includes all unfinished and retained
// large objects across groups for this API key.
func (t *Tx) ReserveLargeBlob(uploadID string, size int64) error {
	if size <= MaxFileBytes || size > MaxUploadBytes {
		return ErrInvalid
	}
	var reserved int64
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(SUM(bytes),0) FROM local_openai_blobs WHERE api_key_id=$1", t.owner.KeyID).Scan(&reserved); err != nil {
		return err
	}
	if reserved > MaxUploadBytes-size {
		return ErrLimit
	}
	_, err := t.tx.ExecContext(t.ctx, "INSERT INTO local_openai_blobs(id,api_key_id,group_id,kind,object_id,bytes) VALUES($1,$2,$3,'upload',$1,$4)", uploadID, t.owner.KeyID, t.owner.GroupID, size)
	return err
}

func (t *Tx) uploadBlob(id string) (string, int64, int64, error) {
	var blob string
	var size, received int64
	err := t.tx.QueryRowContext(t.ctx, "SELECT id,bytes,received FROM local_openai_blobs WHERE "+owned+" AND kind='upload' AND object_id=$3", t.owner.KeyID, t.owner.GroupID, id).Scan(&blob, &size, &received)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return blob, size, received, err
}

// PutBlobPart accepts a bounded part, stores one block at a time, and advances
// the manifest atomically. A short or excess reader rolls the entire part back.
func (t *Tx) PutBlobPart(uploadID, partID string, r io.Reader, size int64) error {
	if size < 1 || size > MaxUploadPartBytes {
		return ErrLimit
	}
	blob, expected, received, err := t.uploadBlob(uploadID)
	if err != nil {
		return err
	}
	if size > expected-received {
		return ErrInvalid
	}
	var count int
	if err = t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM local_openai_blob_parts WHERE blob_id=$1", blob).Scan(&count); err != nil {
		return err
	}
	if count >= MaxLargeUploadParts {
		return ErrLimit
	}
	if _, err = t.tx.ExecContext(t.ctx, "INSERT INTO local_openai_blob_parts(blob_id,part_id,bytes) VALUES($1,$2,$3)", blob, partID, size); err != nil {
		return err
	}
	buf := make([]byte, blobBlockBytes)
	for left, index := size, 0; left > 0; index++ {
		n := int64(len(buf))
		if left < n {
			n = left
		}
		if _, err = io.ReadFull(r, buf[:n]); err != nil {
			return ErrInvalid
		}
		if _, err = t.tx.ExecContext(t.ctx, "INSERT INTO local_openai_blob_chunks(blob_id,part_id,block_index,data) VALUES($1,$2,$3,$4)", blob, partID, index, buf[:n]); err != nil {
			return err
		}
		left -= n
	}
	var extra [1]byte
	if n, e := io.ReadFull(r, extra[:]); n != 0 || !errors.Is(e, io.EOF) {
		return ErrInvalid
	}
	_, err = t.tx.ExecContext(t.ctx, "UPDATE local_openai_blobs SET received=received+$2 WHERE id=$1", blob, size)
	return err
}

// CompleteBlob validates the entire ordered set, optionally hashes the
// resulting stream, and changes the manifest parent within the same mutation.
func (t *Tx) CompleteBlob(uploadID, fileID string, ids []string, checksum string) error {
	blob, size, received, err := t.uploadBlob(uploadID)
	if err != nil {
		return err
	}
	if size != received || len(ids) == 0 || len(ids) > MaxLargeUploadParts {
		return ErrInvalid
	}
	var count int
	if err = t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM local_openai_blob_parts WHERE blob_id=$1", blob).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if seen[id] {
			return ErrInvalid
		}
		seen[id] = true
		res, e := t.tx.ExecContext(t.ctx, "UPDATE local_openai_blob_parts SET part_order=$3 WHERE blob_id=$1 AND part_id=$2", blob, id, i)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return ErrInvalid
		}
	}
	if checksum != "" {
		if decoded, e := hex.DecodeString(checksum); e != nil || len(decoded) != md5.Size {
			return ErrInvalid
		}
		digest := md5.New() // #nosec G401 -- integrity only
		rows, e := t.tx.QueryContext(t.ctx, "SELECT c.data FROM local_openai_blob_chunks c JOIN local_openai_blob_parts p USING(blob_id,part_id) WHERE c.blob_id=$1 ORDER BY p.part_order,c.block_index", blob)
		if e != nil {
			return e
		}
		if e = writeBlobRows(rows, digest, size); e != nil {
			return e
		}
		if !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), checksum) {
			return ErrInvalid
		}
	}
	_, err = t.tx.ExecContext(t.ctx, "UPDATE local_openai_blobs SET kind='file',object_id=$2 WHERE id=$1", blob, fileID)
	return err
}

func (t *Tx) CancelBlob(uploadID string) error {
	_, err := t.tx.ExecContext(t.ctx, "DELETE FROM local_openai_blobs WHERE "+owned+" AND kind='upload' AND object_id=$3", t.owner.KeyID, t.owner.GroupID, uploadID)
	return err
}

func writeBlobRows(rows *sql.Rows, w io.Writer, size int64) error {
	defer func() { _ = rows.Close() }()
	var total int64
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return err
		}
		if len(data) == 0 || len(data) > blobBlockBytes || int64(len(data)) > size-total {
			return ErrInvalid
		}
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		total += int64(n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if total != size {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// StreamLargeFile uses one consistent SQL snapshot, rechecking scope and expiry
// before emitting bytes. No entire file is loaded into application memory.
func (s *Store) StreamLargeFile(ctx context.Context, owner Owner, id string, w io.Writer, size int64) error {
	if size <= MaxFileBytes || size > MaxUploadBytes {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var blob string
	var actual int64
	err = tx.QueryRowContext(ctx, "SELECT b.id,b.bytes FROM local_openai_blobs b JOIN local_openai_objects o ON (b.api_key_id,b.group_id,b.kind,b.object_id)=(o.api_key_id,o.group_id,o.kind,o.id) WHERE b.api_key_id=$1 AND b.group_id=$2 AND b.kind='file' AND b.object_id=$3 AND (o.expires_at IS NULL OR o.expires_at>NOW())", owner.KeyID, owner.GroupID, id).Scan(&blob, &actual)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if actual != size {
		return ErrInvalid
	}
	rows, err := tx.QueryContext(ctx, "SELECT c.data FROM local_openai_blob_chunks c JOIN local_openai_blob_parts p USING(blob_id,part_id) WHERE c.blob_id=$1 ORDER BY p.part_order,c.block_index", blob)
	if err != nil {
		return err
	}
	if err = writeBlobRows(rows, w, size); err != nil {
		return err
	}
	return tx.Commit()
}
