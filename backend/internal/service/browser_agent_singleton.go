package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"
)

// The gateway is single-owner until cross-replica dispatch is implemented.
// Never return a session with an advisory lock to the shared pool.
func (s *BrowserAgentService) startSingleGateway(ctx context.Context) error {
	if s.db.Stats().MaxOpenConnections == 1 {
		return errors.New("Browser Agent requires a second database connection for the gateway lock")
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	discard := func() {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1937072741, 42004)").Scan(&acquired); err != nil {
		discard()
		return err
	}
	if !acquired {
		discard()
		return errors.New("another Browser Agent gateway owns this database, deploy exactly one replica")
	}
	if err := s.ReconcileStartup(ctx); err != nil {
		discard()
		return err
	}
	go func() {
		defer discard()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if !ownsBrowserRegistry(conn) {
				s.ownerLost.Store(true)
				s.mu.RLock()
				for _, session := range s.sessions {
					session.close()
				}
				s.mu.RUnlock()
				return
			}
		}
	}()
	return nil
}

func ownsBrowserRegistry(conn *sql.Conn) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var held bool
	err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks
WHERE locktype='advisory' AND pid=pg_backend_pid() AND classid=1937072741
AND objid=42004 AND objsubid=2 AND granted)`).Scan(&held)
	return err == nil && held
}
