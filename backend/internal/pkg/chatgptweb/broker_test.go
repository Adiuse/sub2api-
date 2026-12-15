package chatgptweb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRequirementsBrokerAllowsOnlyApprovedHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer broker-key" {
			t.Fatalf("broker authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"headers": map[string]string{
				"openai-sentinel-chat-requirements-prepare-token": "prepare",
				"openai-sentinel-chat-requirements-token":         "requirements",
				"openai-sentinel-proof-token":                     "proof",
				"openai-sentinel-turnstile-token":                 "turnstile",
				"x-conduit-token":                                 "conduit",
				"x-oai-is-client-observation":                     "observation",
				"x-oai-is-pending-updates":                        "pending",
				"x-openai-target-path":                            "path",
				"x-openai-target-route":                           "route",
			},
		})
	}))
	defer server.Close()

	provider, err := NewHTTPRequirementsBroker(server.URL, "broker-key", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	headers, err := provider.Headers(context.Background(), RequirementsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(headers) != len(allowedRequirementsHeaders) {
		t.Fatalf("unexpected headers: %#v", headers)
	}
}

func TestRequirementsBrokerRejectsCredentialHeadersAndInjection(t *testing.T) {
	for _, value := range []map[string]string{
		{"Authorization": "Bearer secret"},
		{"Cookie": "session=secret"},
		{"X-Conduit-Token": "safe\r\nInjected: value"},
		{"X-Conduit-Token": strings.Repeat("x", maxRequirementsHeaderValue+1)},
	} {
		_, err := filterRequirementsHeaders(value)
		if err == nil {
			t.Fatalf("expected rejection for %#v", value)
		}
	}
}

func TestRequirementsBrokerDoesNotExposeErrorBody(t *testing.T) {
	const secret = "broker-private-error"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, secret, http.StatusForbidden)
	}))
	defer server.Close()

	provider, err := NewHTTPRequirementsBroker(server.URL, "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Headers(context.Background(), RequirementsInput{})
	if err == nil || err.Error() != "requirements broker HTTP 403" || strings.Contains(err.Error(), secret) {
		t.Fatalf("unexpected broker error: %v", err)
	}
}

func TestRequirementsBrokerRejectsRedirects(t *testing.T) {
	var destinationCalls int
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationCalls++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"headers\":{\"x-conduit-token\":\"unexpected\"}}"))
	}))
	defer destination.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer source.Close()

	provider, err := NewHTTPRequirementsBroker(source.URL, "broker-key", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Headers(context.Background(), RequirementsInput{})
	if err == nil || destinationCalls != 0 {
		t.Fatalf("redirect was followed: err=%v destination calls=%d", err, destinationCalls)
	}
}

func TestNewHTTPRequirementsBrokerValidatesConfiguration(t *testing.T) {
	for _, raw := range []string{
		"file:///tmp/broker",
		"//broker.internal/headers",
		"https://user:pass@broker.internal/headers",
		"https://broker.internal/headers?token=secret",
		"https://broker.internal/headers#fragment",
		"http://broker.internal/headers",
		"http://192.168.1.10/headers",
		"http://0.0.0.0/headers",
		"http://localhost.evil/headers",
	} {
		if _, err := NewHTTPRequirementsBroker(raw, "", time.Second); err == nil {
			t.Fatalf("expected invalid broker URL %q", raw)
		}
	}
	for _, raw := range []string{
		"http://localhost:8080/headers",
		"http://localhost.:8080/headers",
		"http://127.0.0.1:8080/headers",
		"http://[::1]:8080/headers",
		"https://broker.internal/headers",
	} {
		if _, err := NewHTTPRequirementsBroker(raw, "optional-key", time.Second); err != nil {
			t.Errorf("expected safe broker URL %q to be accepted: %v", raw, err)
		}
	}
	if _, err := NewHTTPRequirementsBroker("", "orphan-key", time.Second); err == nil {
		t.Fatal("expected API key without URL to fail")
	}
	if _, err := NewHTTPRequirementsBroker("https://broker.internal/headers", "", maxRequirementsBrokerTimeout+time.Second); err == nil {
		t.Fatal("expected excessive timeout to fail")
	}
}

func TestBuildPrepareContextContainsOnlyNonCredentialFields(t *testing.T) {
	got := buildPrepareContext("gpt-5.6", "Europe/Berlin", 60)
	if got.Action != "next" || got.Model != "gpt-5.6" || got.ParentMessageID != "client-created-root" {
		t.Fatalf("unexpected prepare context: %#v", got)
	}
	if got.Timezone != "Europe/Berlin" || got.TimezoneOffsetMin != 60 {
		t.Fatalf("unexpected timezone: %#v", got)
	}
	if len(got.SystemHints) != 0 || !got.SupportsBuffering {
		t.Fatalf("unexpected optional fields: %#v", got)
	}
}

func TestRequirementsBrokerRejectsDuplicateRawJSONHeaders(t *testing.T) {
	for _, body := range []string{
		`{"headers":{"X-Conduit-Token":"first","X-Conduit-Token":"second"}}`,
		`{"headers":{"X-Conduit-Token":"first","x-conduit-token":"second"}}`,
		`{"headers":{"X-Conduit-Token":"first","X-Conduit-\u0054oken":"second"}}`,
		`{"headers":{"X-Conduit-Token":"first"},"headers":{"X-Conduit-Token":"second"}}`,
		`{"headers":{"X-Conduit-Token":null}}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			provider, err := NewHTTPRequirementsBroker(server.URL, "", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := provider.Headers(context.Background(), RequirementsInput{}); err == nil {
				t.Fatal("invalid broker response accepted")
			}
		})
	}
}
