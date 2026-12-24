package handler

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	maxBrowserAgentConnections      = 512
	maxBrowserAgentConnectionsPerIP = 16
)

type browserAgentConnectionLimiter struct {
	mu     sync.Mutex
	active int
	byIP   map[string]int
}

func newBrowserAgentConnectionLimiter() *browserAgentConnectionLimiter {
	return &browserAgentConnectionLimiter{byIP: make(map[string]int)}
}

func (l *browserAgentConnectionLimiter) acquire(ip string) (func(), bool) {
	if l == nil {
		return nil, false
	}
	if ip == "" {
		ip = "unknown"
	}
	l.mu.Lock()
	if l.active >= maxBrowserAgentConnections || l.byIP[ip] >= maxBrowserAgentConnectionsPerIP {
		l.mu.Unlock()
		return nil, false
	}
	l.active++
	l.byIP[ip]++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.active--
			l.byIP[ip]--
			if l.byIP[ip] <= 0 {
				delete(l.byIP, ip)
			}
			l.mu.Unlock()
		})
	}, true
}

var browserAgentConnections = newBrowserAgentConnectionLimiter()

func browserAgentConnectionIP(request *http.Request, cfg *config.Config) string {
	if request == nil {
		return "unknown"
	}
	if browserAgentTrustedProxy(request, cfg) {
		forwarded := strings.Split(request.Header.Get("X-Forwarded-For"), ",")
		if len(forwarded) > 0 {
			if ip := net.ParseIP(strings.TrimSpace(forwarded[0])); ip != nil {
				return ip.String()
			}
		}
		if ip := net.ParseIP(strings.TrimSpace(request.Header.Get("X-Real-IP"))); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = strings.Trim(request.RemoteAddr, "[]")
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return "unknown"
}

var browserAgentUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(request *http.Request) bool {
		origins := request.Header.Values("Origin")
		if len(origins) == 0 {
			// The native Agent does not send an Origin header. Pairing/device
			// credentials, not browser cookies, authenticate this endpoint.
			return true
		}
		if len(origins) != 1 {
			return false
		}
		parsed, err := url.Parse(origins[0])
		return err == nil && parsed.Scheme == "https" && parsed.User == nil && parsed.Host != "" &&
			parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" && !parsed.ForceQuery &&
			strings.EqualFold(parsed.Host, request.Host)
	},
}

type createBrowserAgentPairingRequest struct {
	ProfileID string                             `json:"profile_id" binding:"required"`
	Settings  chatgptbrowseragent.LaunchSettings `json:"settings"`
}

type confirmBrowserAgentIdentityRequest struct {
	IdentityFingerprint string `json:"identity_fingerprint" binding:"required"`
}

func browserAgentAdminID(c *gin.Context) (int64, error) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		return 0, errors.New("authenticated administrator identity is unavailable")
	}
	return subject.UserID, nil
}

func (h *OpenAIGatewayHandler) browserAgentService(c *gin.Context) *service.BrowserAgentService {
	if h == nil || h.gatewayService == nil || h.gatewayService.BrowserAgent() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "service_unavailable", "message": "ChatGPT Browser Agent service is not configured"}})
		return nil
	}
	return h.gatewayService.BrowserAgent()
}

func browserAgentAccountID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid account ID")
	}
	return id, nil
}

// CreateBrowserAgentPairing issues a short-lived, single-use pairing code.
// The raw code is returned once and is never persisted.
func (h *OpenAIGatewayHandler) CreateBrowserAgentPairing(c *gin.Context) {
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	accountID, err := browserAgentAccountID(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return
	}
	var request createBrowserAgentPairingRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "profile_id is required"}})
		return
	}
	adminID, err := browserAgentAdminID(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "unauthorized", "message": err.Error()}})
		return
	}
	pairing, err := agent.CreatePairing(c.Request.Context(), accountID, request.ProfileID, adminID, request.Settings)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "browser_agent_pairing_error", "message": err.Error()}})
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"pairing_code": pairing.Code,
		"profile_id":   pairing.ProfileID,
		"expires_at":   pairing.ExpiresAt,
		"one_time":     true,
	})
}

