//go:build integration

package repository

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- upload integrity test
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLocalOpenAIStoreOwnerIsolationAndAtomicity(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	suffix, err := localopenai.ID("local-")
	require.NoError(t, err)
	user, err := client.User.Create().SetEmail(suffix + "@example.test").SetPasswordHash("test-password-hash").SetStatus(service.StatusActive).SetRole(service.RoleUser).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.User.DeleteOneID(user.ID).Exec(ctx) })
	group, err := client.Group.Create().SetName(suffix).SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) })
	repo := NewAPIKeyRepository(client, integrationDB)
	first := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + suffix, Name: "local-first", Status: service.StatusActive}
	second := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-2-" + suffix, Name: "local-second", Status: service.StatusActive}
	require.NoError(t, repo.Create(ctx, first))
	require.NoError(t, repo.Create(ctx, second))
	t.Cleanup(func() {
		_ = client.APIKey.DeleteOneID(first.ID).Exec(ctx)
		_ = client.APIKey.DeleteOneID(second.ID).Exec(ctx)
	})
	a := localopenai.Owner{KeyID: first.ID, GroupID: group.ID}
	b := localopenai.Owner{KeyID: second.ID, GroupID: group.ID}
	s := localopenai.New(integrationDB)
	t.Run("repinning or removing the pin cannot read or overwrite browser history", func(t *testing.T) {
		pinned := a
		pinned.BrowserAccountID = 71
		obj := localopenai.Object{ID: "conv_local_" + suffix, Kind: "conversation", Created: time.Now().UTC(),
			Metadata: json.RawMessage(`{"items":[{"id":"msg_fixture","role":"user","content":"private"}]}`)}
		require.NoError(t, s.Mutate(ctx, pinned, func(tx *localopenai.Tx) error { return tx.Put(obj) }))
		for _, pin := range []int64{0, 72} {
			other := a
			other.BrowserAccountID = pin
			_, err := s.Get(ctx, other, obj.Kind, obj.ID)
			require.ErrorIs(t, err, localopenai.ErrNotFound)
			_, err = s.ConversationItem(ctx, other, "msg_fixture")
			require.ErrorIs(t, err, localopenai.ErrNotFound)
			items, err := s.List(ctx, other, obj.Kind, "", 10)
			require.NoError(t, err)
			require.Empty(t, items)
			_, err = s.List(ctx, other, obj.Kind, obj.ID, 10)
			require.ErrorIs(t, err, localopenai.ErrNotFound)
			require.ErrorIs(t, s.Mutate(ctx, other, func(tx *localopenai.Tx) error { return tx.Put(obj) }), localopenai.ErrNotFound)
			require.ErrorIs(t, s.Mutate(ctx, other, func(tx *localopenai.Tx) error { return tx.Delete(obj.Kind, obj.ID) }), localopenai.ErrNotFound)
		}
		_, err := s.Get(ctx, pinned, obj.Kind, obj.ID)
		require.NoError(t, err)
	})
	o := localopenai.Object{ID: "file_" + suffix, Kind: "file", Metadata: json.RawMessage(`{"object":"file","purpose":"user_data"}`), Content: []byte("secret"), Created: time.Now().UTC()}
	require.NoError(t, s.Mutate(ctx, a, func(tx *localopenai.Tx) error { return tx.Put(o) }))
	got, err := s.Get(ctx, a, "file", o.ID)
	require.NoError(t, err)
	require.Equal(t, o.Content, got.Content)
	_, err = s.Get(ctx, b, "file", o.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	require.ErrorIs(t, s.Mutate(ctx, b, func(tx *localopenai.Tx) error { return tx.Delete("file", o.ID) }), localopenai.ErrNotFound)
	items, err := s.List(ctx, b, "file", "", 20)
	require.NoError(t, err)
	require.Empty(t, items)
	_, err = s.List(ctx, b, "file", o.ID, 20)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	// Files filtering and both cursor directions remain scoped to the owner.
	newer := o
	newer.ID += "_new"
	newer.Created = o.Created.Add(time.Second)
	otherPurpose := newer
	otherPurpose.ID += "_batch"
	otherPurpose.Metadata = json.RawMessage(`{"object":"file","purpose":"batch"}`)
	require.NoError(t, s.Mutate(ctx, a, func(tx *localopenai.Tx) error {
		if err := tx.Put(newer); err != nil {
			return err
		}
		return tx.Put(otherPurpose)
	}))
	items, err = s.ListFiles(ctx, a, o.ID, "user_data", "asc", 10001)
	require.NoError(t, err)
	require.Len(t, items, 1)
	items, err = s.ListFiles(ctx, a, newer.ID, "user_data", "desc", 10001)
	require.NoError(t, err)
	require.Len(t, items, 1)
	items, err = s.ListFiles(ctx, a, "", "batch", "asc", 10001)
	require.NoError(t, err)
	require.Len(t, items, 1)
	_, err = s.ListFiles(ctx, a, otherPurpose.ID, "user_data", "asc", 10001)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	_, err = s.ListFiles(ctx, b, newer.ID, "user_data", "desc", 10001)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	// A second local write followed by an error must roll back completely.
	rollback := errors.New("rollback sentinel")
	other := o
	other.ID = "file_other_" + suffix
	require.ErrorIs(t, s.Mutate(ctx, a, func(tx *localopenai.Tx) error {
		if err := tx.Put(other); err != nil {
			return err
		}
		return rollback
	}), rollback)
	_, err = s.Get(ctx, a, "file", other.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	expired := time.Now().Add(-time.Hour)
	upload := localopenai.Object{ID: "upload_" + suffix, Kind: "upload", Metadata: json.RawMessage(`{"status":"pending"}`), Created: expired, Expires: &expired}
	require.NoError(t, s.Mutate(ctx, a, func(tx *localopenai.Tx) error { return tx.Put(upload) }))
	_, err = s.Get(ctx, a, "upload", upload.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	require.NoError(t, s.Mutate(ctx, a, func(tx *localopenai.Tx) error { return tx.Delete("file", o.ID) }))
	_, err = s.Get(ctx, a, "file", o.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
}

// The cleanup predicate follows the immutable key ID; a key moved to another
// group before deletion must not leave its older, non-expiring objects behind.
func TestLocalOpenAICleanupExpiredAndSoftDeletedAcrossGroups(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	suffix, err := localopenai.ID("cleanup-")
	require.NoError(t, err)
	user, err := client.User.Create().SetEmail(suffix + "@example.test").SetPasswordHash("test-password-hash").
		SetStatus(service.StatusActive).SetRole(service.RoleUser).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.User.DeleteOneID(user.ID).Exec(ctx) })
	oldGroup, err := client.Group.Create().SetName(suffix + "-old").SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Group.DeleteOneID(oldGroup.ID).Exec(ctx) })
	newGroup, err := client.Group.Create().SetName(suffix + "-new").SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Group.DeleteOneID(newGroup.ID).Exec(ctx) })
	repo := NewAPIKeyRepository(client, integrationDB)
	deleted := &service.APIKey{UserID: user.ID, GroupID: &oldGroup.ID, Key: "sk-" + suffix + "-deleted", Name: "deleted", Status: service.StatusActive}
	active := &service.APIKey{UserID: user.ID, GroupID: &oldGroup.ID, Key: "sk-" + suffix + "-active", Name: "active", Status: service.StatusActive}
	require.NoError(t, repo.Create(ctx, deleted))
	require.NoError(t, repo.Create(ctx, active))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id IN ($1,$2)", deleted.ID, active.ID)
	})
	store := localopenai.New(integrationDB)
	deletedOwner := localopenai.Owner{KeyID: deleted.ID, GroupID: oldGroup.ID}
	activeOwner := localopenai.Owner{KeyID: active.ID, GroupID: oldGroup.ID}
	now := time.Now().UTC()
	expiry := now.Add(-time.Hour)
	makeFile := func(id string, expires *time.Time) localopenai.Object {
		return localopenai.Object{ID: id, Kind: "file", Metadata: json.RawMessage(`{"object":"file","purpose":"user_data"}`), Content: []byte("test"), Created: now, Expires: expires}
	}
	require.NoError(t, store.Mutate(ctx, deletedOwner, func(tx *localopenai.Tx) error {
		return tx.Put(makeFile("file_old_"+suffix, nil))
	}))
	require.NoError(t, store.Mutate(ctx, activeOwner, func(tx *localopenai.Tx) error {
		if err := tx.Put(makeFile("file_active_"+suffix, nil)); err != nil {
			return err
		}
		return tx.Put(makeFile("file_expired_"+suffix, &expiry))
	}))
	_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET group_id=$1 WHERE id=$2", newGroup.ID, deleted.ID)
	require.NoError(t, err)
	require.NoError(t, repo.Delete(ctx, deleted.ID))
	_, err = service.NewLocalOpenAICleanupService(integrationDB).RunOnce(ctx)
	require.NoError(t, err)
	var deletedCount, expiredCount, activeCount int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM local_openai_objects WHERE api_key_id=$1", deleted.ID).Scan(&deletedCount))
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM local_openai_objects WHERE api_key_id=$1 AND id=$2", active.ID, "file_expired_"+suffix).Scan(&expiredCount))
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM local_openai_objects WHERE api_key_id=$1 AND id=$2", active.ID, "file_active_"+suffix).Scan(&activeCount))
	require.Zero(t, deletedCount)
	require.Zero(t, expiredCount)
	require.Equal(t, 1, activeCount)
}

