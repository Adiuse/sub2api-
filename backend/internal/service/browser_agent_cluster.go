package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var errBrowserRegistryBusy = errors.New("another Browser Agent gateway owns this database, deploy exactly one replica or configure the gateway cluster")
var browserNodeName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type browserCluster struct {
	self  string
	peers map[string]*url.URL
}

func parseBrowserCluster(self, raw string) (*browserCluster, error) {
	if self == "" && raw == "" {
		return nil, nil
	}
	var entries map[string]string
	bad := errors.New("invalid Browser Agent cluster configuration")
	if !browserNodeName.MatchString(self) || json.Unmarshal([]byte(raw), &entries) != nil || len(entries) < 2 || entries[self] == "" {
		return nil, bad
	}
	cluster := &browserCluster{self: self, peers: make(map[string]*url.URL)}
	seen := map[string]bool{}
	for id, address := range entries {
		u, err := url.Parse(address)
		if err != nil || !browserNodeName.MatchString(id) || u.Scheme != "https" || u.Hostname() == "" ||
			u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" || seen[strings.ToLower(u.Host)] {
			return nil, bad
		}
		seen[strings.ToLower(u.Host)] = true
		cluster.peers[id] = u
	}
	return cluster, nil
}

func (s *BrowserAgentService) configureCluster() error {
	cluster, err := parseBrowserCluster(os.Getenv("BROWSER_AGENT_NODE"), os.Getenv("BROWSER_AGENT_PEERS"))
	if err != nil {
		return err
	}
	if cluster != nil && len(s.identityHashKey) < 32 {
		return errors.New("browser agent cluster requires a shared identity key")
	}
	s.cluster = cluster
	return nil
}

// The advisory lock and publication share the very same database session.
// Only the configured node name, never a network destination, comes from SQL.
func (s *BrowserAgentService) publishRegistryNode(ctx context.Context, conn *sql.Conn) error {
	if s.cluster == nil {
		return nil
	}
	var name string
	return conn.QueryRowContext(ctx, "SELECT set_config('application_name', $1, false)", "sub2api-ba/"+s.cluster.self).Scan(&name)
}

func (s *BrowserAgentService) Clustered() bool {
	return s != nil && s.cluster != nil
}

// BrowserOwner resolves the current lease on every ingress. No cached destination
// survives an election. A nil destination means dispatch in this process.
func (s *BrowserAgentService) BrowserOwner(ctx context.Context) (*url.URL, error) {
	if !s.Clustered() {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var label string
	err := s.db.QueryRowContext(ctx, `SELECT a.application_name
FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid AND a.datid=l.database
WHERE l.locktype='advisory' AND l.classid=1937072741 AND l.objid=42004
  AND l.objsubid=2 AND l.granted AND a.datname=current_database()`).Scan(&label)
	if err != nil {
		return nil, err
	}
	id, ok := strings.CutPrefix(label, "sub2api-ba/")
	target := s.cluster.peers[id]
	if !ok || target == nil {
		return nil, errors.New("browser agent owner is not a configured peer")
	}
	if id == s.cluster.self {
		if s.ownerLost.Load() {
			return nil, errors.New("browser agent owner is reconciling")
		}
		return nil, nil
	}
	copyURL := *target
	return &copyURL, nil
}
