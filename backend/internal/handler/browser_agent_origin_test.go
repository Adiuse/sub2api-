package handler

import (
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestBrowserAgentConnectionLimiterBoundsGlobalAndPerIPSessions(t *testing.T) {
	limiter := newBrowserAgentConnectionLimiter()
	releases := make([]func(), 0, maxBrowserAgentConnectionsPerIP)
	for i := 0; i < maxBrowserAgentConnectionsPerIP; i++ {
		release, ok := limiter.acquire("192.0.2.10")
		if !ok {
			t.Fatalf("connection %d unexpectedly rejected", i)
		}
		releases = append(releases, release)
	}
	if _, ok := limiter.acquire("192.0.2.10"); ok {
		t.Fatal("per-IP connection limit was not enforced")
	}
	releases[0]()
	if release, ok := limiter.acquire("192.0.2.10"); !ok {
		t.Fatal("released per-IP slot was not reusable")
	} else {
		release()
	}
	for _, release := range releases {
		release()
	}
	globalReleases := make([]func(), 0, maxBrowserAgentConnections)
	for i := 0; i < maxBrowserAgentConnections; i++ {
		release, ok := limiter.acquire("198.51.100." + strconv.Itoa(i%250+1) + "-" + strconv.Itoa(i))
		if !ok {
			t.Fatalf("global connection %d unexpectedly rejected", i)
		}
		globalReleases = append(globalReleases, release)
	}
	if _, ok := limiter.acquire("203.0.113.1"); ok {
		t.Fatal("global connection limit was not enforced")
	}
	for _, release := range globalReleases {
		release()
	}
}

func TestBrowserAgentOrigin(t *testing.T) {
	req := httptest.NewRequest("GET", "https://gateway.example/browser-agent/connect", nil)
	if !browserAgentUpgrader.CheckOrigin(req) {
		t.Fatal("native client rejected")
	}
	for _, origin := range []string{"", "null", "http://gateway.example", "https://other.example", "https://gateway.example/path", "https://gateway.example?query", "https://user@gateway.example"} {
		req.Header.Set("Origin", origin)
		if browserAgentUpgrader.CheckOrigin(req) {
			t.Fatal("invalid origin accepted")
		}
	}
	req.Header.Set("Origin", "https://gateway.example")
	if !browserAgentUpgrader.CheckOrigin(req) {
		t.Fatal("same origin rejected")
	}
	req.Header.Add("Origin", "https://other.example")
	if browserAgentUpgrader.CheckOrigin(req) {
		t.Fatal("ambiguous origin accepted")
	}
}
