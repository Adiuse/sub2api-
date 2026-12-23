package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Only a disposable, explicitly supplied loopback database is allowed. The
// temporary accounts table shadows the real table inside a rolled-back tx.
func TestBrowserAgentHoldTimezoneMigrationPostgres(t *testing.T) {
	raw := os.Getenv("DOT_JOURNAL_TEST_DSN")
	if raw == "" {
		t.Skip("set DOT_JOURNAL_TEST_DSN to an isolated local database named dot_connector_test")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") || u.Path != "/dot_connector_test" {
		t.Fatal("refusing non-disposable database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`SET LOCAL TIME ZONE 'Asia/Shanghai';
CREATE TEMP TABLE accounts(id bigint primary key, temp_unschedulable_until timestamptz, temp_unschedulable_reason text, updated_at timestamptz, deleted_at timestamptz) ON COMMIT DROP;
INSERT INTO accounts VALUES
 (1,'9999-12-31 23:59:59+00','browser_agent:unpaired','2020-01-01+00',NULL),
 (2,'9999-12-31 23:59:59+00','browser_agent:{"state":"offline","previous_reason":"manual"}','2020-01-01+00',NULL),
 (3,'9999-12-31 23:59:59+00','manual','2020-01-01+00',NULL),
 (4,'2028-01-01+00','browser_agent:pairing_pending','2020-01-01+00',NULL),
 (5,'9999-12-31 23:59:59+00','browser_agent:unpaired','2020-01-01+00','2020-01-01+00');`)
	migration, err := FS.ReadFile("270_browser_agent_hold_timezone.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	old := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	safe := time.Date(9999, 12, 30, 0, 0, 0, 0, time.UTC)
	want := []time.Time{safe, safe, old, time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC), old}
	reasons := []string{"browser_agent:unpaired", `browser_agent:{"state":"offline","previous_reason":"manual"}`, "manual", "browser_agent:pairing_pending", "browser_agent:unpaired"}
	for i, expected := range want {
		var actual, updated time.Time
		var reason string
		if err := tx.QueryRowContext(ctx, "SELECT temp_unschedulable_until,temp_unschedulable_reason,updated_at FROM accounts WHERE id=$1", i+1).Scan(&actual, &reason, &updated); err != nil {
			t.Fatal(err)
		}
		if !actual.Equal(expected) || reason != reasons[i] {
			t.Fatalf("row %d unexpectedly changed: %v %s", i+1, actual, reason)
		}
		if i < 2 {
			local := actual.In(time.FixedZone("Asia/Shanghai", 8*3600))
			if _, err := json.Marshal(&local); err != nil {
				t.Fatal(err)
			}
			if updated.Year() == 2020 {
				t.Fatal("affected row did not get updated timestamp")
			}
		} else if updated.Year() != 2020 {
			t.Fatal("unrelated row updated")
		}
	}
	result, err := tx.ExecContext(ctx, string(migration))
	if err != nil {
		t.Fatal(err)
	}
	n, err := result.RowsAffected()
	if err != nil || n != 0 {
		t.Fatalf("migration not idempotent: %d %v", n, err)
	}
}
