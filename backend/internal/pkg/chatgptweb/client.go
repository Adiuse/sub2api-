package chatgptweb

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

const (
	defaultBaseURL         = "https://chatgpt.com"
	maxStreamResponseBytes = 32 << 20
)

// ErrInvalidStreamEvent marks an SSE data frame that is not a valid JSON object.
// Callers that bridge this protocol must treat it as an upstream contract violation.
var ErrInvalidStreamEvent = errors.New("invalid ChatGPT Web stream event")

var errStreamResponseTooLarge = errors.New("ChatGPT Web stream exceeds response size limit")

type Upstream interface {
	Do(req *http.Request, proxyURL string, accountID int64, accountConcurrency int) (*http.Response, error)
}

type Config struct {
	Upstream           Upstream
	BaseURL            string
	AccessToken        string
	ChatGPTAccountID   string
	DeviceID           string
	UserAgent          string
	ProxyURL           string
	AccountID          int64
	AccountConcurrency int
	Requirements       RequirementsProvider
	Timezone           string
	TimezoneOffsetMin  int
}

type Client struct {
	upstream           Upstream
	baseURL            string
	accessToken        string
	chatGPTAccountID   string
	deviceID           string
	userAgent          string
	proxyURL           string
	accountID          int64
	accountConcurrency int
	requirements       RequirementsProvider
	timezone           string
	timezoneOffsetMin  int
}

type Model struct {
	ID   string
	Name string
}

type Message struct {
	Role        string
	Content     string
	Attachments []Attachment
	// Parts is populated for mixed image/text input to preserve its order.
	Parts []MessagePart
}

type MessagePart struct {
	Text string
	// ImageIndex points into Attachments; -1 denotes a text part.
	ImageIndex int
}

type Event struct {
	Text           string
	Done           bool
	ConversationID string
	MessageID      string
	Model          string
}

type UpstreamError struct {
	StatusCode int
	Message    string
}

func (e *UpstreamError) Error() string {
	if e == nil {
		return "ChatGPT Web upstream error"
	}
	return fmt.Sprintf("ChatGPT Web upstream returned HTTP %d", e.StatusCode)
}

