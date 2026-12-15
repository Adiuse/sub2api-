package chatgptweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	requirementsContractVersion      = "prepare-context-v1"
	maxRequirementsBrokerResponse    = 128 << 10
	maxRequirementsHeaderValue       = 64 << 10
	maxRequirementsHeaders           = 16
	defaultRequirementsBrokerTimeout = 10 * time.Second
	maxRequirementsBrokerTimeout     = 60 * time.Second
)

var allowedRequirementsHeaders = map[string]struct{}{
	"openai-sentinel-chat-requirements-prepare-token": {},
	"openai-sentinel-chat-requirements-token":         {},
	"openai-sentinel-proof-token":                     {},
	"openai-sentinel-turnstile-token":                 {},
	"x-conduit-token":                                 {},
	"x-oai-is-client-observation":                     {},
	"x-oai-is-pending-updates":                        {},
	"x-openai-target-path":                            {},
	"x-openai-target-route":                           {},
}

var allowedRequirementsInputHeaders = map[string]struct{}{
	"oai-client-build-number": {},
	"oai-client-version":      {},
	"oai-device-id":           {},
	"oai-language":            {},
	"oai-session-id":          {},
	"x-oai-turn-trace-id":     {},
}

type RequirementsBrokerError struct {
	Err error
}

func (e *RequirementsBrokerError) Error() string {
	if e == nil || e.Err == nil {
		return "ChatGPT Web requirements broker failed"
	}
	return "ChatGPT Web requirements broker: " + e.Err.Error()
}

func (e *RequirementsBrokerError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type RequirementsProvider interface {
	Headers(ctx context.Context, in RequirementsInput) (map[string]string, error)
}

type RequirementsInput struct {
	ContractVersion string            `json:"contract_version"`
	BaseURL         string            `json:"base_url"`
	Model           string            `json:"model"`
	Headers         map[string]string `json:"headers"`
	PrepareContext  PrepareContext    `json:"prepare_context"`
}

type PrepareContext struct {
	Action               string            `json:"action"`
	ClientContextualInfo map[string]string `json:"client_contextual_info"`
	ClientPrepareState   string            `json:"client_prepare_state"`
	ConversationID       string            `json:"conversation_id,omitempty"`
	ConversationMode     map[string]string `json:"conversation_mode"`
	Model                string            `json:"model"`
	ParentMessageID      string            `json:"parent_message_id"`
	SupportedEncodings   []string          `json:"supported_encodings"`
	SupportsBuffering    bool              `json:"supports_buffering"`
	SystemHints          []string          `json:"system_hints"`
	Timezone             string            `json:"timezone"`
	TimezoneOffsetMin    int               `json:"timezone_offset_min"`
}

type NoopRequirements struct{}

func (NoopRequirements) Headers(context.Context, RequirementsInput) (map[string]string, error) {
	return map[string]string{}, nil
}

type HTTPRequirementsBroker struct {
	URL    string
	APIKey string
	Client *http.Client
}

var defaultRequirementsBrokerClient = &http.Client{
	Timeout: defaultRequirementsBrokerTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func NewHTTPRequirementsBroker(rawURL, apiKey string, timeout time.Duration) (RequirementsProvider, error) {
	rawURL = strings.TrimSpace(rawURL)
	apiKey = strings.TrimSpace(apiKey)
	if rawURL == "" {
		if apiKey != "" {
			return nil, errors.New("ChatGPT Web requirements broker API key requires a broker URL")
		}
		return NoopRequirements{}, nil
	}
	if err := validateRequirementsBrokerURL(rawURL); err != nil {
		return nil, err
	}
	if strings.ContainsAny(apiKey, "\r\n") || len(apiKey) > 4096 {
		return nil, errors.New("ChatGPT Web requirements broker API key is invalid")
	}
	if timeout <= 0 {
		timeout = defaultRequirementsBrokerTimeout
	}
	if timeout > maxRequirementsBrokerTimeout {
		return nil, fmt.Errorf("ChatGPT Web requirements broker timeout must not exceed %s", maxRequirementsBrokerTimeout)
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: http.DefaultTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return HTTPRequirementsBroker{URL: rawURL, APIKey: apiKey, Client: client}, nil
}

func validateRequirementsBrokerURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil || parsed.Host == "" {
		return errors.New("ChatGPT Web requirements broker URL must be an absolute HTTP(S) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("ChatGPT Web requirements broker URL must use HTTP or HTTPS")
	}
	if parsed.Scheme == "http" {
		host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("ChatGPT Web requirements broker must use HTTPS unless the HTTP endpoint is loopback")
		}
	}
	if parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
		return errors.New("ChatGPT Web requirements broker URL must not contain user info, query parameters, or a fragment")
	}
	return nil
}

func (b HTTPRequirementsBroker) Headers(ctx context.Context, in RequirementsInput) (map[string]string, error) {
	if strings.TrimSpace(b.URL) == "" {
		return map[string]string{}, nil
	}
	if err := validateRequirementsBrokerURL(b.URL); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	in.Headers = filterRequirementsInputHeaders(in.Headers)
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("encode requirements broker request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create requirements broker request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key := strings.TrimSpace(b.APIKey); key != "" {
		if strings.ContainsAny(key, "\r\n") || len(key) > 4096 {
			return nil, errors.New("ChatGPT Web requirements broker API key is invalid")
		}
		req.Header.Set("Authorization", "Bearer "+key)
	}

	client := b.Client
	if client == nil {
		client = defaultRequirementsBrokerClient
	} else {
		copyClient := *client
		copyClient.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		client = &copyClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request requirements broker: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRequirementsBrokerResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read requirements broker response: %w", err)
	}
	if len(body) > maxRequirementsBrokerResponse {
		return nil, errors.New("requirements broker response exceeds size limit")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("requirements broker HTTP %d", resp.StatusCode)
	}

	headers, err := decodeRequirementsHeaders(body)
	if err != nil {
		return nil, err
	}
	return filterRequirementsHeaders(headers)
}

// Decode before building a map: encoding/json otherwise silently overwrites
// repeated keys (including escaped spellings of the same header).
func decodeRequirementsHeaders(body []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	invalid := errors.New("invalid requirements broker response")
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	headers := make(map[string]string)
	seen := make(map[string]bool)
	found := false
	for dec.More() {
		token, err = dec.Token()
		if err != nil || token != "headers" || found {
			return nil, invalid
		}
		found = true
		token, err = dec.Token()
		if err != nil || token != json.Delim('{') {
			return nil, invalid
		}
		for dec.More() {
			token, err = dec.Token()
			name, ok := token.(string)
			if err != nil || !ok {
				return nil, invalid
			}
			canonical := strings.ToLower(strings.TrimSpace(name))
			if seen[canonical] {
				return nil, errors.New("requirements broker returned duplicate headers")
			}
			if len(headers) >= maxRequirementsHeaders {
				return nil, errors.New("requirements broker returned too many headers")
			}
			seen[canonical] = true
			token, err = dec.Token()
			value, ok := token.(string)
			if err != nil || !ok {
				return nil, invalid
			}
			headers[name] = value
		}
		token, err = dec.Token()
		if err != nil || token != json.Delim('}') {
			return nil, invalid
		}
	}
	token, err = dec.Token()
	if err != nil || token != json.Delim('}') || !found {
		return nil, invalid
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, invalid
	}
	return headers, nil
}

func filterRequirementsInputHeaders(headers map[string]string) map[string]string {
	out := make(map[string]string)
	for rawName, value := range headers {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if _, ok := allowedRequirementsInputHeaders[name]; !ok || value == "" ||
			len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
			continue
		}
		out[http.CanonicalHeaderKey(name)] = value
	}
	return out
}

func filterRequirementsHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return map[string]string{}, nil
	}
	if len(headers) > maxRequirementsHeaders {
		return nil, errors.New("requirements broker returned too many headers")
	}

	out := make(map[string]string, len(headers))
	seen := make(map[string]struct{}, len(headers))
	for rawName, value := range headers {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if _, ok := allowedRequirementsHeaders[name]; !ok {
			return nil, fmt.Errorf("requirements broker returned unsupported header %q", rawName)
		}
		if _, exists := seen[name]; exists {
			return nil, fmt.Errorf("requirements broker returned duplicate header %q", rawName)
		}
		seen[name] = struct{}{}
		if len(value) > maxRequirementsHeaderValue {
			return nil, fmt.Errorf("requirements broker header %q is too large", rawName)
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("requirements broker header %q contains a newline", rawName)
		}
		if value == "" {
			continue
		}
		out[http.CanonicalHeaderKey(name)] = value
	}
	return out, nil
}

func buildPrepareContext(model, timezone string, timezoneOffsetMin int) PrepareContext {
	if strings.TrimSpace(timezone) == "" {
		timezone = "UTC"
	}
	return PrepareContext{
		Action:               "next",
		ClientContextualInfo: map[string]string{"app_name": "chatgpt.com"},
		ClientPrepareState:   "none",
		ConversationMode:     map[string]string{"kind": "primary_assistant"},
		Model:                strings.TrimSpace(model),
		ParentMessageID:      "client-created-root",
		SupportedEncodings:   []string{"v1"},
		SupportsBuffering:    true,
		SystemHints:          []string{},
		Timezone:             timezone,
		TimezoneOffsetMin:    timezoneOffsetMin,
	}
}
