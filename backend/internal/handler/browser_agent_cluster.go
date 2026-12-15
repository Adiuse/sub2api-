package handler

import (
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

var agentAdminPath = regexp.MustCompile(`^/api/v1/admin/accounts/([1-9][0-9]*/browser-agent(/(pairing|confirm))?|browser-agent/new)$`)

func browserClusterRequest(r *http.Request) bool {
	switch r.URL.Path {
	case "/browser-agent/connect":
		return r.Method == http.MethodGet
	case "/v1/models", "/models":
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-ChatGPT-Web-Models")), "true")
	case "/v1/chat/completions", "/chat/completions", "/v1/responses", "/responses":
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-ChatGPT-Web-Transport")), "true")
	default:
		return agentAdminPath.MatchString(r.URL.Path)
	}
}

var browserPeerTransport = &http.Transport{
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   5 * time.Second,
	ResponseHeaderTimeout: 5 * time.Minute,
	MaxConnsPerHost:       1024,
	IdleConnTimeout:       60 * time.Second,
	DisableCompression:    true,
}

// Relay before authentication, quota accounting, body reads or upgrades. The
// elected peer executes the ordinary router exactly once, including all auth.
func (h *OpenAIGatewayHandler) BrowserClusterIngress(c *gin.Context) {
	if h == nil || h.gatewayService == nil || !h.gatewayService.BrowserAgent().Clustered() || !browserClusterRequest(c.Request) {
		c.Next()
		return
	}
	target, err := h.gatewayService.BrowserAgent().BrowserOwner(c.Request.Context())
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	const hop = "X-Sub2api-Browser-Hop"
	if target == nil {
		c.Request.Header.Del(hop)
		c.Next()
		return
	}
	c.Abort()
	if c.GetHeader(hop) != "" || c.Request.URL.RawPath != "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if c.Request.URL.Path == "/browser-agent/connect" {
		if c.Request.TLS == nil && !(browserAgentTrustedProxy(c.Request, h.cfg) && strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")) {
			c.Status(http.StatusUpgradeRequired)
			return
		}
		if !browserAgentUpgrader.CheckOrigin(c.Request) {
			c.Status(http.StatusForbidden)
			return
		}
	}
	ip := browserAgentConnectionIP(c.Request, h.cfg)
	proxy := httputil.ReverseProxy{
		Transport: browserPeerTransport, FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Host = p.In.Host
			p.Out.Header.Set(hop, "1")
			p.Out.Header.Del("X-Real-IP")
			p.Out.Header.Set("X-Forwarded-For", ip)
			p.Out.Header.Set("X-Forwarded-Proto", "https")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(c.Writer, c.Request)
}
