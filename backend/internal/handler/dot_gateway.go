package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/dotconnector"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func dotGatewayGrant(c *gin.Context) (service.DotGatewayGrant, bool) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	if !chatgptbrowseragent.DotUIProbeEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "dot_gateway_disabled"})
		return service.DotGatewayGrant{}, false
	}
	if c.Request.URL.RawQuery != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return service.DotGatewayGrant{}, false
	}
	key, _ := middleware.GetAPIKeyFromContext(c)
	grant, err := service.ResolveDotGatewayGrant(c.Request.Context(), key)
	if err != nil {
		slog.InfoContext(c.Request.Context(), "dot_gateway_access_denied", "component", "audit.dot_connector", "reason", "grant")
		c.JSON(http.StatusForbidden, gin.H{"error": "not_authorized"})
		return service.DotGatewayGrant{}, false
	}
	return grant, true
}

// ListPinnedDotTargets returns only operator-configured destinations, not
// discovery of upstream Dot rooms. No identities or conversation contents
// from ChatGPT are returned. The current binding must belong to this caller.
func (h *OpenAIGatewayHandler) ListPinnedDotTargets(c *gin.Context) {
	grant, ok := dotGatewayGrant(c)
	if !ok {
		return
	}
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	if agent.CheckDotGatewayAccount(c.Request.Context(), grant) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	status, err := agent.Status(c.Request.Context(), grant.AccountID, grant.AdminID)
	if err != nil || status == nil || !status.Online || status.Status != "active" || agent.CheckDotGatewayAccount(c.Request.Context(), grant) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"account_id": strconv.FormatInt(grant.AccountID, 10), "dot_ids": grant.DotIDs, "source": "operator_configured", "room_verified": false})
}

// ProbePinnedDotUI reuses the already-authenticated Browser Agent, with an
// additional explicit key, owner, account and Dot allowlist. It is not a
// model request and never schedules a different account or sends a message.
func (h *OpenAIGatewayHandler) ProbePinnedDotUI(c *gin.Context) {
	grant, ok := dotGatewayGrant(c)
	if !ok {
		return
	}
	if c.ContentType() != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "expected_json"})
		return
	}
	r := http.MaxBytesReader(c.Writer, c.Request.Body, 512)
	defer func() { _ = r.Close() }()
	body, err := io.ReadAll(r)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	target, err := chatgptbrowseragent.ValidateDotUIProbe(body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !grant.Allows(target.DotID) {
		slog.InfoContext(c.Request.Context(), "dot_gateway_access_denied", "component", "audit.dot_connector", "reason", "target")
		c.JSON(http.StatusForbidden, gin.H{"error": "not_authorized"})
		return
	}
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	if agent.CheckDotGatewayAccount(c.Request.Context(), grant) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	result, err := agent.ProbeGrantedDotUI(c.Request.Context(), grant, body)
	if err != nil {
		writeDotProbeError(c, err)
		return
	}
	if agent.CheckDotGatewayAccount(c.Request.Context(), grant) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	c.JSON(http.StatusOK, result)
}

// The gateway never exposes raw upstream errors or automatically retries.
func writeDotProbeError(c *gin.Context, err error) {
	status := http.StatusConflict
	code := "dot_ui_unavailable_or_unverified"
	var upstream *chatgptweb.UpstreamError
	switch {
	case errors.As(err, &upstream) && upstream.StatusCode == http.StatusTooManyRequests:
		status, code = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, dotconnector.ErrReadHeld):
		status, code = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, service.ErrDotProbeCooldown):
		status, code = http.StatusTooManyRequests, "dot_probe_cooldown"
		c.Header("Retry-After", "10")
	case errors.Is(err, chatgptbrowseragent.ErrDotUIBusy):
		status, code = http.StatusTooManyRequests, chatgptbrowseragent.CodeDotUIBusy
		c.Header("Retry-After", "10")
	case errors.Is(err, context.DeadlineExceeded):
		status, code = http.StatusGatewayTimeout, chatgptbrowseragent.CodeDotUITimeout
	case errors.Is(err, chatgptbrowseragent.ErrDotUIInteractionRequired):
		code = chatgptbrowseragent.CodeDotUIInteraction
	}
	c.JSON(status, gin.H{"error": code})
}
