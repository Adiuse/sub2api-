package localopenai

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxBatchItems        = 1000
	MaxBatchOutputBytes  = 25 << 20
	MaxBatchResultBytes  = 2 << 20
	BatchDispatchTimeout = 4 * time.Minute
	batchLease           = 5 * time.Minute
	batchErrorReserve    = 2048
)

// BatchLine is an immutable snapshot of a validated JSONL entry. No
// authentication header or client credential is stored.
type BatchLine struct {
	CustomID string
	Body     json.RawMessage
}

func ParseBatchInput(data []byte, endpoint string) ([]BatchLine, error) {
	if endpoint != "/v1/chat/completions" && endpoint != "/v1/responses" || len(data) == 0 || len(data) > MaxFileBytes {
		return nil, ErrInvalid
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), MaxMetadataBytes+1)
	seen := make(map[string]bool)
	var lines []BatchLine
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if len(line) > MaxMetadataBytes || !utf8.Valid(line) || len(lines) >= MaxBatchItems {
			return nil, ErrLimit
		}
		var row struct {
			CustomID string          `json:"custom_id"`
			Method   string          `json:"method"`
			URL      string          `json:"url"`
			Body     json.RawMessage `json:"body"`
		}
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if d.Decode(&row) != nil || !uniqueBatchObject(line) || !json.Valid(line) || row.Method != "POST" || row.URL != endpoint || strings.TrimSpace(row.CustomID) == "" || len(row.CustomID) > 128 || seen[row.CustomID] {
			return nil, ErrInvalid
		}
		var body map[string]json.RawMessage
		if !uniqueBatchObject(row.Body) || json.Unmarshal(row.Body, &body) != nil || body == nil {
			return nil, ErrInvalid
		}
		var model string
		if json.Unmarshal(body["model"], &model) != nil || strings.TrimSpace(model) == "" {
			return nil, ErrInvalid
		}
		for _, field := range []string{"stream", "background"} {
			if raw, ok := body[field]; ok {
				var enabled bool
				if json.Unmarshal(raw, &enabled) != nil || enabled {
					return nil, ErrInvalid
				}
			}
		}
		// A batch line is a single self-contained request, not a continuation
		// whose result would depend on inter-item or account ordering.
		for _, field := range []string{"conversation", "previous_response_id"} {
			if raw, ok := body[field]; ok && string(raw) != "null" {
				return nil, ErrInvalid
			}
		}
		seen[row.CustomID] = true
		lines = append(lines, BatchLine{row.CustomID, append(json.RawMessage(nil), row.Body...)})
	}
	if scanner.Err() != nil {
		return nil, ErrLimit
	}
	if len(lines) == 0 {
		return nil, ErrInvalid
	}
	return lines, nil
}

// Reject duplicate top-level fields before any JSON normalization.
func uniqueBatchObject(raw []byte) bool {
	if len(raw) == 0 || !json.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return false
	}
	nodes := 0
	var read func(int) error
	read = func(depth int) error {
		nodes++
		if depth > 64 || nodes > 100000 {
			return ErrLimit
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for d.More() {
				keyToken, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return ErrInvalid
				}
				key = strings.ToLower(key)
				if seen[key] {
					return ErrInvalid
				}
				seen[key] = true
				if err := read(depth + 1); err != nil {
					return err
				}
			}
			closing, err := d.Token()
			if err != nil || closing != json.Delim('}') {
				return ErrInvalid
			}
		case json.Delim('['):
			for d.More() {
				if err := read(depth + 1); err != nil {
					return err
				}
			}
			closing, err := d.Token()
			if err != nil || closing != json.Delim(']') {
				return ErrInvalid
			}
		case json.Delim('}'), json.Delim(']'):
			return ErrInvalid
		}
		return nil
	}
	seen := make(map[string]bool)
	for d.More() {
		keyToken, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := keyToken.(string)
		if !ok {
			return false
		}
		key = strings.ToLower(key)
		if seen[key] {
			return false
		}
		seen[key] = true
		if err := read(1); err != nil {
			return false
		}
	}
	closing, err := d.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	_, err = d.Token()
	return err == io.EOF
}

