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
	defer func() {
		if err := ctl.Close(); err != nil {
			t.Error(err)
		}
	}()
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
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE users(id bigint PRIMARY KEY); CREATE TABLE accounts(id bigint PRIMARY KEY); INSERT INTO users VALUES (2),(3); INSERT INTO accounts VALUES (1),(2);`)
	apply := func(names ...string) {
		t.Helper()
		for _, name := range names {
			p := filepath.Join("..", "..", "..", "migrations", name)
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			exec(string(b))
		}
	}
	apply("258_chatgpt_browser_agents.sql", "259_browser_agent_state.sql", "262_dot_connector_journal.sql", "263_dot_connector_feed.sql", "264_dot_connector_compound_id.sql")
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
	// Upgrade an existing 264 database, including accepted/unknown rows and
	// the v1 feed digest. No metadata is discarded by the new migrations.
	legacyBinding := fixtureBinding()
	legacyBinding.Scope.RoomID = "legacy-room"
	legacy := legacyBinding.Scope
	legacyDigest := testDigest(t, "legacy")
	exec(`INSERT INTO dot_connector_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,request_id,payload_digest,state,message_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'legacy-accepted',$9,'accepted','legacy-receipt')`, append(legacy.args(), legacyDigest[:])...)
	exec(`INSERT INTO dot_connector_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,request_id,payload_digest,state)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'legacy-unknown',$9,'unknown')`, append(legacy.args(), legacyDigest[:])...)
	legacyPage := testPage(legacyBinding, "", false, FeedItem{ID: "legacy-item", Role: Dot, Text: "synthetic"})
	descLegacy, err := DescribePage(legacyBinding, legacyPage)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO dot_connector_feed_cursors(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,cursor_id,item_count,page_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'legacy-item',1,$9)`, append(legacy.args(), descLegacy.Digest[:])...)
	exec(`INSERT INTO dot_connector_feed_seen(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,item_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'legacy-item')`, legacy.args()...)
	apply("265_dot_connector_dispatch_guard.sql", "266_dot_connector_pending_feed_page.sql", "267_dot_connector_probe_hold.sql", "268_dot_connector_read_recovery.sql", "269_dot_connector_approval_journal.sql")
	if cp, already, err := NewJournal(db).PreparePage(ctx, legacyBinding, legacyPage); err != nil || !already || cp.Count != 1 {
		t.Fatal("legacy feed replay", cp, already, err)
	}
	if _, _, err := NewJournal(db).Reserve(ctx, legacy, "legacy-new", legacyDigest); !errors.Is(err, ErrBusy) {
		t.Fatal("migration lost unresolved hold", err)
	}
	// A forged account paired with a valid agent must fail at the DB boundary too.
	if _, err := db.ExecContext(ctx, `INSERT INTO dot_connector_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,request_id,payload_digest) VALUES($1,2,$2,$3,$4,$5,$6,$7,'forged',decode(repeat('01',32),'hex'))`, s.AgentID, s.AdminID, s.ProfileID, s.IdentityHash[:], s.IdentityKeyVersion, s.DotID, s.RoomID); err == nil {
		t.Fatal("database admitted forged binding")
	}
	// A persisted diagnostic hold is not reset when a connection or
	// Gateway changes. All callers share the same account row.
	var probes atomic.Int64
	var probeWG sync.WaitGroup
	probeErrors := make(chan error, 12)
	for range 12 {
		probeWG.Add(1)
		go func() {
			defer probeWG.Done()
			e := ReserveProbeHold(ctx, db, s.AccountID, s.AdminID, s.AgentID, s.ProfileID)
			if e == nil {
				probes.Add(1)
			} else if !errors.Is(e, ErrProbeCooldown) {
				probeErrors <- e
			}
		}()
	}
	probeWG.Wait()
	close(probeErrors)
	for e := range probeErrors {
		t.Fatal(e)
	}
	if probes.Load() != 1 {
		t.Fatal("probe hold was not exclusive", probes.Load())
	}
	if e := ReserveProbeHold(ctx, db, s.AccountID, s.AdminID+1, s.AgentID, s.ProfileID); !errors.Is(e, ErrScope) {
		t.Fatal("forged probe owner", e)
	}
	if e := ReserveProbeHold(ctx, db, other.AccountID, other.AdminID, other.AgentID, other.ProfileID); e != nil {
		t.Fatal("isolated account probe", e)
	}
	j := NewJournal(db)
	// A stalled/replaced reservation can never authorize later network I/O.
	permitBinding := fixtureBinding()
	firstPermit, err := j.AcquireRead(ctx, permitBinding)
	if err != nil {
		t.Fatal(err)
	}
	if err = j.CheckReadPermit(ctx, permitBinding, firstPermit, 35*time.Second); err != nil {
		t.Fatal("fresh permit denied", err)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	if err = j.CheckReadPermit(ctx, permitBinding, firstPermit, 0); !errors.Is(err, ErrReadHeld) {
		t.Fatal("expired permit", err)
	}
	secondPermit, err := j.AcquireRead(ctx, permitBinding)
	if err != nil {
		t.Fatal(err)
	}
	if err = j.CheckReadPermit(ctx, permitBinding, firstPermit, 0); !errors.Is(err, ErrReadHeld) {
		t.Fatal("replaced permit", err)
	}
	if err = j.FinishRead(ctx, permitBinding, firstPermit, 0, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("old permit cleared new hold", err)
	}
	if err = j.FinishRead(ctx, permitBinding, secondPermit, 0, 0); err != nil {
		t.Fatal(err)
	}
	// Durable recovery with real PostgreSQL: multiple pages, a lost ack,
	// retry from the last acknowledged cursor after restart, and a rate
	// hold that is shared across rooms and also blocks a UI probe.
	recoveryBinding := fixtureBinding()
	recoveryBinding.Scope.RoomID = "recovery-room"
	recoveryResolver := &testResolver{binding: recoveryBinding}
	recovery, _ := NewCoordinator(recoveryResolver, j, &testTransport{})
	seenReads := []string{}
	reader := feedReaderFunc(func(_ context.Context, scope Scope, generation, after string) (FeedPage, error) {
		if scope != recoveryBinding.Scope || generation != recoveryBinding.Generation {
			t.Fatal("wrong recovery scope")
		}
		seenReads = append(seenReads, after)
		switch after {
		case "":
			return testPage(recoveryBinding, "", true, FeedItem{ID: "first", Role: Dot}), nil
		case "first":
			return testPage(recoveryBinding, "first", false, FeedItem{ID: "second", Role: Dot}), nil
		default:
			return FeedPage{}, ErrGap
		}
	})
	consumer := consumerFunc(func(_ context.Context, d PageDelivery, _ FeedPage) (PageAcknowledgement, error) {
		return PageAcknowledgement{Page: d, Durable: true}, nil
	})
	result, err := recovery.RecoverFeed(ctx, fixtureTarget(recoveryBinding), 1, j, reader, consumer)
	if err != nil || result.Checkpoint.Cursor != "first" || !result.More {
		t.Fatal("bounded recovery", result, err)
	}
	// Simulate lost ack. Cursor stays at first; pending second can be re-read.
	lost := consumerFunc(func(context.Context, PageDelivery, FeedPage) (PageAcknowledgement, error) {
		return PageAcknowledgement{}, context.DeadlineExceeded
	})
	if _, err := recovery.RecoverFeed(ctx, fixtureTarget(recoveryBinding), 2, j, reader, lost); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lost ack", err)
	}
	if cp, err := j.Checkpoint(ctx, recoveryBinding); err != nil || cp.Cursor != "first" {
		t.Fatal("cursor advanced without ack", cp, err)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	j = NewJournal(db)
	recovery, _ = NewCoordinator(recoveryResolver, j, &testTransport{})
	result, err = recovery.HandleFeedSignal(ctx, fixtureTarget(recoveryBinding), FeedSignal{Scope: recoveryBinding.Scope, Generation: recoveryBinding.Generation, Kind: "connection_restored"}, 2, j, reader, consumer)
	if err != nil || result.Checkpoint.Cursor != "second" || result.More || strings.Join(seenReads, ",") != ",first,first" {
		t.Fatal("restart recovery", result, seenReads, err)
	}
	rateReader := feedReaderFunc(func(context.Context, Scope, string, string) (FeedPage, error) {
		return FeedPage{}, &ReadObservationError{Kind: RateLimited, RetryAfter: time.Hour}
	})
	if _, err = recovery.RecoverFeed(ctx, fixtureTarget(recoveryBinding), 1, j, rateReader, consumer); err == nil {
		t.Fatal("rate limit not reported")
	}
	otherRoom := recoveryBinding
	otherRoom.Scope.RoomID = "other-recovery-room"
	if _, err := j.AcquireRead(ctx, otherRoom); !errors.Is(err, ErrReadHeld) {
		t.Fatal("read hold bypass by room", err)
	}
	if err := ReserveProbeHold(ctx, db, s.AccountID, s.AdminID, s.AgentID, s.ProfileID); !errors.Is(err, ErrReadHeld) {
		t.Fatal("read hold bypass by UI probe", err)
	}
	var until time.Time
	if err := db.QueryRowContext(ctx, "SELECT not_before FROM dot_connector_read_holds WHERE account_id=1").Scan(&until); err != nil || time.Until(until) < 59*time.Minute {
		t.Fatal("Retry-After shortened", until, err)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	// Approval tests use actual PostgreSQL journal and only synthetic
	// trusted owner/transport fixtures. No real approval is requested.
	approvalBinding := fixtureBinding()
	approvalBinding.Scope.RoomID = "approval-room"
	forgedApproval := approvalBinding.Scope
	forgedApproval.AdminID = 3
	if _, err := db.ExecContext(ctx, `INSERT INTO dot_connector_approval_journal(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,approval_id,decision_digest) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'forged',decode(repeat('01',32),'hex'))`, forgedApproval.args()...); err == nil {
		t.Fatal("DB accepted forged approval origin")
	}

	approvalResolver := &testResolver{binding: approvalBinding}
	baseCoordinator, _ := NewCoordinator(approvalResolver, j, &testTransport{})
	ap := &approvalTransportFixture{request: fixtureApproval(approvalBinding, "decision"), apply: fixtureApply}
	ownerDenied := authorizerFunc(func(ctx context.Context, r ApprovalRequest, choice string) (OwnerDecision, error) {
		d, e := fixtureDecision(ctx, r, choice)
		d.Explicit = false
		return d, e
	})
	approval, _ := NewApprovalCoordinator(baseCoordinator, j, ap, ownerDenied)
	if _, err := approval.Decide(ctx, fixtureTarget(approvalBinding), "decision", "rev-1", "yes"); !errors.Is(err, ErrApprovalDenied) || ap.applies.Load() != 0 {
		t.Fatal("implicit decision", err)
	}
	approval, _ = NewApprovalCoordinator(baseCoordinator, j, ap, authorizerFunc(fixtureDecision))
	// The definition changes after the explicit choice but before dispatch.
	var approvalReads int
	ap.observe = func() ApprovalRequest {
		approvalReads++
		r := ap.request
		if approvalReads > 1 {
			r.Options = []string{"yes", "another"}
		}
		return r
	}
	if _, err := approval.Decide(ctx, fixtureTarget(approvalBinding), "decision", "rev-1", "yes"); !errors.Is(err, ErrEvidence) || ap.applies.Load() != 0 {
		t.Fatal("changed approval definition", err)
	}
	ap.observe = nil
	out, err := approval.Decide(ctx, fixtureTarget(approvalBinding), "decision", "rev-1", "yes")
	if err != nil || out.State != ApprovalApplied || ap.applies.Load() != 1 {
		t.Fatal("owner decision", out, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE dot_connector_approval_journal SET state='unknown',receipt_id=NULL WHERE account_id=1 AND approval_id='decision'"); err == nil {
		t.Fatal("DB allowed approval downgrade")
	}
	if _, err := db.ExecContext(ctx, "UPDATE dot_connector_approval_journal SET decision_digest=decode(repeat('02',32),'hex') WHERE account_id=1 AND approval_id='decision'"); err == nil {
		t.Fatal("DB allowed decision digest mutation")
	}
	out, err = approval.Decide(ctx, fixtureTarget(approvalBinding), "decision", "rev-1", "yes")
	if err != nil || out.State != ApprovalApplied || ap.applies.Load() != 1 {
		t.Fatal("replayed decision", out, err)
	}
	if _, err := approval.Decide(ctx, fixtureTarget(approvalBinding), "decision", "rev-1", "no"); !errors.Is(err, ErrConflict) {
		t.Fatal("changed prior decision", err)
	}
	ap.request = fixtureApproval(approvalBinding, "lost-decision")
	ap.apply = func(ApprovalRequest, OwnerDecision) (ApprovalReceipt, error) {
		return ApprovalReceipt{}, context.DeadlineExceeded
	}
	out, err = approval.Decide(ctx, fixtureTarget(approvalBinding), "lost-decision", "rev-1", "yes")
	if !errors.Is(err, ErrUncertain) || out.State != ApprovalUnknown || ap.applies.Load() != 2 {
		t.Fatal("lost approval ack", out, err)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	j = NewJournal(db)
	baseCoordinator, _ = NewCoordinator(approvalResolver, j, &testTransport{})
	approval, _ = NewApprovalCoordinator(baseCoordinator, j, ap, authorizerFunc(fixtureDecision))
	out, err = approval.Status(ctx, fixtureTarget(approvalBinding), "lost-decision")
	if err != nil || out.State != ApprovalUnknown {
		t.Fatal("lost approval state", out, err)
	}
	out, err = approval.Decide(ctx, fixtureTarget(approvalBinding), "lost-decision", "rev-1", "yes")
	if !errors.Is(err, ErrUncertain) || ap.applies.Load() != 2 {
		t.Fatal("approval redispatched after restart", out, err)
	}
	forgedReceipt := approvalOutcomeFunc(func(_ context.Context, s Scope, g, id string) (ApprovalReceipt, error) {
		return ApprovalReceipt{Scope: s, Generation: g, ID: id, Revision: "rev-1", Choice: "no", ReceiptID: "forged"}, nil
	})
	if _, err := approval.Reconcile(ctx, fixtureTarget(approvalBinding), "lost-decision", forgedReceipt); !errors.Is(err, ErrEvidence) || ap.applies.Load() != 2 {
		t.Fatal("forged approval reconciliation", err)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	receiptReader := approvalOutcomeFunc(func(_ context.Context, s Scope, g, id string) (ApprovalReceipt, error) {
		return ApprovalReceipt{Scope: s, Generation: g, ID: id, Revision: "rev-1", Choice: "yes", ReceiptID: "late-receipt"}, nil
	})
	out, err = approval.Reconcile(ctx, fixtureTarget(approvalBinding), "lost-decision", receiptReader)
	if err != nil || out.State != ApprovalApplied || out.ReceiptID != "late-receipt" || ap.applies.Load() != 2 {
		t.Fatal("read-only reconciliation", out, err)
	}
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
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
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
	// A staged page may survive a lost consumer ack and process restart,
	// but must not advance, accept changed data, or accept an old generation.
	ackBinding := b
	ackBinding.Scope.RoomID = "ack-room"
	pending := testPage(ackBinding, "", false, FeedItem{ID: "first", Role: Dot, Text: "synthetic"})
	desc, err := DescribePage(ackBinding, pending)
	if err != nil {
		t.Fatal(err)
	}
	ack := PageAcknowledgement{Page: desc, Durable: true}
	if _, _, err := j.AcknowledgePage(ctx, ackBinding, pending, ack); !errors.Is(err, ErrEvidence) {
		t.Fatal("unprepared ack", err)
	}
	if cp, already, err := j.PreparePage(ctx, ackBinding, pending); err != nil || already || cp.Count != 0 {
		t.Fatal("prepare", cp, already, err)
	}
	if cp, err := j.Checkpoint(ctx, ackBinding); err != nil || cp.Count != 0 {
		t.Fatal("advanced without ack", cp, err)
	}
	changed := testPage(ackBinding, "", false, FeedItem{ID: "first", Role: Dot, Text: "different"})
	if _, _, err := j.PreparePage(ctx, ackBinding, changed); !errors.Is(err, ErrEvidence) {
		t.Fatal("changed pending page", err)
	}
	if _, _, err := j.AcknowledgePage(ctx, ackBinding, pending, PageAcknowledgement{Page: desc}); !errors.Is(err, ErrEvidence) {
		t.Fatal("non-durable ack", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	j = NewJournal(db)
	ackBinding.Generation = "generation2"
	pending.Generation = ackBinding.Generation
	newDesc, err := DescribePage(ackBinding, pending)
	if err != nil || newDesc.Digest != desc.Digest {
		t.Fatal("generation changed stable digest", err)
	}
	if _, _, err := j.AcknowledgePage(ctx, ackBinding, pending, ack); !errors.Is(err, ErrEvidence) {
		t.Fatal("stale ack", err)
	}
	if cp, fresh, err := testConsume(ctx, j, ackBinding, pending); err != nil || !fresh || cp.Count != 1 {
		t.Fatal("restart ack", cp, fresh, err)
	}
	// 12 racing copies of one page are committed once. Cursor and dedup
	// are durable and share the native account binding.
	p1 := testPage(b, "", true, FeedItem{ID: "owner-1", Role: Owner}, FeedItem{ID: "reply-1", Role: Dot, ReplyTo: "owner-1", Text: "part 1"})
	var pageFresh atomic.Int64
	pageErrors := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkpoint, fresh, err := testConsume(ctx, j, b, p1)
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
	if _, _, err := testConsume(ctx, j, b, bad); !errors.Is(err, ErrGap) {
		t.Fatal("previous message accepted", err)
	}
	cp, err := j.Checkpoint(ctx, b)
	if err != nil || cp.Count != 2 || cp.Cursor != "reply-1" {
		t.Fatal("partial cursor advance", cp, err)
	}
	p2 := testPage(b, "reply-1", false, FeedItem{ID: "new-part", Role: Dot, ReplyTo: "owner-1", Text: "part 2"})
	if cp, fresh, err := testConsume(ctx, j, b, p2); err != nil || !fresh || cp.Count != 3 {
		t.Fatal("second page", cp, fresh, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	j = NewJournal(db)
	if cp, fresh, err := testConsume(ctx, j, b, p2); err != nil || fresh || cp.Count != 3 {
		t.Fatal("reconnect replay", cp, fresh, err)
	}
	p2.Items[0].Text = "changed"
	if _, _, err := testConsume(ctx, j, b, p2); !errors.Is(err, ErrEvidence) {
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
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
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
	if cp, fresh, err := testConsume(ctx, j, maxBinding, testPage(maxBinding, "", false, FeedItem{ID: "max-msg", Role: Owner})); err != nil || !fresh || cp.Count != 1 {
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
	// Re-pair creates a new native agent ID/profile; cascade removes the
	// old journal, but must not authorize duplicate dispatch or unblock an
	// unresolved send in the same room.
	// Synthetic provider hold still active when native binding is replaced.
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()+INTERVAL '1 hour' WHERE account_id=1")
	exec("DELETE FROM chatgpt_browser_agents WHERE account_id=1")
	rebound := s
	rebound.AgentID = "33333333-3333-4333-8444-555555555555"
	rebound.ProfileID = "new-profile"
	insert(rebound)
	if _, e := j.AcquireRead(ctx, Binding{Scope: rebound, Generation: "rebound", Key: [32]byte{1}}); !errors.Is(e, ErrReadHeld) {
		t.Fatal("re-pair reset rate hold", e)
	}
	exec("UPDATE dot_connector_read_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	if e := ReserveProbeHold(ctx, db, rebound.AccountID, rebound.AdminID, rebound.AgentID, rebound.ProfileID); !errors.Is(e, ErrProbeCooldown) {
		t.Fatal("re-pair reset probe hold", e)
	}
	exec("UPDATE dot_connector_probe_holds SET not_before=clock_timestamp()-INTERVAL '1 second' WHERE account_id=1")
	if e := ReserveProbeHold(ctx, db, rebound.AccountID, rebound.AdminID, rebound.AgentID, rebound.ProfileID); e != nil {
		t.Fatal("expired hold did not release", e)
	}
	if _, err := j.Get(ctx, rebound, "request-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("re-pair disclosed old journal: %v", err)
	}
	if _, _, err := j.Reserve(ctx, rebound, "request-1", digest); !errors.Is(err, ErrConflict) {
		t.Fatalf("re-pair reused a completed request: %v", err)
	}
	if _, _, err := j.Reserve(ctx, rebound, "request-3", digest); !errors.Is(err, ErrBusy) {
		t.Fatalf("re-pair cleared the unresolved hold: %v", err)
	}
	rebound.RoomID = "synthetic-job-room"
	if _, fresh, err := j.Reserve(ctx, rebound, "new-job", digest); err != nil || !fresh {
		t.Fatal("completed room prevented a new authorized request", fresh, err)
	}
	if _, err := j.Observe(ctx, rebound, "new-job", Observation{State: Accepted, MessageID: "job-message"}); err == nil {
		t.Fatal("old receipt reused after re-pair")
	}
	if rec, err := j.Get(ctx, rebound, "new-job"); err != nil || rec.State != Intent {
		t.Fatal("failed receipt reuse corrupted journal", rec, err)
	}
	rebound.RoomID = "unrelated-room"
	if _, fresh, err := j.Reserve(ctx, rebound, "request-3", digest); err != nil || !fresh {
		t.Fatalf("unrelated authorized room blocked: %v %v", fresh, err)
	}
	rebound.RoomID = "approval-room"
	if _, err := j.ApprovalStatus(ctx, rebound, "decision"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("approval evidence leaked after re-pair", err)
	}
	if _, _, err := j.ReserveApproval(ctx, rebound, "decision", digest); !errors.Is(err, ErrConflict) {
		t.Fatal("approval replay after re-pair", err)
	}
	rebound.RoomID = "legacy-room"
	if _, _, err := j.Reserve(ctx, rebound, "legacy-accepted", legacyDigest); !errors.Is(err, ErrConflict) {
		t.Fatal("backfill did not survive re-pair", err)
	}
	if _, _, err := j.Reserve(ctx, rebound, "legacy-new", legacyDigest); !errors.Is(err, ErrBusy) {
		t.Fatal("backfilled hold lost on re-pair", err)
	}
	exec("DELETE FROM accounts WHERE id=1")
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM dot_connector_dispatch_guards WHERE account_id=1").Scan(&count); err != nil || count != 0 {
		t.Fatal("account deletion retained guards", count, err)
	}
}

// Synthetic consumer: returns only the exact durable page acknowledgement.
func testConsume(ctx context.Context, j *Journal, b Binding, p FeedPage) (Checkpoint, bool, error) {
	cp, already, err := j.PreparePage(ctx, b, p)
	if err != nil || already {
		return cp, false, err
	}
	delivery, err := DescribePage(b, p)
	if err != nil {
		return Checkpoint{}, false, err
	}
	return j.AcknowledgePage(ctx, b, p, PageAcknowledgement{Page: delivery, Durable: true})
}