func New(cfg Config) (*Client, error) {
	if cfg.Upstream == nil {
		return nil, errors.New("ChatGPT Web transport has no HTTP upstream")
	}
	token := strings.TrimSpace(cfg.AccessToken)
	if token == "" {
		return nil, errors.New("ChatGPT Web access token is empty")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	deviceID := strings.TrimSpace(cfg.DeviceID)
	if deviceID == "" {
		deviceID = newUUID()
	}
	requirements := cfg.Requirements
	if requirements == nil {
		requirements = NoopRequirements{}
	}
	timezone := strings.TrimSpace(cfg.Timezone)
	if timezone == "" {
		timezone = "UTC"
	}
	return &Client{
		upstream:           cfg.Upstream,
		baseURL:            baseURL,
		accessToken:        token,
		chatGPTAccountID:   strings.TrimSpace(cfg.ChatGPTAccountID),
		deviceID:           deviceID,
		userAgent:          strings.TrimSpace(cfg.UserAgent),
		proxyURL:           cfg.ProxyURL,
		accountID:          cfg.AccountID,
		accountConcurrency: cfg.AccountConcurrency,
		requirements:       requirements,
		timezone:           timezone,
		timezoneOffsetMin:  cfg.TimezoneOffsetMin,
	}, nil
}

func (c *Client) Models(ctx context.Context) ([]Model, error) {
	req, err := c.newRequest(ctx, http.MethodGet, c.baseURL+"/backend-api/models", nil, "application/json")
	if err != nil {
		return nil, err
	}
	resp, err := c.upstream.Do(req, c.proxyURL, c.accountID, c.accountConcurrency)
	if err != nil {
		return nil, fmt.Errorf("request ChatGPT Web model catalog: %w", err)
	}
	if resp == nil || resp.Body == nil {
		return nil, errors.New("ChatGPT Web model catalog returned an empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("read ChatGPT Web model catalog: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstreamError(resp.StatusCode, body)
	}
	models, err := parseModels(body)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("ChatGPT Web model catalog contains no selectable models")
	}
	return models, nil
}

func (c *Client) Stream(ctx context.Context, model string, messages []Message, emit func(Event) error) (retErr error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return errors.New("ChatGPT Web model is required")
	}
	if len(messages) == 0 || len(messages) > 1000 {
		return errors.New("ChatGPT Web requires between 1 and 1000 messages")
	}
	if emit == nil {
		return errors.New("ChatGPT Web stream callback is nil")
	}
	if err := ValidateMessages(ctx, messages); err != nil {
		return err
	}
	wire := buildConversationPayloadWithTimezone(model, messages, c.timezone, c.timezoneOffsetMin)
	for _, message := range messages {
		if len(message.Attachments) > 0 {
			defer func() {
				if retErr != nil {
					retErr = &AttachmentTurnError{Err: retErr}
				}
			}()
			if err := c.uploadAttachments(ctx, messages, wire); err != nil {
				return err
			}
			break
		}
	}
	sessionID := newUUID()
	turnTraceID := newUUID()
	requirementHeaders, err := c.requirements.Headers(ctx, RequirementsInput{
		ContractVersion: requirementsContractVersion,
		BaseURL:         c.baseURL,
		Model:           model,
		Headers: map[string]string{
			"OAI-Device-Id":       c.deviceID,
			"OAI-Language":        "en-US",
			"OAI-Session-Id":      sessionID,
			"X-OAI-Turn-Trace-Id": turnTraceID,
		},
		PrepareContext: buildPrepareContext(model, c.timezone, c.timezoneOffsetMin),
	})
	if err != nil {
		return &RequirementsBrokerError{Err: err}
	}
	payload, err := json.Marshal(wire)
	if err != nil {
		return fmt.Errorf("encode ChatGPT Web conversation request: %w", err)
	}
	req, err := c.newRequest(ctx, http.MethodPost, c.baseURL+"/backend-api/f/conversation", bytes.NewReader(payload), "text/event-stream")
	if err != nil {
		return err
	}
	req.Header.Set("OAI-Session-Id", sessionID)
	req.Header.Set("X-OAI-Turn-Trace-Id", turnTraceID)
	for name, value := range requirementHeaders {
		req.Header.Set(name, value)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.upstream.Do(req, c.proxyURL, c.accountID, c.accountConcurrency)
	if err != nil {
		return fmt.Errorf("request ChatGPT Web conversation: %w", err)
	}
	if resp == nil || resp.Body == nil {
		return errors.New("ChatGPT Web conversation returned an empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if readErr != nil {
			return fmt.Errorf("read ChatGPT Web error response: %w", readErr)
		}
		return upstreamError(resp.StatusCode, body)
	}
	return parseLimitedSSE(resp.Body, emit)
}

func (c *Client) newRequest(ctx context.Context, method, endpoint string, body io.Reader, accept string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Origin", c.baseURL)
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Referer", c.baseURL+"/")
	req.Header.Set("OAI-Language", "en-US")
	req.Header.Set("OAI-Session-Id", newUUID())
	req.Header.Set("OAI-Device-Id", c.deviceID)
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.chatGPTAccountID != "" {
		req.Header.Set("ChatGPT-Account-ID", c.chatGPTAccountID)
	}
	return req, nil
}

func buildConversationPayloadWithTimezone(model string, messages []Message, timezone string, timezoneOffsetMin int) map[string]any {
	if strings.TrimSpace(timezone) == "" {
		timezone = "UTC"
	}
	wireMessages := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		role := strings.TrimSpace(message.Role)
		if role == "developer" {
			role = "system"
		}
		wireMessages = append(wireMessages, map[string]any{
			"id":     newUUID(),
			"author": map[string]any{"role": role},
			"content": map[string]any{
				"content_type": "text",
				"parts":        []string{message.Content},
			},
			"metadata": map[string]any{
				"selected_github_repos":     []any{},
				"selected_all_github_repos": false,
				"serialization_metadata":    map[string]any{"custom_symbol_offsets": []any{}},
			},
			"create_time": float64(time.Now().UnixMilli()) / 1000,
		})
	}
	return map[string]any{
		"action":                               "next",
		"messages":                             wireMessages,
		"parent_message_id":                    "client-created-root",
		"model":                                model,
		"client_prepare_state":                 "none",
		"timezone_offset_min":                  timezoneOffsetMin,
		"timezone":                             timezone,
		"history_and_training_disabled":        true,
		"conversation_mode":                    map[string]any{"kind": "primary_assistant"},
		"enable_message_followups":             true,
		"system_hints":                         []any{},
		"supports_buffering":                   true,
		"supported_encodings":                  []string{"v1"},
		"client_contextual_info":               map[string]any{"app_name": "chatgpt.com"},
		"paragen_cot_summary_display_override": "allow",
		"force_parallel_switch":                "auto",
	}
}

