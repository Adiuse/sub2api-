package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"time"
)

const browserRegistryProbeInterval = 3 * time.Second

// beginOwnershipUse registers a mutation/connection under the current owner
// generation. Once ownership is lost, new mutations are refused and existing
// contexts are canceled. WaitGroup.Add is serialized with the ownership fence.
func (s *BrowserAgentService) beginOwnershipUse(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.ownerLost.Load() {
		return nil, nil, errors.New("browser agent gateway ownership unavailable")
	}
	ownedCtx, cancel := context.WithCancel(ctx)
	var stop func() bool
	if s.ownerContext != nil {
		stop = context.AfterFunc(s.ownerContext, cancel)
	}
	s.ownerUsers.Add(1)
	return ownedCtx, func() {
		if stop != nil {
			stop()
		}
		cancel()
		s.ownerUsers.Done()
	}, nil
}

func (s *BrowserAgentService) fenceOwnership() {
	s.ownerMu.Lock()
	s.ownerLost.Store(true)
	if s.ownerCancel != nil {
		s.ownerCancel()
	}
	s.ownerMu.Unlock()
	// Do not publish a new owner until all old WSS handshakes, active
	// sessions and tracked admin mutations have completed their cleanup.
	s.ownerUsers.Wait()
}

func discardBrowserRegistry(conn *sql.Conn) {
	if conn == nil {
		return
	}
	// Never return a session with an advisory lock to the shared pool.
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// releaseBrowserRegistry explicitly unlocks the advisory lock during graceful
// shutdown. Closing a broken session remains the fallback when PostgreSQL is
// unavailable or the session has already lost ownership.
func releaseBrowserRegistry(conn *sql.Conn) {
	if conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var unlocked bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_advisory_unlock(1937072741, 42004)").Scan(&unlocked); err != nil {
		slog.Warn("browser agent gateway registry unlock failed; discarding database session", "error", err)
		discardBrowserRegistry(conn)
		return
	}
	if !unlocked {
		slog.Warn("browser agent gateway stopped without holding the registry lock")
		discardBrowserRegistry(conn)
		return
	}
	if err := conn.Close(); err != nil {
		slog.Warn("browser agent gateway database session close failed after registry unlock", "error", err)
	}
}

func (s *BrowserAgentService) acquireBrowserRegistry(ctx context.Context) (*sql.Conn, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1937072741, 42004)").Scan(&acquired); err != nil {
		discardBrowserRegistry(conn)
		return nil, err
	}
	if !acquired {
		discardBrowserRegistry(conn)
		return nil, errBrowserRegistryBusy
	}
	if err := s.ReconcileStartup(ctx); err != nil {
		discardBrowserRegistry(conn)
		return nil, err
	}
	if !ownsBrowserRegistry(ctx, conn) {
		discardBrowserRegistry(conn)
		return nil, errors.New("browser agent ownership lost during reconciliation")
	}
	if err := s.publishRegistryNode(ctx, conn); err != nil {
		discardBrowserRegistry(conn)
		return nil, err
	}
	return conn, nil
}

func (s *BrowserAgentService) publishOwnership(ctx context.Context) bool {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	s.ownerContext, s.ownerCancel = context.WithCancel(ctx)
	s.ownerLost.Store(false)
	return true
}

// Standalone nodes require ownership. Cluster followers accept ingress and
// relay it to the elected session owner while competing for failover.
func (s *BrowserAgentService) startSingleGateway(ctx context.Context) error {
	if s.db.Stats().MaxOpenConnections == 1 {
		return errors.New("browser agent requires a second database connection for the gateway lock")
	}
	s.ownerLost.Store(true)
	conn, err := s.acquireBrowserRegistry(ctx)
	if err != nil && (!s.Clustered() || !errors.Is(err, errBrowserRegistryBusy)) {
		return err
	}
	monitorCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.ownerMu.Lock()
	s.monitorCancel, s.monitorDone = cancel, done
	s.ownerMu.Unlock()
	if conn != nil && !s.publishOwnership(monitorCtx) {
		discardBrowserRegistry(conn)
		cancel()
		close(done)
		return errors.New("browser agent ownership startup canceled")
	}
	go s.monitorBrowserRegistry(monitorCtx, conn, done)
	return nil
}

func (s *BrowserAgentService) monitorBrowserRegistry(ctx context.Context, conn *sql.Conn, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(browserRegistryProbeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.fenceOwnership()
			releaseBrowserRegistry(conn)
			return
		case <-ticker.C:
		}
		if conn != nil {
			if ownsBrowserRegistry(ctx, conn) {
				continue
			}
			slog.Warn("browser agent gateway ownership lost")
			s.fenceOwnership()
			// The probe can fail because of a transient database error even when
			// the session still owns the advisory lock. Try an explicit unlock
			// before discarding the connection so a subsequent local restart does
			// not race PostgreSQL session cleanup.
			releaseBrowserRegistry(conn)
			conn = nil
		}
		// A temporary outage is not permanent loss of the device credentials.
		// Each recovery attempt has a deadline and performs startup reconciliation
		// before enabling any connection.
		attemptCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		recovered, err := s.acquireBrowserRegistry(attemptCtx)
		cancel()
		if err != nil {
			if !errors.Is(err, errBrowserRegistryBusy) {
				slog.Info("browser agent gateway ownership recovery deferred")
			}
			continue
		}
		// Publish the connection to the monitor before publishing ownership.
		// If shutdown races this point, the next cancellation path can still
		// release the exact session that acquired the advisory lock.
		conn = recovered
		if !s.publishOwnership(ctx) {
			releaseBrowserRegistry(conn)
			conn = nil
			continue
		}
		slog.Info("browser agent gateway ownership recovered")
	}
}

// Stop shuts down ownership monitoring and releases the dedicated SQL
// connection before the application's SQL pool is closed.
func (s *BrowserAgentService) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.ownerMu.Lock()
	cancel, done := s.monitorCancel, s.monitorDone
	s.ownerMu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func ownsBrowserRegistry(parent context.Context, conn *sql.Conn) bool {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	var held bool
	err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks
WHERE locktype='advisory' AND pid=pg_backend_pid() AND classid=1937072741
AND objid=42004 AND objsubid=2 AND granted)`).Scan(&held)
	return err == nil && held
}
