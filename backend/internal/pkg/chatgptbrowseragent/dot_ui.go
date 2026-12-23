package chatgptbrowseragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dotidentity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

// OperationDotUIProbe is a read-only capability probe of a user-selected Dot
// page in the existing authenticated Browser Agent profile. It does not send,
// create a draft, retrieve conversation content, or use a private feed API.
const OperationDotUIProbe OperationID = "dot.ui.probe"
const dotUIResponseLimit = 4096

// The Dot UI capability is independent of model-account availability. A
// page mismatch must not invalidate an otherwise verified model session.
var ErrDotUIUnavailable = errors.New("Dot UI unavailable or unverified")
var ErrDotUIInteractionRequired = errors.New("Dot UI requires user interaction")
var ErrDotUIBusy = errors.New("Dot UI probe already running")

// Dot-specific errors do not imply that the paired account has lost its identity.
const (
	CodeDotUIUnavailable = "dot_ui_unavailable"
	CodeDotUIInteraction = "dot_ui_interaction_required"
	CodeDotUIBusy        = "dot_ui_busy"
	CodeDotUITimeout     = "dot_ui_timeout"
)

func isDotPageErrorCode(code string) bool {
	switch code {
	case CodeDotUIUnavailable, CodeDotUIInteraction, CodeDotUIBusy, CodeDotUITimeout:
		return true
	}
	return false
}

// Do not log arbitrary peer-controlled request identifiers.
func safeDotLogRequestID(id string) string {
	if len(id) != 36 {
		return ""
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return ""
			}
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return id
}

func DotUIErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDotUIInteractionRequired):
		return CodeDotUIInteraction
	case errors.Is(err, ErrDotUIBusy):
		return CodeDotUIBusy
	case errors.Is(err, ErrDotUIUnavailable):
		return CodeDotUIUnavailable
	case errors.Is(err, context.DeadlineExceeded):
		return CodeDotUITimeout
	default:
		return ""
	}
}

// Independent opt-in must be enabled on both the established Gateway and
// local Browser Agent; it does not change account entitlement.
func DotUIProbeEnabled() bool { return os.Getenv("BROWSER_AGENT_DOT_UI_PROBE_ENABLED") == "1" }

type DotUIProbeRequest struct {
	DotID             string `json:"dot_id"`
	IncludeUIEvidence bool   `json:"include_ui_evidence,omitempty"`
}

type DotUIProbeResult struct {
	DotID             string         `json:"dot_id"`
	PageReady         bool           `json:"page_ready"`
	ComposerAvailable bool           `json:"composer_available"`
	DraftPresent      bool           `json:"draft_present"`
	RoomVerified      bool           `json:"room_verified"`
	DeliveryVerified  bool           `json:"delivery_verified"`
	UIEvidence        *DotUIEvidence `json:"ui_evidence,omitempty"`
}

