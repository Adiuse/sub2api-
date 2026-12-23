package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dotconnector"
	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

var ErrDotProbeCooldown = dotconnector.ErrProbeCooldown

// ProbeDotUI is intentionally outside model dispatch and the account pool.
// The requesting authenticated administrator must own the existing pairing.
// It navigates one disposable tab; there is no message send or feed scraping.
func (s *BrowserAgentService) ProbeDotUI(ctx context.Context, accountID, adminID int64, body []byte) (chatgptbrowseragent.DotUIProbeResult, error) {
	return s.probeDotUI(ctx, accountID, adminID, nil, body)
}

// ProbeGrantedDotUI retains the authenticated gateway's group and explicit
// target grant inside the service, including the final pre-dispatch check.
func (s *BrowserAgentService) ProbeGrantedDotUI(ctx context.Context, grant DotGatewayGrant, body []byte) (chatgptbrowseragent.DotUIProbeResult, error) {
	return s.probeDotUI(ctx, grant.AccountID, grant.AdminID, &grant, body)
}

func (s *BrowserAgentService) probeDotUI(ctx context.Context, accountID, adminID int64, grant *DotGatewayGrant, body []byte) (out chatgptbrowseragent.DotUIProbeResult, resultErr error) {
	started := time.Now()
	stage := "admission"
	defer func() {
		code := chatgptbrowseragent.DotUIErrorCode(resultErr)
		if errors.Is(resultErr, ErrDotProbeCooldown) {
			code = "dot_probe_cooldown"
		}
		if resultErr != nil && code == "" {
			code = "unavailable_or_unverified"
		}
		slog.InfoContext(ctx, "dot_probe_finished", "component", "audit.dot_connector", "account_id", accountID, "stage", stage, "code", code, "duration_ms", time.Since(started).Milliseconds(), "ok", resultErr == nil)
	}()
	if !chatgptbrowseragent.DotUIProbeEnabled() || s == nil || accountID <= 0 || adminID <= 0 {
		return out, errors.New("dot UI probe unavailable")
	}
	target, err := chatgptbrowseragent.ValidateDotUIProbe(body)
	if err != nil {
		return out, err
	}
	if grant != nil && !grant.Allows(target.DotID) {
		return out, errors.New("dot target is not authorized")
	}
	checkAccount := func(ctx context.Context) error {
		if grant != nil {
			return s.CheckDotGatewayAccount(ctx, *grant)
		}
		return s.CheckDotAdminAccount(ctx, accountID, adminID)
	}
	ctx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return out, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if err := checkAccount(ctx); err != nil {
		return out, err
	}
	status, err := s.Status(ctx, accountID, adminID)
	if err != nil || status == nil || !status.Online || status.Status != "active" {
		return out, errBrowserAgentOffline
	}
	s.mu.RLock()
	session := s.sessions[accountID]
	current := browserSessionAvailable(session) && session.adminID == adminID && session.agentID == status.AgentID && session.profileID == status.ProfileID && !session.revoked.Load() && !s.ownerLost.Load()
	s.mu.RUnlock()
	if !current {
		return out, errBrowserAgentOffline
	}
	// Persist the account-scoped hold across connection replacement and
	// Gateway restarts. No fallback or automatic retry.
	if err = dotconnector.ReserveProbeHold(ctx, s.db, accountID, adminID, session.agentID, session.profileID); err != nil {
		return out, err
	}
	if err = checkAccount(ctx); err != nil {
		return out, err
	}
	s.mu.RLock()
	current = s.sessions[accountID] == session && browserSessionAvailable(session) && !session.revoked.Load() && !s.ownerLost.Load()
	s.mu.RUnlock()
	if !current {
		return out, errBrowserAgentOffline
	}
	stage = "browser_dispatch"
	var response bytes.Buffer
	responseStatus := 0
	err = session.execute(ctx, chatgptbrowseragent.OperationDotUIProbe, body, func(e chatgptbrowseragent.ResponseEvent) error {
		switch e.Type {
		case "headers":
			responseStatus = e.Status
		case "chunk":
			if response.Len()+len(e.Data) > chatgptbrowseragent.ResponseLimit(chatgptbrowseragent.OperationDotUIProbe) {
				return chatgptbrowseragent.ErrResponseTooLarge
			}
			_, _ = response.WriteString(e.Data)
		default:
			return chatgptbrowseragent.ErrUnsupportedUpstream
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	stage = "response_schema"
	if responseStatus != http.StatusOK || !strictjson.Object(response.Bytes()) {
		return out, chatgptbrowseragent.ErrUnsupportedUpstream
	}
	var fields map[string]json.RawMessage
	expectedFields := 6
	if target.IncludeUIEvidence {
		expectedFields++
	}
	if err = json.Unmarshal(response.Bytes(), &fields); err != nil || len(fields) != expectedFields || fields["dot_id"] == nil || (target.IncludeUIEvidence != (fields["ui_evidence"] != nil)) || string(fields["room_verified"]) != "false" || string(fields["delivery_verified"]) != "false" || string(fields["page_ready"]) != "true" || string(fields["composer_available"]) != "true" || (string(fields["draft_present"]) != "true" && string(fields["draft_present"]) != "false") {
		return chatgptbrowseragent.DotUIProbeResult{}, chatgptbrowseragent.ErrDotUIUnavailable
	}
	if err = json.Unmarshal(response.Bytes(), &out); err != nil || out.DotID != target.DotID || target.IncludeUIEvidence != (out.UIEvidence != nil) || (out.UIEvidence != nil && !out.UIEvidence.Valid()) {
		return chatgptbrowseragent.DotUIProbeResult{}, chatgptbrowseragent.ErrDotUIUnavailable
	}

	stage = "binding_recheck"
	// Never return evidence from a stale or revoked connection.
	status, err = s.Status(ctx, accountID, adminID)
	s.mu.RLock()
	current = s.sessions[accountID] == session && browserSessionAvailable(session) && !session.revoked.Load() && !s.ownerLost.Load()
	s.mu.RUnlock()
	if err != nil || status == nil || !status.Online || status.Status != "active" || status.AgentID != session.agentID || status.ProfileID != session.profileID || !current {
		return chatgptbrowseragent.DotUIProbeResult{}, errBrowserAgentOffline
	}
	if err = checkAccount(ctx); err != nil {
		return chatgptbrowseragent.DotUIProbeResult{}, err
	}
	stage = "complete"
	return out, nil
}