// ProbeBrowserAgentDotUI is an explicit, opt-in administrator inspection.
// It never sends ChatGPT content or exposes an arbitrary CDP command.
func (h *OpenAIGatewayHandler) ProbeBrowserAgentDotUI(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	if c.Request.URL.RawQuery != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !chatgptbrowseragent.DotUIProbeEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "dot_ui_probe_disabled"})
		return
	}
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	accountID, err := browserAgentAccountID(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_account"})
		return
	}
	adminID, err := browserAgentAdminID(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	r := http.MaxBytesReader(c.Writer, c.Request.Body, 512)
	defer func() { _ = r.Close() }()
	if c.ContentType() != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "expected_json"})
		return
	}
	body, err := io.ReadAll(r)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if _, err = chatgptbrowseragent.ValidateDotUIProbe(body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_dot_id"})
		return
	}
	if agent.CheckDotAdminAccount(c.Request.Context(), accountID, adminID) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	out, err := agent.ProbeDotUI(c.Request.Context(), accountID, adminID, body)
	if err != nil {
		writeDotProbeError(c, err)
		return
	}
	if agent.CheckDotAdminAccount(c.Request.Context(), accountID, adminID) != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "dot_binding_unavailable"})
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *OpenAIGatewayHandler) GetBrowserAgentStatus(c *gin.Context) {
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	accountID, err := browserAgentAccountID(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return
	}
	adminID, err := browserAgentAdminID(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "unauthorized", "message": err.Error()}})
		return
	}
	status, err := agent.Status(c.Request.Context(), accountID, adminID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "browser_agent_status_error", "message": "could not read Browser Agent status"}})
		return
	}
	if status == nil {
		c.JSON(http.StatusOK, gin.H{"connected": false, "agent": nil})
		return
	}
	if h.cfg != nil && h.cfg.Gateway.BrowserAgentLocalToolsEnabled {
		for _, pinned := range h.cfg.Gateway.BrowserAgentAccountPins {
			if pinned == accountID {
				status.LocalToolsEnabled = true
				break
			}
		}
	}
	status.DotUIProbeEnabled = chatgptbrowseragent.DotUIProbeEnabled() && status.Online
	c.JSON(http.StatusOK, gin.H{"connected": status.Online, "agent": status})
}

func (h *OpenAIGatewayHandler) ConfirmBrowserAgentIdentity(c *gin.Context) {
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	accountID, err := browserAgentAccountID(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return
	}
	var request confirmBrowserAgentIdentityRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "identity_fingerprint is required"}})
		return
	}
	adminID, err := browserAgentAdminID(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "unauthorized", "message": err.Error()}})
		return
	}
	if err := agent.ConfirmIdentity(c.Request.Context(), accountID, adminID, request.IdentityFingerprint); err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": gin.H{"type": "browser_agent_identity_confirmation_error", "message": err.Error()}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"confirmed": true})
}

func (h *OpenAIGatewayHandler) RevokeBrowserAgent(c *gin.Context) {
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	accountID, err := browserAgentAccountID(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return
	}
	adminID, err := browserAgentAdminID(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "unauthorized", "message": err.Error()}})
		return
	}
	if err := agent.Revoke(c.Request.Context(), accountID, adminID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "browser_agent_revoke_error", "message": "could not revoke Browser Agent binding"}})
		return
	}
	c.Status(http.StatusNoContent)
}

// BrowserAgentConnect is the authenticated-by-pairing/device-credential WSS
// endpoint. It deliberately sits outside the admin session middleware.
func (h *OpenAIGatewayHandler) BrowserAgentConnect(c *gin.Context) {
	if h == nil || h.gatewayService == nil || h.gatewayService.BrowserAgent() == nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	secure := c.Request.TLS != nil
	if !secure && strings.EqualFold(strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")), "https") {
		secure = browserAgentTrustedProxy(c.Request, h.cfg)
	}
	if !secure {
		host := c.Request.Host
		if parsedHost, _, err := net.SplitHostPort(host); err == nil {
			host = parsedHost
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		peer, _, splitErr := net.SplitHostPort(c.Request.RemoteAddr)
		if splitErr != nil || !net.ParseIP(peer).IsLoopback() || (!strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback())) {
			c.JSON(http.StatusUpgradeRequired, gin.H{"error": "Browser Agent connections require WSS"})
			return
		}
	}
	releaseConnection, allowed := browserAgentConnections.acquire(browserAgentConnectionIP(c.Request, h.cfg))
	if !allowed {
		c.Header("Retry-After", "5")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many Browser Agent connections"})
		return
	}
	defer releaseConnection()
	conn, err := browserAgentUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	// ServeConnection owns error framing and serializes active writes before closing.
	_ = h.gatewayService.BrowserAgent().ServeConnection(ctx, conn)
}

func browserAgentTrustedProxy(request *http.Request, cfg *config.Config) bool {
	if request == nil || cfg == nil || len(cfg.Server.TrustedProxies) == 0 {
		return false
	}
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = strings.Trim(request.RemoteAddr, "[]")
	}
	remoteIP := net.ParseIP(host)
	if remoteIP == nil {
		return false
	}
	for _, entry := range cfg.Server.TrustedProxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			_, network, parseErr := net.ParseCIDR(entry)
			if parseErr == nil && network.Contains(remoteIP) {
				return true
			}
			continue
		}
		if trustedIP := net.ParseIP(entry); trustedIP != nil && trustedIP.Equal(remoteIP) {
			return true
		}
	}
	return false
}

// NewBrowserAccount provisions an unpaired pool entry without a bearer token.
func (h *OpenAIGatewayHandler) NewBrowserAccount(c *gin.Context) {
	agent := h.browserAgentService(c)
	if agent == nil {
		return
	}
	admin, err := browserAgentAdminID(c)
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	var req struct {
		Name    string `json:"name"`
		GroupID int64  `json:"group_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if localDecode(c, &req) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	id, err := agent.NewBrowserAccount(c.Request.Context(), admin, req.GroupID, req.Name)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "Check the account name, active OpenAI group and Browser Agent configuration."}})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id})
}