type Batch struct {
	ID               string          `json:"id"`
	Object           string          `json:"object"`
	Endpoint         string          `json:"endpoint"`
	InputFileID      string          `json:"input_file_id"`
	CompletionWindow string          `json:"completion_window"`
	Status           string          `json:"status"`
	CreatedAt        int64           `json:"created_at"`
	ExpiresAt        int64           `json:"expires_at"`
	FinishedAt       *int64          `json:"finished_at"`
	OutputFileID     *string         `json:"output_file_id"`
	ErrorFileID      *string         `json:"error_file_id"`
	Metadata         json.RawMessage `json:"metadata"`
	RequestCounts    BatchCounts     `json:"request_counts"`
}
type BatchCounts struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
}

const batchColumns = "id,endpoint,input_file_id,status,created_at,deadline,finished_at,output_file_id,error_file_id,metadata,total,completed,failed"

func scanBatch(row interface{ Scan(...any) error }) (Batch, error) {
	var b Batch
	var created, deadline time.Time
	var finished sql.NullTime
	err := row.Scan(&b.ID, &b.Endpoint, &b.InputFileID, &b.Status, &created, &deadline, &finished, &b.OutputFileID, &b.ErrorFileID, &b.Metadata, &b.RequestCounts.Total, &b.RequestCounts.Completed, &b.RequestCounts.Failed)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	b.Object = "batch"
	b.CompletionWindow = "24h"
	b.CreatedAt = created.Unix()
	b.ExpiresAt = deadline.Unix()
	if finished.Valid {
		epoch := finished.Time.Unix()
		b.FinishedAt = &epoch
	}
	return b, err
}
func (s *Store) GetBatch(ctx context.Context, owner Owner, id string) (Batch, error) {
	return scanBatch(s.db.QueryRowContext(ctx, "SELECT "+batchColumns+" FROM local_openai_text_batches WHERE "+owned+" AND id=$3 AND retain_until>NOW()", owner.KeyID, owner.GroupID, id))
}
func (s *Store) ListBatches(ctx context.Context, owner Owner, after string, limit int) ([]Batch, error) {
	if limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if after != "" {
		if _, err := s.GetBatch(ctx, owner, after); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+batchColumns+" FROM local_openai_text_batches WHERE "+owned+" AND retain_until>NOW() AND ($3='' OR (created_at,id)<(SELECT created_at,id FROM local_openai_text_batches WHERE "+owned+" AND id=$3 AND retain_until>NOW())) ORDER BY created_at DESC,id DESC LIMIT $4", owner.KeyID, owner.GroupID, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]Batch, 0)
	for rows.Next() {
		b, err := scanBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (s *Store) CreateBatch(ctx context.Context, owner Owner, fileID, endpoint, clientIP string, metadata json.RawMessage) (Batch, error) {
	return s.createBatch(ctx, owner, fileID, endpoint, clientIP, metadata, false, func(file Object) ([]BatchLine, error) {
		var meta struct {
			Purpose string `json:"purpose"`
		}
		if json.Unmarshal(file.Metadata, &meta) != nil || meta.Purpose != "batch" {
			return nil, ErrInvalid
		}
		return ParseBatchInput(file.Content, endpoint)
	})
}

// CreateLongContextBatch snapshots text chunks and one final reducer. The
// same durable worker performs all billed requests in sequence.
func (s *Store) CreateLongContextBatch(ctx context.Context, owner Owner, fileID, endpoint, clientIP string, metadata json.RawMessage, req LongContextRequest) (Batch, error) {
	return s.createBatch(ctx, owner, fileID, endpoint, clientIP, metadata, true, func(file Object) ([]BatchLine, error) {
		var meta struct {
			Purpose string `json:"purpose"`
		}
		if json.Unmarshal(file.Metadata, &meta) != nil || (meta.Purpose != "user_data" && meta.Purpose != "assistants") {
			return nil, ErrInvalid
		}
		return buildLongContextLines(file.Content, endpoint, req)
	})
}

func (s *Store) createBatch(ctx context.Context, owner Owner, fileID, endpoint, clientIP string, metadata json.RawMessage, reduce bool, prepare func(Object) ([]BatchLine, error)) (Batch, error) {
	var id string
	err := s.Mutate(ctx, owner, func(t *Tx) error {
		file, err := t.Get("file", fileID)
		if err != nil {
			return err
		}
		lines, err := prepare(file)
		if err != nil {
			return err
		}
		snapshotBytes := 0
		for _, line := range lines {
			snapshotBytes += len(line.Body) + len(line.CustomID)
		}
		if snapshotBytes > MaxFileBytes {
			return ErrLimit
		}
		// The owner row is locked; reservations participate in the same quota
		// as ordinary objects. This also reserves the eventual output files.
		var active, jobs int
		if err = t.tx.QueryRowContext(ctx, "SELECT COUNT(*) FILTER (WHERE reserved_objects>0),COUNT(*) FROM local_openai_text_batches WHERE api_key_id=$1 AND retain_until>NOW()", owner.KeyID).Scan(&active, &jobs); err != nil {
			return err
		}
		if active >= 2 || jobs >= maxOwnerObjects {
			return ErrLimit
		}
		reserve := int64(snapshotBytes + MaxBatchOutputBytes + (1 << 20))
		used, count, err := t.usage("", "")
		if err != nil {
			return err
		}
		if used+reserve > maxOwnerBytes || count+2 > maxOwnerObjects {
			return ErrLimit
		}
		id, err = ID("batch_local_")
		if err != nil {
			return err
		}
		if _, err = t.tx.ExecContext(ctx, `INSERT INTO local_openai_text_batches(id,api_key_id,group_id,input_file_id,endpoint,client_ip,metadata,status,deadline,retain_until,total,reserved_bytes,reserved_objects) VALUES($1,$2,$3,$4,$5,$6,$7,'in_progress',NOW()+INTERVAL '24 hours',NOW()+INTERVAL '31 days',$8,$9,2)`, id, owner.KeyID, owner.GroupID, fileID, endpoint, clientIP, string(metadata), len(lines), reserve); err != nil {
			return err
		}
		for i, line := range lines {
			if _, err = t.tx.ExecContext(ctx, "INSERT INTO local_openai_text_batch_items(batch_id,ordinal,custom_id,body,state,is_reducer) VALUES($1,$2,$3,$4,'pending',$5)", id, i, line.CustomID, []byte(line.Body), reduce && i == len(lines)-1); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Batch{}, err
	}
	return s.GetBatch(ctx, owner, id)
}
func (s *Store) CancelBatch(ctx context.Context, owner Owner, id string) (Batch, error) {
	// Cancellation may be needed after the last paid request consumes quota.
	res, err := s.db.ExecContext(ctx, `UPDATE local_openai_text_batches b SET status='cancelling',next_action_at=NOW() WHERE api_key_id=$1 AND group_id=$2 AND id=$3 AND retain_until>NOW() AND status='in_progress' AND EXISTS(SELECT 1 FROM api_keys k WHERE k.id=b.api_key_id AND k.group_id=b.group_id AND k.deleted_at IS NULL)`, owner.KeyID, owner.GroupID, id)
	if err != nil {
		return Batch{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Batch{}, err
	}
	b, err := s.GetBatch(ctx, owner, id)
	if err != nil {
		return b, err
	}
	if n == 0 && b.Status != "cancelling" && b.Status != "cancelled" {
		return b, ErrInvalid
	}
	return b, nil
}

type BatchClaim struct {
	BatchID                             string
	Owner                               Owner
	Endpoint, ClientIP, CustomID, Token string
	Ordinal                             int
	Body                                json.RawMessage
	Deadline                            time.Time
	Finalize                            bool
}

// ClaimBatch serializes one item per job across replicas. The durable running
// marker precedes dispatch. After a lease expires it is failed, never replayed.
func (s *Store) ClaimBatch(ctx context.Context) (*BatchClaim, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var c BatchClaim
	var status string
	var expired bool
	err = tx.QueryRowContext(ctx, `SELECT id,api_key_id,group_id,endpoint,client_ip,deadline,status,deadline<=NOW()
	FROM local_openai_text_batches WHERE status IN ('in_progress','cancelling') AND next_action_at<=NOW() ORDER BY next_action_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&c.BatchID, &c.Owner.KeyID, &c.Owner.GroupID, &c.Endpoint, &c.ClientIP, &c.Deadline, &status, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE local_openai_text_batch_items SET state='failed',failure_code='interrupted',body='',lease_until=NULL,claim_token=NULL WHERE batch_id=$1 AND state='running' AND lease_until<=NOW()`, c.BatchID); err != nil {
		return nil, err
	}
	if status == "cancelling" || expired {
		code := "batch_cancelled"
		if expired && status != "cancelling" {
			code = "batch_expired"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE local_openai_text_batch_items SET state='failed',failure_code=$2,body='' WHERE batch_id=$1 AND state='pending'`, c.BatchID, code); err != nil {
			return nil, err
		}
	}
	var lease sql.NullTime
	if err = tx.QueryRowContext(ctx, "SELECT MIN(lease_until) FROM local_openai_text_batch_items WHERE batch_id=$1 AND state='running'", c.BatchID).Scan(&lease); err != nil {
		return nil, err
	}
	if lease.Valid {
		_, err = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET next_action_at=$2 WHERE id=$1", c.BatchID, lease.Time)
		if err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	var isReducer bool
	err = tx.QueryRowContext(ctx, "SELECT ordinal,custom_id,body,is_reducer FROM local_openai_text_batch_items WHERE batch_id=$1 AND state='pending' ORDER BY ordinal LIMIT 1", c.BatchID).Scan(&c.Ordinal, &c.CustomID, &c.Body, &isReducer)
	if errors.Is(err, sql.ErrNoRows) {
		c.Finalize = true
		_, err = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET next_action_at=NOW()+INTERVAL '30 seconds' WHERE id=$1", c.BatchID)
		if err != nil {
			return nil, err
		}
		return &c, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if isReducer {
		var reducer longReducer
		if err = json.Unmarshal(c.Body, &reducer); err != nil {
			return nil, err
		}
		rows, e := tx.QueryContext(ctx, "SELECT state,result FROM local_openai_text_batch_items WHERE batch_id=$1 AND ordinal<$2 ORDER BY ordinal", c.BatchID, c.Ordinal)
		if e != nil {
			return nil, e
		}
		var parts []string
		var total int
		code := ""
		for rows.Next() {
			var state string
			var line []byte
			if e = rows.Scan(&state, &line); e != nil {
				_ = rows.Close()
				return nil, e
			}
			if state != "completed" {
				code = "chunk_failed"
				break
			}
			text, decodeErr := chunkResultText(c.Endpoint, line)
			if decodeErr != nil {
				code = "non_text_or_incomplete_chunk"
				break
			}
			total += len(text)
			if total > reducer.MaxBytes {
				code = "aggregation_limit"
				break
			}
			parts = append(parts, text)
		}
		e = rows.Err()
		_ = rows.Close()
		if e != nil {
			return nil, e
		}
		if code == "" {
			c.Body, e = reduceContextBody(c.Endpoint, reducer, parts)
			if e != nil {
				code = "aggregation_limit"
			}
		}
		if code != "" {
			if _, e = tx.ExecContext(ctx, "UPDATE local_openai_text_batch_items SET state='failed',failure_code=$3,body='' WHERE batch_id=$1 AND ordinal=$2 AND state='pending'", c.BatchID, c.Ordinal, code); e != nil {
				return nil, e
			}
			if _, e = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET next_action_at=NOW(),failed=(SELECT COUNT(*) FROM local_openai_text_batch_items WHERE batch_id=$1 AND state='failed') WHERE id=$1", c.BatchID); e != nil {
				return nil, e
			}
			return nil, tx.Commit()
		}
	}
	c.Token, err = ID("claim_")
	if err != nil {
		return nil, err
	}
	var until time.Time
	if err = tx.QueryRowContext(ctx, "UPDATE local_openai_text_batch_items SET state='running',claim_token=$3,lease_until=NOW()+$4*INTERVAL '1 second' WHERE batch_id=$1 AND ordinal=$2 RETURNING lease_until", c.BatchID, c.Ordinal, c.Token, int(batchLease.Seconds())).Scan(&until); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET next_action_at=$2 WHERE id=$1", c.BatchID, until); err != nil {
		return nil, err
	}
	return &c, tx.Commit()
}

type BatchResult struct {
	Status    int
	RequestID string
	Body      json.RawMessage
	ErrorCode string
}

func batchResultLine(custom string, r BatchResult) ([]byte, error) {
	id, err := ID("batch_req_")
	if err != nil {
		return nil, err
	}
	row := map[string]any{"id": id, "custom_id": custom, "response": nil, "error": nil}
	if r.ErrorCode != "" {
		row["error"] = map[string]string{"code": r.ErrorCode, "message": "The batch item did not complete successfully"}
	} else {
		row["response"] = map[string]any{"status_code": r.Status, "request_id": r.RequestID, "body": r.Body}
	}
	line, err := json.Marshal(row)
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}
func (s *Store) FinishBatchItem(ctx context.Context, c BatchClaim, r BatchResult) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	if err = tx.QueryRowContext(ctx, "SELECT status FROM local_openai_text_batches WHERE id=$1 FOR UPDATE", c.BatchID).Scan(&status); err != nil {
		return err
	}
	if status != "in_progress" && status != "cancelling" {
		return ErrInvalid
	}
	if r.ErrorCode == "" && (!json.Valid(r.Body) || len(r.Body) > MaxBatchResultBytes || r.Status < 100 || r.Status > 599) {
		r = BatchResult{ErrorCode: "invalid_or_oversize_response"}
	}
	line, err := batchResultLine(c.CustomID, r)
	if err != nil {
		return err
	}
	var used int64
	var remaining int
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(octet_length(result)),0),COUNT(*) FILTER (WHERE state IN ('pending','running') OR (state='failed' AND result IS NULL)) FROM local_openai_text_batch_items WHERE batch_id=$1", c.BatchID).Scan(&used, &remaining); err != nil {
		return err
	}
	if used+int64(len(line)+remaining*batchErrorReserve) > MaxBatchOutputBytes {
		r = BatchResult{ErrorCode: "batch_output_limit"}
		line, err = batchResultLine(c.CustomID, r)
		if err != nil {
			return err
		}
	}
	state := "failed"
	if r.ErrorCode == "" && r.Status >= 200 && r.Status < 300 {
		state = "completed"
	}
	res, err := tx.ExecContext(ctx, `UPDATE local_openai_text_batch_items SET state=$4,result=$5,failure_code=NULLIF($6,''),body='',claim_token=NULL,lease_until=NULL WHERE batch_id=$1 AND ordinal=$2 AND claim_token=$3 AND state='running' AND lease_until>NOW()`, c.BatchID, c.Ordinal, c.Token, state, line, r.ErrorCode)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrInvalid
	}
	if _, err = tx.ExecContext(ctx, `UPDATE local_openai_text_batches SET next_action_at=NOW(),completed=(SELECT COUNT(*) FROM local_openai_text_batch_items WHERE batch_id=$1 AND state='completed'),failed=(SELECT COUNT(*) FROM local_openai_text_batch_items WHERE batch_id=$1 AND state='failed') WHERE id=$1`, c.BatchID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinalizeBatch(ctx context.Context, c BatchClaim) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Match all local object writes' lock order: immutable owner before job.
	var key int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM api_keys WHERE id=$1 AND group_id=$2 AND deleted_at IS NULL FOR UPDATE", c.Owner.KeyID, c.Owner.GroupID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, "DELETE FROM local_openai_text_batches WHERE id=$1 AND api_key_id=$2 AND group_id=$3", c.BatchID, c.Owner.KeyID, c.Owner.GroupID)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	var status string
	err = tx.QueryRowContext(ctx, "SELECT status FROM local_openai_text_batches WHERE id=$1 AND api_key_id=$2 AND group_id=$3 FOR UPDATE", c.BatchID, c.Owner.KeyID, c.Owner.GroupID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status != "in_progress" && status != "cancelling" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT custom_id,state,result,COALESCE(failure_code,'') FROM local_openai_text_batch_items WHERE batch_id=$1 ORDER BY ordinal", c.BatchID)
	if err != nil {
		return err
	}
	var good, bad bytes.Buffer
	var completed, failed int
	terminalExpired := false
	for rows.Next() {
		var custom, state, code string
		var line []byte
		if err = rows.Scan(&custom, &state, &line, &code); err != nil {
			_ = rows.Close()
			return err
		}
		if state != "completed" && state != "failed" {
			_ = rows.Close()
			return ErrInvalid
		}
		if len(line) == 0 {
			if code == "" {
				_ = rows.Close()
				return ErrInvalid
			}
			line, err = batchResultLine(custom, BatchResult{ErrorCode: code})
			if err != nil {
				_ = rows.Close()
				return err
			}
		}
		if good.Len()+bad.Len()+len(line) > MaxBatchOutputBytes {
			_ = rows.Close()
			return ErrLimit
		}
		if state == "completed" {
			completed++
			_, _ = good.Write(line)
		} else {
			failed++
			_, _ = bad.Write(line)
		}
		if code == "batch_expired" {
			terminalExpired = true
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET reserved_bytes=0,reserved_objects=0 WHERE id=$1", c.BatchID); err != nil {
		return err
	}
	t := &Tx{ctx: ctx, tx: tx, owner: c.Owner}
	if _, err = tx.ExecContext(ctx, "DELETE FROM local_openai_objects WHERE "+owned+" AND expires_at<=NOW()", c.Owner.KeyID, c.Owner.GroupID); err != nil {
		return err
	}
	putFile := func(data []byte, suffix string) (*string, error) {
		if len(data) == 0 {
			return nil, nil
		}
		id, err := ID("file_local_")
		if err != nil {
			return nil, err
		}
		created := time.Now().UTC()
		expiry := created.Add(30 * 24 * time.Hour)
		meta, err := json.Marshal(map[string]any{"id": id, "object": "file", "bytes": len(data), "created_at": created.Unix(), "expires_at": expiry.Unix(), "filename": c.BatchID + "-" + suffix + ".jsonl", "purpose": "batch_output", "status": "processed"})
		if err != nil {
			return nil, err
		}
		if err = t.Put(Object{ID: id, Kind: "file", Metadata: meta, Content: data, Created: created, Expires: &expiry}); err != nil {
			return nil, err
		}
		return &id, nil
	}
	output, err := putFile(good.Bytes(), "output")
	if err != nil {
		return err
	}
	errorFile, err := putFile(bad.Bytes(), "errors")
	if err != nil {
		return err
	}
	final := "completed"
	if status == "cancelling" {
		final = "cancelled"
	} else if terminalExpired {
		final = "expired"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE local_openai_text_batches SET status=$2,finished_at=NOW(),retain_until=NOW()+INTERVAL '30 days',output_file_id=$3,error_file_id=$4,completed=$5,failed=$6 WHERE id=$1", c.BatchID, final, output, errorFile, completed, failed); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM local_openai_text_batch_items WHERE batch_id=$1", c.BatchID); err != nil {
		return err
	}
	return tx.Commit()
}

// Cleanup uses the same immutable owner identity as local object retention.
func (s *Store) CleanupBatches(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM local_openai_text_batches WHERE id IN (SELECT b.id FROM local_openai_text_batches b JOIN api_keys k ON k.id=b.api_key_id WHERE b.retain_until<=NOW() OR k.deleted_at IS NOT NULL OR k.group_id IS DISTINCT FROM b.group_id ORDER BY b.retain_until LIMIT 500 FOR UPDATE OF b SKIP LOCKED)`)
	return err
}

func ValidateBatchMetadata(meta map[string]string) (json.RawMessage, error) {
	if len(meta) > 16 {
		return nil, ErrInvalid
	}
	for k, v := range meta {
		if len(k) == 0 || len(k) > 64 || len(v) > 512 {
			return nil, ErrInvalid
		}
	}
	if meta == nil {
		meta = map[string]string{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("batch metadata: %w", err)
	}
	return raw, nil
}
