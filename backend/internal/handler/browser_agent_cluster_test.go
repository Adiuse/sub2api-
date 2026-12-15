package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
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

func TestBrowserConcurrentPeerRelay(t *testing.T) {
	var count atomic.Int32
	owner := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Header.Get(browserRelayHop) != "1" || r.Header.Get("Authorization") != "Bearer fixture" ||
			r.Header.Get("X-Forwarded-For") != "192.0.2.1" || r.Host != "public.test" || !browserClusterRequest(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + r.URL.Query().Get("id") + "\n\n"))
	}))
	defer owner.Close()
	target, err := url.Parse(owner.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := browserOwnerProxy(target, "192.0.2.1", owner.Client().Transport)
	results := make(chan bool, 16)
	for i := 0; i < cap(results); i++ {
		go func(id string) {
			r := httptest.NewRequest(http.MethodPost, "https://public.test/v1/responses?id="+id, nil)
			r.Header.Set("X-ChatGPT-Web-Transport", "true")
			r.Header.Set("Authorization", "Bearer fixture")
			r.Header.Set("X-Forwarded-For", "spoofed")
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, r)
			results <- w.Code == http.StatusOK && w.Flushed && w.Body.String() == "data: "+id+"\n\n"
		}(strconv.Itoa(i))
	}
	for i := 0; i < cap(results); i++ {
		if !<-results {
			t.Error("peer lost scope, flush or response")
		}
	}
	if int(count.Load()) != cap(results) {
		t.Fatal("missing or replayed request")
	}
}
