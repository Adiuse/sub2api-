package service

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dotidentity"
)

// DotGatewayGrant is a server-side, opt-in allowlist for READ-ONLY UI access.
// It never grants access to a room, a message, the model pool or admin APIs.
// Entries are keyID:adminID:accountID:dotID separated by commas. IDs are
// database IDs, not credentials. The existing API key middleware still
// authenticates the key and installs the account pin.
type DotGatewayGrant struct {
	AccountID int64
	AdminID   int64
	GroupID   int64
	DotIDs    []string
}

func parseDotGrantID(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == s
}

func resolveDotGatewayGrant(raw string, ctx context.Context, key *APIKey) (DotGatewayGrant, error) {
	var grant DotGatewayGrant
	deny := errors.New("Dot gateway access is not configured for this key")
	pin, pinned := PinnedBrowserAccount(ctx)
	if len(raw) == 0 || len(raw) > 16384 || !pinned || pin <= 0 ||
		key == nil || key.ID <= 0 || key.User == nil || key.UserID != key.User.ID ||
		key.UserID <= 0 || !key.User.IsAdmin() || !key.User.IsActive() ||
		key.GroupID == nil || key.Group == nil || key.Group.ID != *key.GroupID ||
		key.Group.Platform != PlatformOpenAI || !key.Group.IsActive() || key.Group.RequireOAuthOnly || !key.IsActive() || key.IsExpired() || key.IsQuotaExhausted() {
		return grant, deny
	}
	entries := strings.Split(raw, ",")
	if len(entries) > 64 {
		return grant, deny
	}
	type binding struct{ admin, account int64 }
	bindings := map[int64]binding{}
	seen := map[string]bool{}
	counts := map[int64]int{}
	for _, entry := range entries {
		parts := strings.Split(entry, ":")
		if len(parts) != 4 {
			return DotGatewayGrant{}, deny
		}
		k, okK := parseDotGrantID(parts[0])
		a, okA := parseDotGrantID(parts[1])
		p, okP := parseDotGrantID(parts[2])
		if !okK || !okA || !okP || !dotidentity.Valid(parts[3]) || seen[entry] {
			return DotGatewayGrant{}, deny
		}
		seen[entry] = true
		counts[k]++
		if counts[k] > 16 {
			return DotGatewayGrant{}, deny
		}
		if b, exists := bindings[k]; exists && (b.admin != a || b.account != p) {
			return DotGatewayGrant{}, deny
		}
		bindings[k] = binding{a, p}
		if k != key.ID {
			continue
		}
		if a != key.UserID || p != pin {
			return DotGatewayGrant{}, deny
		}
		grant.AccountID, grant.AdminID, grant.GroupID = p, a, *key.GroupID
		grant.DotIDs = append(grant.DotIDs, parts[3])
	}
	if len(grant.DotIDs) == 0 {
		return DotGatewayGrant{}, deny
	}
	return grant, nil
}

func ResolveDotGatewayGrant(ctx context.Context, key *APIKey) (DotGatewayGrant, error) {
	return resolveDotGatewayGrant(os.Getenv("BROWSER_AGENT_DOT_GATEWAY_GRANTS"), ctx, key)
}

func (g DotGatewayGrant) Allows(dotID string) bool {
	for _, id := range g.DotIDs {
		if id == dotID {
			return true
		}
	}
	return false
}

// CheckDotGatewayAccount preserves the existing account eligibility and
// membership checks without invoking the pool scheduler or choosing a peer.
// It is used immediately before and after the read-only UI dispatch.
func (s *BrowserAgentService) CheckDotGatewayAccount(ctx context.Context, grant DotGatewayGrant) error {
	deny := errors.New("pinned Dot account is unavailable")
	if s == nil || s.accountRepo == nil || grant.AccountID <= 0 || grant.AdminID <= 0 || grant.GroupID <= 0 || s.ownerLost.Load() {
		return deny
	}
	pin, pinned := PinnedBrowserAccount(ctx)
	if !pinned || pin != grant.AccountID {
		return deny
	}
	return s.checkDotAccount(ctx, grant.AccountID, grant.AdminID, &grant.GroupID)
}

// CheckDotAdminAccount applies the same eligibility gate to the Admin probe.
// The Admin path is owner-scoped but has no gateway API key scheduling group.
func (s *BrowserAgentService) CheckDotAdminAccount(ctx context.Context, accountID, adminID int64) error {
	return s.checkDotAccount(ctx, accountID, adminID, nil)
}

func (s *BrowserAgentService) checkDotAccount(ctx context.Context, accountID, adminID int64, groupID *int64) error {
	deny := errors.New("pinned Dot account is unavailable")
	if s == nil || s.accountRepo == nil || accountID <= 0 || adminID <= 0 || s.ownerLost.Load() {
		return deny
	}
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil || account == nil || account.ID != accountID || account.Platform != PlatformOpenAI || account.IsShadow() ||
		(groupID != nil && !account.matchesSchedulingGroup(groupID)) || !account.IsSchedulable() || !account.browserPairingAllowed(adminID) {
		return deny
	}
	return nil
}
