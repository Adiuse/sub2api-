package handler

import (
	"net/http/httptest"
	"testing"
)

func TestBrowserClusterRoutes(t *testing.T) {
	for _, path := range []string{"/v1/models", "/v1/chat/completions", "/v1/responses", "/responses"} {
		r := httptest.NewRequest("GET", path, nil)
		if browserClusterRequest(r) {
			t.Fatal("ordinary request relayed")
		}
		r.Header.Set("X-ChatGPT-Web-Transport", "true")
		r.Header.Set("X-ChatGPT-Web-Models", "true")
		if !browserClusterRequest(r) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/browser-agent/connect", "/api/v1/admin/accounts/browser-agent/new", "/api/v1/admin/accounts/23/browser-agent/confirm"} {
		if !browserClusterRequest(httptest.NewRequest("GET", path, nil)) {
			t.Fatal(path)
		}
	}
}