func parseModels(body []byte) ([]Model, error) {
	if len(body) > 4<<20 || strictjson.Check(body) != nil {
		return nil, errors.New("invalid or oversized ChatGPT Web model catalog")
	}
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("decode ChatGPT Web model catalog: %w", err)
	}
	var records []any
	switch value := root.(type) {
	case []any:
		records = value
	case map[string]any:
		records, _ = value["models"].([]any)
		if len(records) == 0 {
			records, _ = value["data"].([]any)
		}
	}
	seen := make(map[string]struct{}, len(records))
	models := make([]Model, 0, len(records))
	for _, raw := range records {
		record, ok := raw.(map[string]any)
		if !ok || modelUnavailable(record) {
			continue
		}
		id := firstString(record, "slug", "id", "model_slug", "model")
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		name := firstString(record, "title", "display_name", "name")
		if name == "" {
			name = id
		}
		models = append(models, Model{ID: id, Name: name})
	}
	return models, nil
}

func modelUnavailable(record map[string]any) bool {
	for _, key := range []string{"enabled", "available"} {
		if value, present := record[key]; present && value != true {
			return true
		}
	}
	for _, key := range []string{"disabled", "is_disabled", "hidden", "is_hidden", "internal", "is_internal"} {
		if value, present := record[key]; present && value != false {
			return true
		}
	}
	status := strings.ToLower(firstString(record, "availability", "status"))
	switch status {
	case "disabled", "unavailable", "hidden", "internal":
		return true
	default:
		return false
	}
}

