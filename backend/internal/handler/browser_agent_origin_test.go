package handler

import (
	"net/http/httptest"
	"testing"
)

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
