package service

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

const (
	localOpenAICleanupInterval = 15 * time.Minute
	localOpenAICleanupBatchSize = 500
	localOpenAICleanupTimeout = 2 * time.Minute
)

const localOpenAICleanupSQL = `
WITH doomed AS (
	SELECT o.ctid
	FROM local_openai_objects AS o
	WHERE (o.expires_at IS NOT NULL AND o.expires_at <= NOW())
	   OR EXISTS (
		SELECT 1
		FROM api_keys AS k
		WHERE k.id = o.api_key_id
		  AND k.group_id = o.group_id
		  AND k.deleted_at IS NOT NULL
	   )
	ORDER BY o.created_at ASC, o.id ASC
	LIMIT $1
	FOR UPDATE SKIP LOCKED
)
DELETE FROM local_openai_objects AS o
USING doomed
WHERE o.ctid = doomed.ctid
`

// LocalOpenAICleanupService periodically reclaims expired local API objects and
// data belonging to soft-deleted API keys. SKIP LOCKED permits safe operation
// when multiple application replicas run the cleanup concurrently.
type LocalOpenAICleanupService struct {
	db *sql.DB

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewLocalOpenAICleanupService(db *sql.DB) *LocalOpenAICleanupService {
	return &LocalOpenAICleanupService{db: db}
}

// RunOnce removes expired objects and objects whose owning API key was soft
// deleted. Work is bounded per SQL statement and stops when the queue is empty.
func (s *LocalOpenAICleanupService) RunOnce(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil {
		return 0, sql.ErrConnDone
	}
	var total int64
	for {
		result, err := s.db.ExecContext(ctx, localOpenAICleanupSQL, localOpenAICleanupBatchSize)
		if err != nil {
			return total, err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < localOpenAICleanupBatchSize {
			return total, nil
		}
	}
}

func (s *LocalOpenAICleanupService) Start() {
	if s == nil || s.db == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		run := func() {
			runCtx, runCancel := context.WithTimeout(ctx, localOpenAICleanupTimeout)
			defer runCancel()
			deleted, err := s.RunOnce(runCtx)
			if err != nil && ctx.Err() == nil {
				log.Printf("[LocalOpenAI cleanup] run failed: %v", err)
				return
			}
			if deleted > 0 {
				log.Printf("[LocalOpenAI cleanup] reclaimed %d objects", deleted)
			}
		}
		run()
		ticker := time.NewTicker(localOpenAICleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

func (s *LocalOpenAICleanupService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}
