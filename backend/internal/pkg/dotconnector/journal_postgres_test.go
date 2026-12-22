package dotconnector

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Runs against an explicitly supplied disposable local PostgreSQL database.
// A random isolated schema is created and dropped; existing tables are never
// touched. This is a storage test, NOT a test of live Dot communication.
func TestJournalPostgres(t *testing.T) {
	raw := os.Getenv("DOT_JOURNAL_TEST_DSN")
	if raw == "" {
		t.Skip("set DOT_JOURNAL_TEST_DSN to an isolated local database named dot_connector_test")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") || u.Path != "/dot_connector_test" {
		t.Fatal("refusing non-disposable database")
	}
	var nonce [8]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	schema := "dot_journal_test_" + hex.EncodeToString(nonce[:])
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ctl, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	if _, err = ctl.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := ctl.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	dsn := u.String()
	open := func() *sql.DB {
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(12)
		return db
	}
	db := open()
	defer func() { db.Close() }()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE users(id bigint PRIMARY KEY); CREATE TABLE accounts(id bigint PRIMARY KEY); INSERT INTO users VALUES (2),(3); INSERT INTO accounts VALUES (1),(2);`)
	for _, name := range []string{"258_chatgpt_browser_agents.sql", "259_browser_agent_state.sql", "262_dot_connector_journal.sql", "263_dot_connector_feed.sql", "264_dot_connector_compound_id.sql"} {
		p := filepath.Join("..", "..", "..", "migrations", name)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	s := testScope()
	insert := func(s Scope) {
		exec(`INSERT INTO chatgpt_browser_agents(id,account_id,created_by_admin_id,profile_id,device_id,device_public_key,device_token_hash,status,chatgpt_user_id_hash,identity_key_version,identity_confirmed_at,lease_expires_at) VALUES($1,$2,$3,$4,'synthetic',decode('01','hex'),$5,'active',$5,$6,NOW(),NOW()+INTERVAL '1 hour')`, s.args()[:6]...)
	}
	insert(s)
	other := s
	other.AccountID = 2
	other.AdminID = 3
	other.AgentID = "22222222-2222-4333-8444-555555555555"
	other.IdentityHash = [32]byte{2}
	insert(other)
	// A forged account paired with a valid agent must fail at the DB boundary too.
	if _, err := db.ExecContext(ctx, `INSERT INTO dot_connector_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,request_id,payload_digest) VALUES($1,2,$2,$3,$4,$5,$6,$7,'forged',decode(repeat('01',32),'hex'))`, s.AgentID, s.AdminID, s.ProfileID, s.IdentityHash[:], s.IdentityKeyVersion, s.DotID, s.RoomID); err == nil {
		t.Fatal("database admitted forged binding")
	}
	j := NewJournal(db)
	digest := testDigest(t, "synthetic request")
	var freshCount atomic.Int64
	var wg sync.WaitGroup
	errCh := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, fresh, err := j.Reserve(ctx, s, "request-1", digest)
			if err != nil {
				errCh <- err
				return
			}
			if r.State != Intent {
				errCh <- fmt.Errorf("unexpected state %s", r.State)
			}
			if fresh {
				freshCount.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if freshCount.Load() != 1 {
		t.Fatalf("fresh=%d", freshCount.Load())
	}
	if _, _, err := j.Reserve(ctx, s, "request-1", testDigest(t, "different")); !errors.Is(err, ErrConflict) {
		t.Fatalf("payload mismatch: %v", err)
	}
	if _, _, err := j.Reserve(ctx, s, "request-2", digest); !errors.Is(err, ErrBusy) {
		t.Fatalf("room concurrency: %v", err)
	}
	if _, err := j.Get(ctx, other, "request-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-account read: %v", err)
	}
	forged := s
	forged.RoomID = "other-room"
	if _, err := j.Get(ctx, forged, "request-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-room read: %v", err)
	}
	forged = s
	forged.IdentityHash = [32]byte{9}
	if _, err := j.Get(ctx, forged, "request-1"); !errors.Is(err, ErrScope) {
		t.Fatalf("identity mismatch: %v", err)
	}
	if _, err := j.Observe(ctx, s, "request-1", Observation{State: Unknown}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	j = NewJournal(db)
	if r, fresh, err := j.Reserve(ctx, s, "request-1", digest); err != nil || fresh || r.State != Unknown {
		t.Fatalf("restart replay: %+v %v %v", r, fresh, err)
	}
	if _, _, err := j.Reserve(ctx, s, "request-2", digest); !errors.Is(err, ErrBusy) {
		t.Fatalf("unknown request allowed duplicate: %v", err)
	}
	if _, err := j.Observe(ctx, s, "request-1", Observation{State: Accepted, MessageID: "m1", TaskID: "t1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.Reserve(ctx, s, "request-2", digest); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Observe(ctx, s, "request-2", Observation{State: Accepted, MessageID: "m1"}); err == nil {
		t.Fatal("duplicate receipt admitted")
	}
	if r, err := j.Get(ctx, s, "request-2"); err != nil || r.State != Intent {
		t.Fatalf("duplicate receipt did not roll back: %+v %v", r, err)
	}
	if _, err := j.Observe(ctx, s, "request-1", Observation{State: Completed, MessageID: "m1", TaskID: "t1", EvidenceRef: "e1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Observe(ctx, s, "request-1", Observation{State: Completed, MessageID: "m1", TaskID: "t1", EvidenceRef: "e1"}); err != nil {
		t.Fatal(err)
	}
	b := fixtureBinding()
	// 12 racing copies of one page are committed once. Cursor and dedup
	// are durable and share the native account binding.
	p1 := testPage(b, "", true, FeedItem{ID: "owner-1", Role: Owner}, FeedItem{ID: "reply-1", Role: Dot, ReplyTo: "owner-1", Text: "part 1"})
	var pageFresh atomic.Int64
	pageErrors := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkpoint, fresh, err := j.Ingest(ctx, b, p1)
			if err != nil {
				pageErrors <- err
				return
			}
			if checkpoint.Count != 2 || checkpoint.Cursor != "reply-1" {
				pageErrors <- fmt.Errorf("invalid checkpoint %+v", checkpoint)
				return
			}
			if fresh {
				pageFresh.Add(1)
			}
		}()
	}
	wg.Wait()
	close(pageErrors)
	for err := range pageErrors {
		t.Fatal(err)
	}
	if pageFresh.Load() != 1 {
		t.Fatal("checkpoint replay not idempotent")
	}
	bad := testPage(b, "reply-1", false, FeedItem{ID: "new-part", Role: Dot}, FeedItem{ID: "owner-1", Role: Owner})
	if _, _, err := j.Ingest(ctx, b, bad); !errors.Is(err, ErrGap) {
		t.Fatal("previous message accepted", err)
	}
	cp, err := j.Checkpoint(ctx, b)
	if err != nil || cp.Count != 2 || cp.Cursor != "reply-1" {
		t.Fatal("partial cursor advance", cp, err)
	}
	p2 := testPage(b, "reply-1", false, FeedItem{ID: "new-part", Role: Dot, ReplyTo: "owner-1", Text: "part 2"})
	if cp, fresh, err := j.Ingest(ctx, b, p2); err != nil || !fresh || cp.Count != 3 {
		t.Fatal("second page", cp, fresh, err)
	}
	db.Close()
	db = open()
	j = NewJournal(db)
	if cp, fresh, err := j.Ingest(ctx, b, p2); err != nil || fresh || cp.Count != 3 {
		t.Fatal("reconnect replay", cp, fresh, err)
	}
	p2.Items[0].Text = "changed"
	if _, _, err := j.Ingest(ctx, b, p2); !errors.Is(err, ErrEvidence) {
		t.Fatal("changed replay accepted", err)
	}
	bOther := b
	bOther.Scope = other
	if cp, err := j.Checkpoint(ctx, bOther); err != nil || cp.Count != 0 {
		t.Fatal("other account checkpoint leak", cp, err)
	}
	jobBinding := b
	jobBinding.Scope.RoomID = "synthetic-job-room"
	jobTarget := fixtureTarget(jobBinding)
	jobTransport := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "job-message"}, nil
	},
		read: func(b Binding, r Record) (Snapshot, error) {
			return Snapshot{Scope: b.Scope, Generation: b.Generation, RequestID: r.RequestID, MessageID: r.MessageID, TaskID: "job-task", EvidenceRef: "job-result", State: Completed}, nil
		}}
	jobResolver := &testResolver{binding: jobBinding}
	coordinator, err := NewCoordinator(jobResolver, j, jobTransport)
	if err != nil {
		t.Fatal(err)
	}
	if rec, err := coordinator.Submit(ctx, jobTarget, "job-request", "synthetic job"); err != nil || rec.State != Accepted {
		t.Fatal("submit through PG", rec, err)
	}
	db.Close()
	db = open()
	j = NewJournal(db)
	coordinator, err = NewCoordinator(jobResolver, j, jobTransport)
	if err != nil {
		t.Fatal(err)
	}
	if rec, err := coordinator.Submit(ctx, jobTarget, "job-request", "synthetic job"); err != nil || rec.State != Accepted || jobTransport.sends.Load() != 1 {
		t.Fatal("PG restart replay", rec, err)
	}
	if rec, err := coordinator.Refresh(ctx, jobTarget, "job-request"); err != nil || rec.State != Completed || rec.EvidenceRef != "job-result" {
		t.Fatal("PG result evidence", rec, err)
	}
	maxDot := s
	maxDot.DotID = strings.Repeat("a", 64) + "~" + strings.Repeat("b", 64)
	if _, fresh, err := j.Reserve(ctx, maxDot, "max-dot", digest); err != nil || !fresh {
		t.Fatal("129-character compound Dot journal", fresh, err)
	}
	maxBinding := b
	maxBinding.Scope = maxDot
	if cp, fresh, err := j.Ingest(ctx, maxBinding, testPage(maxBinding, "", false, FeedItem{ID: "max-msg", Role: Owner})); err != nil || !fresh || cp.Count != 1 {
		t.Fatal("129-character compound Dot checkpoint", cp, fresh, err)
	}
	exec("UPDATE chatgpt_browser_agents SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE account_id=1")
	if _, err := j.Get(ctx, s, "request-1"); !errors.Is(err, ErrScope) {
		t.Fatalf("expired lease: %v", err)
	}
	exec("UPDATE chatgpt_browser_agents SET lease_expires_at=NOW()+INTERVAL '1 hour',status='revoked' WHERE account_id=1")
	if _, err := j.Observe(ctx, s, "request-2", Observation{State: Unknown}); !errors.Is(err, ErrScope) {
		t.Fatalf("revoked binding: %v", err)
	}
}
