//go:build unit

package service

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestLocalOpenAICleanupRunOnceBatches(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectExec(regexp.QuoteMeta(localOpenAICleanupSQL)).WithArgs(localOpenAICleanupBatchSize).
		WillReturnResult(sqlmock.NewResult(0, localOpenAICleanupBatchSize))
	mock.ExpectExec(regexp.QuoteMeta(localOpenAICleanupSQL)).WithArgs(localOpenAICleanupBatchSize).
		WillReturnResult(sqlmock.NewResult(0, 2))
	count, err := NewLocalOpenAICleanupService(db).RunOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(localOpenAICleanupBatchSize+2), count)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLocalOpenAICleanupImmediateStopAndRestart(t *testing.T) {
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	s := NewLocalOpenAICleanupService(db)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			s.Start()
			s.Stop()
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup worker did not stop")
	}
}
