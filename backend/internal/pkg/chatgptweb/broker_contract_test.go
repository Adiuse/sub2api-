package chatgptweb

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type roundTripTestUpstream struct {
	client *http.Client
}

func (u roundTripTestUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.client.Do(req)
}

func TestClientRequirementsBrokerContractDoesNotReceiveCredentialsOrPrompt(t *testing.T) {
	const (
		secretPrompt  = "prompt-must-not-reach-broker"
		secretOAuth   = "oauth-must-not-reach-broker"
		secretAccount = "account-must-not-reach-broker"
		secretAgent   = "user-agent-must-not-reach-broker"
	)
	brokerBody := make(chan []byte, 1)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read broker body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		brokerBody <- body
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"headers": map[string]string{"x-conduit-token": "fixture-conduit"},
		})
	}))
	defer broker.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/f/conversation" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+secretOAuth {
			t.Errorf("upstream authorization = %q", got)
		}
		if got := r.Header.Get("ChatGPT-Account-ID"); got != secretAccount {
			t.Errorf("upstream account ID = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != secretAgent {
			t.Errorf("upstream user agent = %q", got)
		}
		if got := r.Header.Get("X-Conduit-Token"); got != "fixture-conduit" {
			t.Errorf("upstream conduit header = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
		}
		if !strings.Contains(string(body), secretPrompt) {
			t.Errorf("upstream body did not contain prompt")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"ok\"]}}}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	brokerClient := &http.Client{Timeout: time.Second}
	requirements := HTTPRequirementsBroker{URL: broker.URL, Client: brokerClient}
	client, err := New(Config{
		Upstream:          roundTripTestUpstream{client: upstream.Client()},
		BaseURL:           upstream.URL,
		AccessToken:       secretOAuth,
		ChatGPTAccountID:  secretAccount,
		DeviceID:          "device-123",
		UserAgent:         secretAgent,
		Timezone:          "Europe/Berlin",
		TimezoneOffsetMin: 60,
		Requirements:      requirements,
	})
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	err = client.Stream(context.Background(), "gpt-5.6", []Message{{Role: "user", Content: secretPrompt}}, func(event Event) error {
		_, _ = output.WriteString(event.Text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if output.String() != "ok" {
		t.Fatalf("unexpected output %q", output.String())
	}

	raw := <-brokerBody
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{
		secretPrompt,
		secretOAuth,
		secretAccount,
		secretAgent,
		"authorization",
		"cookie",
		"account_id",
		"user-agent",
		"origin",
		"referer",
	} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("broker request leaked %q: %s", forbidden, raw)
		}
	}
	var got RequirementsInput
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.ContractVersion != requirementsContractVersion || got.Model != "gpt-5.6" {
		t.Fatalf("unexpected broker contract: %#v", got)
	}
	if got.PrepareContext.Timezone != "Europe/Berlin" || got.PrepareContext.TimezoneOffsetMin != 60 {
		t.Fatalf("unexpected prepare context: %#v", got.PrepareContext)
	}
	for name := range got.Headers {
		if _, ok := allowedRequirementsInputHeaders[strings.ToLower(name)]; !ok {
			t.Fatalf("unexpected broker input header %q", name)
		}
	}
}

func TestClientDoesNotCallUpstreamWhenRequirementsBrokerFails(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private broker error", http.StatusServiceUnavailable)
	}))
	defer broker.Close()

	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls++
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	client, err := New(Config{
		Upstream:     roundTripTestUpstream{client: upstream.Client()},
		BaseURL:      upstream.URL,
		AccessToken:  "token",
		Requirements: HTTPRequirementsBroker{URL: broker.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = client.Stream(context.Background(), "gpt-5.6", []Message{{Role: "user", Content: "hello"}}, func(Event) error {
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "requirements broker HTTP 503") {
		t.Fatalf("unexpected error: %v", err)
	}
	if upstreamCalls != 0 {
		t.Fatalf("upstream called %d times after broker failure", upstreamCalls)
	}
}
