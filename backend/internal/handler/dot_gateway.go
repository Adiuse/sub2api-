package handler

import (
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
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
	if err != nil || status == nil || !status.Online || status.Status != "active" {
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
	defer r.Close()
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
	result, err := agent.ProbeDotUI(c.Request.Context(), grant.AccountID, grant.AdminID, body)
	if err != nil || agent.CheckDotGatewayAccount(c.Request.Context(), grant) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_ui_unavailable_or_unverified"})
		return
	}
	c.JSON(http.StatusOK, result)
}