func firstString(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := record[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func upstreamError(status int, _ []byte) error {
	// Provider error bodies may echo prompts and credentials.
	return &UpstreamError{StatusCode: status}
}

func parseLimitedSSE(r io.Reader, emit func(Event) error) error {
	limited := &io.LimitedReader{R: r, N: maxStreamResponseBytes + 1}
	err := parseSSE(limited, emit)
	if limited.N == 0 {
		return errStreamResponseTooLarge
	}
	return err
}

func parseSSE(r io.Reader, emit func(Event) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	decoder := streamDecoder{emit: emit}
	var eventType string
	var data bytes.Buffer
	done := false
	flush := func() error {
		if strings.EqualFold(eventType, "error") {
			return errors.New("ChatGPT Web stream reported an upstream error")
		}
		if data.Len() == 0 {
			eventType = ""
			return nil
		}
		payload := bytes.TrimSpace(data.Bytes())
		data.Reset()
		if bytes.Equal(payload, []byte("[DONE]")) {
			done = true
			eventType = ""
			return decoder.emitDone()
		}
		if !strictjson.Object(payload) {
			return ErrInvalidStreamEvent
		}
		var object map[string]any
		if err := json.Unmarshal(payload, &object); err != nil {
			eventType = ""
			return fmt.Errorf("decode ChatGPT Web stream event: %w", err)
		}
		if object["error"] != nil || object["type"] == "error" {
			return errors.New("ChatGPT Web stream reported an upstream error")
		}
		err := decoder.process(eventType, object)
		eventType = ""
		return err
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			if err := flush(); err != nil {
				return err
			}
			if done {
				return nil
			}
			continue
		}
		switch {
		case line[0] == ':':
			continue
		case bytes.HasPrefix(line, []byte("event:")):
			eventType = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			value := line[len("data:"):]
			if len(value) > 0 && value[0] == ' ' {
				value = value[1:]
			}
			if data.Len()+len(value)+1 > 8<<20 {
				return errors.New("ChatGPT Web stream event exceeds size limit")
			}
			_, _ = data.Write(value)
			_ = data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	if !done {
		return io.ErrUnexpectedEOF
	}
	return nil
}

type streamDecoder struct {
	emit           func(Event) error
	conversationID string
	messageID      string
	model          string
	role           string
	lastSnapshot   string
	lastPath       string
	lastOperation  string
}

func (d *streamDecoder) process(eventType string, object map[string]any) error {
	if id, ok := object["conversation_id"].(string); ok && id != "" {
		d.conversationID = id
	}
	if eventType == "delta" || object["p"] != nil || object["o"] != nil {
		if path, ok := object["p"].(string); ok {
			d.lastPath = path
		}
		if operation, ok := object["o"].(string); ok && operation != "" {
			d.lastOperation = operation
		}
		path := d.lastPath
		operation := d.lastOperation
		value := object["v"]
		if path == "" && operation == "add" {
			if root, ok := value.(map[string]any); ok {
				if id, ok := root["conversation_id"].(string); ok && id != "" {
					d.conversationID = id
				}
				if message, ok := root["message"].(map[string]any); ok {
					return d.processMessage(message)
				}
			}
		}
		if path == "/message/content/parts/0" && operation == "append" && d.role == "assistant" {
			if delta, ok := value.(string); ok && delta != "" {
				d.lastSnapshot += delta
				return d.emitEvent(Event{Text: delta})
			}
		}
	}
	if message, ok := object["message"].(map[string]any); ok {
		return d.processMessage(message)
	}
	return nil
}

func (d *streamDecoder) processMessage(message map[string]any) error {
	author, _ := message["author"].(map[string]any)
	role, _ := author["role"].(string)
	id, _ := message["id"].(string)
	if id != "" && id != d.messageID {
		d.messageID = id
		d.lastSnapshot = ""
	}
	d.role = role
	if metadata, ok := message["metadata"].(map[string]any); ok {
		if model := firstString(metadata, "model_slug", "model"); model != "" {
			d.model = model
		}
	}
	if role != "assistant" {
		return nil
	}
	content, _ := message["content"].(map[string]any)
	text, _ := content["text"].(string)
	if text == "" {
		if parts, ok := content["parts"].([]any); ok {
			var builder strings.Builder
			for _, part := range parts {
				if value, ok := part.(string); ok {
					_, _ = builder.WriteString(value)
				}
			}
			text = builder.String()
		}
	}
	if text == "" {
		return nil
	}
	if strings.HasPrefix(text, d.lastSnapshot) {
		delta := text[len(d.lastSnapshot):]
		d.lastSnapshot = text
		if delta != "" {
			return d.emitEvent(Event{Text: delta})
		}
		return nil
	}
	if strings.HasPrefix(d.lastSnapshot, text) {
		return nil
	}
	if d.lastSnapshot == "" {
		d.lastSnapshot = text
		return d.emitEvent(Event{Text: text})
	}
	return errors.New("ChatGPT Web stream replaced assistant text after emitting a partial snapshot")
}

func (d *streamDecoder) emitEvent(event Event) error {
	event.ConversationID = d.conversationID
	event.MessageID = d.messageID
	event.Model = d.model
	return d.emit(event)
}

func (d *streamDecoder) emitDone() error {
	return d.emitEvent(Event{Done: true})
}

func newUUID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}
