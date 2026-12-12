//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"errors"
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