func TestLocalOpenAITextBatchLifecycle(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	suffix, err := localopenai.ID("batch-")
	require.NoError(t, err)
	user, err := client.User.Create().SetEmail(suffix + "@example.test").SetPasswordHash("test-password-hash").SetStatus(service.StatusActive).SetRole(service.RoleUser).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.User.DeleteOneID(user.ID).Exec(ctx) })
	group, err := client.Group.Create().SetName(suffix).SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) })
	repo := NewAPIKeyRepository(client, integrationDB)
	first := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + suffix, Name: "batch-first", Status: service.StatusActive}
	second := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-2-" + suffix, Name: "batch-second", Status: service.StatusActive}
	require.NoError(t, repo.Create(ctx, first))
	require.NoError(t, repo.Create(ctx, second))
	t.Cleanup(func() {
		_ = client.APIKey.DeleteOneID(first.ID).Exec(ctx)
		_ = client.APIKey.DeleteOneID(second.ID).Exec(ctx)
	})
	owner := localopenai.Owner{KeyID: first.ID, GroupID: group.ID}
	other := localopenai.Owner{KeyID: second.ID, GroupID: group.ID}
	s := localopenai.New(integrationDB)
	input := localopenai.Object{ID: "file_local_" + suffix, Kind: "file", Metadata: json.RawMessage(`{"purpose":"batch"}`), Content: []byte(`{"custom_id":"one","method":"POST","url":"/v1/responses","body":{"model":"gpt","input":"one"}}` + "\n" + `{"custom_id":"two","method":"POST","url":"/v1/responses","body":{"model":"gpt","input":"two"}}`), Created: time.Now()}
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.Put(input) }))
	_, err = s.CreateBatch(ctx, other, input.ID, "/v1/responses", "192.0.2.1", json.RawMessage("{}"))
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	b, err := s.CreateBatch(ctx, owner, input.ID, "/v1/responses", "192.0.2.1", json.RawMessage("{}"))
	require.NoError(t, err)
	_, err = s.GetBatch(ctx, other, b.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	_, err = s.CancelBatch(ctx, other, b.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	claim, err := s.ClaimBatch(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, b.ID, claim.BatchID)
	require.Equal(t, "one", claim.CustomID)
	// Another replica cannot claim that job while its item lease is active.
	otherReplica := localopenai.New(integrationDB)
	none, err := otherReplica.ClaimBatch(ctx)
	require.NoError(t, err)
	require.Nil(t, none)
	require.NoError(t, s.FinishBatchItem(ctx, *claim, localopenai.BatchResult{Status: 200, RequestID: "request-1", Body: json.RawMessage(`{"id":"response-1"}`)}))
	claim, err = s.ClaimBatch(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, "two", claim.CustomID)
	// Simulate an interrupted process: the running item must become an error,
	// never be dispatched again.
	_, err = integrationDB.ExecContext(ctx, "UPDATE local_openai_text_batch_items SET lease_until=NOW()-INTERVAL '1 second' WHERE batch_id=$1 AND state='running'", b.ID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE local_openai_text_batches SET next_action_at=NOW() WHERE id=$1", b.ID)
	require.NoError(t, err)
	final, err := otherReplica.ClaimBatch(ctx)
	require.NoError(t, err)
	require.NotNil(t, final)
	require.True(t, final.Finalize)
	require.Error(t, s.FinishBatchItem(ctx, *claim, localopenai.BatchResult{Status: 200, Body: json.RawMessage("{}")}))
	require.NoError(t, otherReplica.FinalizeBatch(ctx, *final))
	b, err = s.GetBatch(ctx, owner, b.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", b.Status)
	require.Equal(t, 1, b.RequestCounts.Completed)
	require.Equal(t, 1, b.RequestCounts.Failed)
	require.NotNil(t, b.OutputFileID)
	require.NotNil(t, b.ErrorFileID)
	out, err := s.Get(ctx, owner, "file", *b.OutputFileID)
	require.NoError(t, err)
	require.Contains(t, string(out.Content), "response-1")
	failed, err := s.Get(ctx, owner, "file", *b.ErrorFileID)
	require.NoError(t, err)
	require.Contains(t, string(failed.Content), "interrupted")
	_, err = s.Get(ctx, other, "file", *b.OutputFileID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	// Cancellation prevents pending items from ever being executed.
	cancelled, err := s.CreateBatch(ctx, owner, input.ID, "/v1/responses", "192.0.2.1", json.RawMessage("{}"))
	require.NoError(t, err)
	cancelled, err = s.CancelBatch(ctx, owner, cancelled.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelling", cancelled.Status)
	final, err = s.ClaimBatch(ctx)
	require.NoError(t, err)
	require.NotNil(t, final)
	require.True(t, final.Finalize)
	require.NoError(t, s.FinalizeBatch(ctx, *final))
	cancelled, err = s.GetBatch(ctx, owner, cancelled.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", cancelled.Status)
	require.Equal(t, 2, cancelled.RequestCounts.Failed)
	var reserved int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT SUM(reserved_bytes) FROM local_openai_text_batches WHERE api_key_id=$1", owner.KeyID).Scan(&reserved))
	require.Zero(t, reserved)

	// The long-context extension claims one final aggregation only after all
	// ordered map responses commit, and sends it through ordinary dispatch.
	textFile := localopenai.Object{ID: "file_local_text_" + suffix, Kind: "file", Metadata: json.RawMessage(`{"purpose":"user_data"}`), Content: []byte(strings.Repeat("document ", 200)), Created: time.Now()}
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.Put(textFile) }))
	longJob, err := s.CreateLongContextBatch(ctx, owner, textFile.ID, "/v1/responses", "192.0.2.1", json.RawMessage("{}"), localopenai.LongContextRequest{Model: "gpt", ChunkTask: "map task", AggregateTask: "merge results", ChunkBytes: 1024, AggregateBytes: 4096})
	require.NoError(t, err)
	require.Equal(t, 3, longJob.RequestCounts.Total)
	for _, want := range []string{"chunk-000001", "chunk-000002", "aggregate"} {
		step, err := s.ClaimBatch(ctx)
		require.NoError(t, err)
		require.NotNil(t, step)
		require.Equal(t, longJob.ID, step.BatchID)
		require.Equal(t, want, step.CustomID)
		if want == "aggregate" {
			require.Contains(t, string(step.Body), "merge results")
			require.Contains(t, string(step.Body), "chunk-000001")
			require.Contains(t, string(step.Body), "chunk-000002")
		}
		body, err := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": want}}}}})
		require.NoError(t, err)
		require.NoError(t, s.FinishBatchItem(ctx, *step, localopenai.BatchResult{Status: 200, Body: body}))
	}
	final, err = s.ClaimBatch(ctx)
	require.NoError(t, err)
	require.NotNil(t, final)
	require.True(t, final.Finalize)
	require.NoError(t, s.FinalizeBatch(ctx, *final))
	longJob, err = s.GetBatch(ctx, owner, longJob.ID)
	require.NoError(t, err)
	require.Equal(t, 3, longJob.RequestCounts.Completed)
}

func TestLocalOpenAIChunkedUpload(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	suffix, err := localopenai.ID("blob-")
	require.NoError(t, err)
	user, err := client.User.Create().SetEmail(suffix + "@example.test").SetPasswordHash("test-password-hash").SetStatus(service.StatusActive).SetRole(service.RoleUser).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.User.DeleteOneID(user.ID).Exec(ctx) })
	group, err := client.Group.Create().SetName(suffix).SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Group.DeleteOneID(group.ID).Exec(ctx) })
	repo := NewAPIKeyRepository(client, integrationDB)
	key := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + suffix, Name: "blob", Status: service.StatusActive}
	otherKey := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-other-" + suffix, Name: "other", Status: service.StatusActive}
	require.NoError(t, repo.Create(ctx, key))
	require.NoError(t, repo.Create(ctx, otherKey))
	t.Cleanup(func() {
		_ = client.APIKey.DeleteOneID(key.ID).Exec(ctx)
		_ = client.APIKey.DeleteOneID(otherKey.ID).Exec(ctx)
	})
	owner := localopenai.Owner{KeyID: key.ID, GroupID: group.ID}
	other := localopenai.Owner{KeyID: otherKey.ID, GroupID: group.ID}
	s := localopenai.New(integrationDB)
	upload := localopenai.Object{ID: "upload_" + suffix, Kind: "upload", Metadata: json.RawMessage("{}"), Created: time.Now()}
	file := localopenai.Object{ID: "file_" + suffix, Kind: "file", Metadata: json.RawMessage("{}"), Created: time.Now()}
	a := bytes.Repeat([]byte("a"), localopenai.MaxFileBytes)
	b := []byte("b")
	size := int64(len(a) + len(b))
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error {
		if err := tx.Put(upload); err != nil {
			return err
		}
		return tx.ReserveLargeBlob(upload.ID, size)
	}))
	require.ErrorIs(t, s.Mutate(ctx, other, func(tx *localopenai.Tx) error { return tx.PutBlobPart(upload.ID, "x", bytes.NewReader(b), 1) }), localopenai.ErrNotFound)
	require.ErrorIs(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.PutBlobPart(upload.ID, "short", bytes.NewReader(b), 2) }), localopenai.ErrInvalid)
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error {
		return tx.PutBlobPart(upload.ID, "a", bytes.NewReader(a), int64(len(a)))
	}))
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.PutBlobPart(upload.ID, "b", bytes.NewReader(b), 1) }))
	require.Error(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error {
		if err := tx.Put(file); err != nil {
			return err
		}
		return tx.CompleteBlob(upload.ID, file.ID, []string{"a", "a"}, "")
	}))
	_, err = s.Get(ctx, owner, "file", file.ID)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	digest := md5.New() // #nosec G401 -- upload integrity test
	_, _ = digest.Write(b)
	_, _ = digest.Write(a)
	checksum := hex.EncodeToString(digest.Sum(nil))
	require.Error(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error {
		if err := tx.Put(file); err != nil {
			return err
		}
		return tx.CompleteBlob(upload.ID, file.ID, []string{"b", "a"}, "00000000000000000000000000000000")
	}))
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error {
		if err := tx.Put(file); err != nil {
			return err
		}
		return tx.CompleteBlob(upload.ID, file.ID, []string{"b", "a"}, checksum)
	}))
	var out bytes.Buffer
	require.ErrorIs(t, s.StreamLargeFile(ctx, other, file.ID, &out, size), localopenai.ErrNotFound)
	require.Zero(t, out.Len())
	require.NoError(t, s.StreamLargeFile(ctx, owner, file.ID, &out, size))
	require.Equal(t, size, int64(out.Len()))
	require.Equal(t, byte('b'), out.Bytes()[0])
	require.Equal(t, a, out.Bytes()[1:])
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.Delete("upload", upload.ID) }))
	out.Reset()
	require.NoError(t, s.StreamLargeFile(ctx, owner, file.ID, &out, size))
	require.NoError(t, s.Mutate(ctx, owner, func(tx *localopenai.Tx) error { return tx.Delete("file", file.ID) }))
	var n int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM local_openai_blobs WHERE api_key_id=$1", owner.KeyID).Scan(&n))
	require.Zero(t, n)
}