func ValidateDotUIProbe(body []byte) (DotUIProbeRequest, error) {
	var p DotUIProbeRequest
	if len(body) == 0 || len(body) > 512 || !strictjson.Object(body) {
		return p, errors.New("invalid Dot UI probe request")
	}
	// Reject aliases such as DOT_ID or null before typed decoding. The
	// same exact field is used by gateway authorization and Agent dispatch.
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields["dot_id"] == nil ||
		(len(fields) != 1 && (len(fields) != 2 || string(fields["include_ui_evidence"]) != "true")) {
		return p, errors.New("invalid Dot UI probe request")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil || d.Decode(new(any)) != io.EOF || !dotidentity.Valid(p.DotID) {
		return DotUIProbeRequest{}, errors.New("invalid Dot UI probe request")
	}
	return p, nil
}

func dotPageURL(id string) string { return "https://chatgpt.com/dots/" + url.PathEscape(id) }
func isDotPage(raw, id string) bool {
	if !dotidentity.Valid(id) {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "chatgpt.com" && u.User == nil && u.Path == "/dots/"+id && u.EscapedPath() == "/dots/"+id && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Opaque == ""
}

// Inspect only stable, public-facing controls identified in the selected
// Tincan UI selector table (e71638d, extension/send.js:221).
// Attribution: ../dotconnector/TINCAN-NOTICE.txt. No HTML/text/history/credentials are returned.
// A visible composer does NOT identify a room or acknowledge any submission.
// The expected URL is a quoted validated input; nothing from the page is code.
func dotUIProbeExpression(expected string, includeEvidence ...bool) string {
	quoted, _ := json.Marshal(expected)
	evidence := ""
	if len(includeEvidence) == 1 && includeEvidence[0] {
		evidence = dotUIEvidenceExpression
	}
	return `(() => {
const expected = ` + string(quoted) + `;
if (location.href !== expected) return {same:false};
const visible = e => {
  if (!e || !e.isConnected || ![...e.getClientRects()].some(r=>r.width>0 && r.height>0)) return false;
  for (let p=e;p;p=p.parentElement) {
    const css=getComputedStyle(p);
    if (p.hidden || css.visibility==="hidden" || css.visibility==="collapse" || css.display==="none" || css.contentVisibility==="hidden" || Number(css.opacity)===0) return false;
  }
  return true;
};
const interactive = e => visible(e) && !e.closest('[inert], [aria-hidden="true"], [aria-disabled="true"]');
const blocked = [...document.querySelectorAll('dialog[open], [role="dialog"], [role="alertdialog"], #challenge-form, iframe[src*="challenges.cloudflare.com"], [data-testid="login-button"], a[href*="/auth/login"]')].some(visible);
const candidates = [...document.querySelectorAll('div[role="textbox"][aria-label="Message"], div.ProseMirror[contenteditable="true"][aria-label="Message"]')].filter(e => interactive(e) && e.isContentEditable);
const available = candidates.length === 1;
const state = {same:true,ready:document.readyState !== "loading",blocked,available,draft:available && (candidates[0].textContent || "").trim().length > 0};
` + evidence + `
return state;
})()`
}

type dotPageProbe struct {
	Same       bool           `json:"same"`
	Ready      bool           `json:"ready"`
	Blocked    bool           `json:"blocked"`
	Available  bool           `json:"available"`
	Draft      bool           `json:"draft"`
	UIEvidence *DotUIEvidence `json:"ui_evidence,omitempty"`
}

func (a *Agent) executeDotUIProbe(ctx context.Context, request OperationRequest, emit func(ResponseEvent) error) (resultErr error) {
	start := time.Now()
	defer func() {
		// WSS request identifiers are generated by the Gateway; log only fixed codes and numeric scope.
		code := DotUIErrorCode(resultErr)
		if resultErr != nil && code == "" {
			code = "operation_failed"
		}
		slog.InfoContext(ctx, "dot_ui_probe_finished", "request_id", safeDotLogRequestID(request.Scope.Request), "account_id", request.AccountID, "code", code, "ok", resultErr == nil, "duration_ms", time.Since(start).Milliseconds())
	}()
	if !DotUIProbeEnabled() {
		return errors.New("Dot UI probe disabled")
	}
	p, err := ValidateDotUIProbe(request.Body)
	if err != nil {
		return err
	}
	if a == nil || a.cdp == nil || request.AccountID <= 0 || request.ProfileID != a.config.Profile || request.Scope.Account != request.AccountID || request.Scope.Profile != request.ProfileID || request.Scope.Agent == "" || request.Scope.Request == "" {
		return ErrIdentityNotBound
	}
	if !a.dotUIMu.TryLock() {
		return ErrDotUIBusy
	}
	defer a.dotUIMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	// Reuse the existing identity gate. No new token retrieval, login or
	// authentication path is introduced.
	if err = a.ensureBoundIdentity(ctx, request.AccountID, request.ProfileID); err != nil {
		return err
	}
	probe, err := a.probeDotPage(ctx, p.DotID, p.IncludeUIEvidence)
	if err != nil {
		return err
	}
	if err = a.ensureBoundIdentity(ctx, request.AccountID, request.ProfileID); err != nil {
		return err
	}
	out, err := json.Marshal(DotUIProbeResult{DotID: p.DotID, PageReady: probe.Ready, ComposerAvailable: probe.Available, DraftPresent: probe.Draft, UIEvidence: probe.UIEvidence})
	if err != nil {
		return err
	}
	if err = emit(ResponseEvent{Type: "headers", Status: http.StatusOK, Headers: map[string]string{"content-type": "application/json"}}); err != nil {
		return err
	}
	return emit(ResponseEvent{Type: "chunk", Data: string(out)})
}

func (a *Agent) probeDotPage(ctx context.Context, id string, includeEvidence ...bool) (result dotPageProbe, resultErr error) {
	defer func() {
		if errors.Is(resultErr, ErrDotUIUnavailable) && ctx.Err() != nil {
			resultErr = ctx.Err()
		}
	}()
	wantEvidence := len(includeEvidence) == 1 && includeEvidence[0]
	if a == nil || a.cdp == nil || !dotidentity.Valid(id) {
		return dotPageProbe{}, ErrDotUIUnavailable
	}
	expected := dotPageURL(id)
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := a.cdp.command(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "background": true}, &target); err != nil || target.TargetID == "" {
		return dotPageProbe{}, ErrDotUIUnavailable
	}
	// Close only our disposable target, never existing user tabs. No
	// fingerprint spoofing, new profile, or global browser settings changes.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := a.closeDotTarget(cleanup, target.TargetID); err != nil {
			// A successful closeTarget response alone means the close was
			// accepted, not that the asynchronous target destruction finished.
			slog.WarnContext(cleanup, "dot_ui_probe_cleanup_unverified", "code", "dot_ui_cleanup_unverified")
			if resultErr == nil {
				result = dotPageProbe{}
				resultErr = ErrDotUIUnavailable
			}
		}
	}()
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := a.cdp.command(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil || attached.SessionID == "" {
		return dotPageProbe{}, ErrDotUIUnavailable
	}
	session := attached.SessionID
	for _, method := range []string{"Page.enable", "Runtime.enable"} {
		if err := a.cdp.command(ctx, session, method, map[string]any{}, nil); err != nil {
			return dotPageProbe{}, ErrDotUIUnavailable
		}
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := a.cdp.command(ctx, session, "Page.navigate", map[string]any{"url": expected}, &nav); err != nil || nav.ErrorText != "" {
		return dotPageProbe{}, ErrDotUIUnavailable
	}
	timer := time.NewTicker(300 * time.Millisecond)
	defer timer.Stop()
	// Give asynchronously rendered UI a bounded settling window. Three
	// consecutive equal samples, spanning at least 1.2s, are required for
	// diagnostics. Zero candidates still does not prove upstream absence.
	var lastEvidence DotUIEvidence
	var lastDraft bool
	var firstEqual time.Time
	equalSamples := 0
	for {
		var tree struct {
			FrameTree struct {
				Frame struct {
					ID  string `json:"id"`
					URL string `json:"url"`
				} `json:"frame"`
			} `json:"frameTree"`
		}
		if err := a.cdp.command(ctx, session, "Page.getFrameTree", map[string]any{}, &tree); err != nil {
			return dotPageProbe{}, ErrDotUIUnavailable
		}
		frame := tree.FrameTree.Frame
		if frame.URL == "about:blank" {
			equalSamples = 0
		} else {
			if !isDotPage(frame.URL, id) || frame.ID == "" {
				return dotPageProbe{}, ErrDotUIUnavailable
			}
			var world struct {
				ID int64 `json:"executionContextId"`
			}
			if err := a.cdp.command(ctx, session, "Page.createIsolatedWorld", map[string]any{"frameId": frame.ID, "worldName": "sub2api-dot-ui-probe", "grantUniveralAccess": false}, &world); err != nil || world.ID <= 0 {
				return dotPageProbe{}, ErrDotUIUnavailable
			}
			var evaluated struct {
				Result struct {
					Value dotPageProbe `json:"value"`
				} `json:"result"`
				Exception json.RawMessage `json:"exceptionDetails"`
			}
			if err := a.cdp.command(ctx, session, "Runtime.evaluate", map[string]any{"contextId": world.ID, "expression": dotUIProbeExpression(expected, wantEvidence), "returnByValue": true}, &evaluated); err != nil || len(evaluated.Exception) > 0 {
				return dotPageProbe{}, ErrDotUIUnavailable
			}
			state := evaluated.Result.Value
			if !state.Same {
				return dotPageProbe{}, ErrDotUIUnavailable
			}
			if state.Blocked {
				return dotPageProbe{}, ErrDotUIInteractionRequired
			}
			if state.Ready && state.Available {
				if wantEvidence != (state.UIEvidence != nil) || (wantEvidence && !state.UIEvidence.Valid()) {
					return dotPageProbe{}, ErrDotUIUnavailable
				}
				if !wantEvidence {
					return state, nil
				}
				now := time.Now()
				if equalSamples == 0 || lastEvidence != *state.UIEvidence || lastDraft != state.Draft {
					lastEvidence = *state.UIEvidence
					lastDraft = state.Draft
					firstEqual = now
					equalSamples = 1
				} else {
					equalSamples++
				}
				if equalSamples >= 3 && now.Sub(firstEqual) >= 1200*time.Millisecond {
					return state, nil
				}
			} else {
				equalSamples = 0
			}
		}
		select {
		case <-ctx.Done():
			return dotPageProbe{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// Only decode target IDs to verify destruction of our own target. No content,
// title, URL, credential or identity information from other targets is used.
func (a *Agent) closeDotTarget(ctx context.Context, id string) error {
	var closed struct {
		Success bool `json:"success"`
	}
	if err := a.cdp.command(ctx, "", "Target.closeTarget", map[string]any{"targetId": id}, &closed); err != nil || !closed.Success {
		return ErrDotUIUnavailable
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var list struct {
			TargetInfos []struct {
				ID string `json:"targetId"`
			} `json:"targetInfos"`
		}
		if err := a.cdp.command(ctx, "", "Target.getTargets", map[string]any{}, &list); err != nil || list.TargetInfos == nil {
			return ErrDotUIUnavailable
		}
		present := false
		for _, t := range list.TargetInfos {
			if t.ID == "" {
				return ErrDotUIUnavailable
			}
			if t.ID == id {
				present = true
				break
			}
		}
		if !present {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
