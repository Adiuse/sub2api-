package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Browser-only accounts never carry an OAuth token or an upstream API key.
const AccountTypeBrowserAgent = "browser_agent"

func (a *Account) IsBrowserOnly() bool {
	return a != nil && a.Platform == PlatformOpenAI && a.Type == AccountTypeBrowserAgent && !a.IsShadow()
}

func (a *Account) browserPairingAllowed(adminID int64) bool {
	if a == nil || adminID <= 0 {
		return false
	}
	if a.Type == AccountTypeBrowserAgent {
		return a.IsBrowserOnly() && a.GetCredential("browser_owner") == strconv.FormatInt(adminID, 10)
	}
	return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb)
}

// NewBrowserAccount creates a schedulable pool record under an indefinite
// Browser Agent hold. The normal Ready handshake alone releases the hold.
func (s *BrowserAgentService) NewBrowserAccount(ctx context.Context, adminID, groupID int64, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if s == nil || s.db == nil || adminID <= 0 || groupID <= 0 || name == "" || !utf8.ValidString(name) ||
		len(name) > 96 || strings.ContainsAny(name, "\x00\r\n") || len(s.identityHashKey) < 32 {
		return 0, errors.New("invalid browser account or configuration")
	}
	ctx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var eligible int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM groups
WHERE id=$1 AND platform='openai' AND status='active' AND NOT require_oauth_only AND deleted_at IS NULL FOR SHARE`, groupID).Scan(&eligible); err != nil {
		return 0, err
	}
	// Serialize retries of the same administrative action across replicas.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(lower($1::text), $2::bigint))", name, adminID); err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO accounts
(name,platform,type,credentials,extra,concurrency,priority,status,schedulable,
 temp_unschedulable_until,temp_unschedulable_reason,created_at,updated_at)
SELECT $1::text,'openai','browser_agent',jsonb_build_object('browser_owner',$2::text),'{}'::jsonb,
 1,50,'active',true,$3,'browser_agent:unpaired',NOW(),NOW()
WHERE NOT EXISTS (SELECT 1 FROM accounts WHERE type='browser_agent' AND deleted_at IS NULL
 AND credentials->>'browser_owner'=$2::text AND lower(name::text)=lower($1::text))
RETURNING id`, name, strconv.FormatInt(adminID, 10), browserAgentUnavailableUntil).Scan(&id)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO account_groups(account_id,group_id,priority,created_at) VALUES($1,$2,50,NOW())", id, eligible); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}
