package chatgptbrowseragent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type OperationID string

const (
	OperationIdentitySessionRead   OperationID = "identity.session.read"
	OperationIdentityProfileRead   OperationID = "identity.profile.read"
	OperationModelsList            OperationID = "models.list"
	OperationConversationCreate    OperationID = "conversation.create_stream"
	identityProfileRefreshInterval             = 5 * time.Minute
)

var (
	ErrIdentityNotBound            = errors.New("browser profile has no confirmed ChatGPT account binding")
	ErrIdentityMismatch            = errors.New("ChatGPT identity no longer matches the confirmed account binding")
	ErrReauthenticationRequired    = errors.New("ChatGPT session requires reauthentication")
	ErrUpstreamInteractionRequired = errors.New("ChatGPT requires user interaction before this account can be used")
)

type OperationRequest struct {
	AccountID int64
	ProfileID string
	ID        OperationID
	Body      []byte
}

// Identity contains only the non-secret identity projection returned by the
// two same-origin identity operations. It never contains session credentials.
type Identity struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
}

type UpstreamHTTPError struct {
	StatusCode int
}

func (e *UpstreamHTTPError) Error() string {
	if e == nil {
		return "ChatGPT Web upstream request failed"
	}
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return ErrReauthenticationRequired.Error()
	case http.StatusForbidden:
		return ErrUpstreamInteractionRequired.Error()
	default:
		return fmt.Sprintf("ChatGPT Web upstream returned HTTP %d", e.StatusCode)
	}
}

type operationSpec struct {
	method           string
	path             string
	responseMode     string
	maxRequestBytes  int
	maxResponseBytes int
}

var operationSpecs = map[OperationID]operationSpec{
	OperationIdentitySessionRead: {
		method: http.MethodGet, path: "/api/auth/session",
		responseMode: "identity", maxResponseBytes: 64 << 10,
	},
	OperationIdentityProfileRead: {
		method: http.MethodGet, path: "/backend-api/me",
		responseMode: "identity", maxResponseBytes: 64 << 10,
	},
	OperationModelsList: {
		method: http.MethodGet, path: "/backend-api/models",
		responseMode: "json", maxResponseBytes: 4 << 20,
	},
	OperationConversationCreate: {
		method: http.MethodPost, path: "/backend-api/f/conversation",
		responseMode: "stream", maxRequestBytes: maxRequestBodyBytes, maxResponseBytes: 32 << 20,
	},
}

func buildOperationRequest(id OperationID, body []byte, deviceID string) (browserRequest, operationSpec, error) {
	spec, ok := operationSpecs[id]
	if !ok {
		return browserRequest{}, operationSpec{}, fmt.Errorf("unsupported browser agent operation %q", id)
	}
	if spec.method == http.MethodPost {
		if id != OperationConversationCreate {
			return browserRequest{}, operationSpec{}, errors.New("operation is not permitted to submit a request body")
		}
		if err := validateConversationPayload(body); err != nil {
			return browserRequest{}, operationSpec{}, err
		}
	} else if len(body) != 0 {
		return browserRequest{}, operationSpec{}, errors.New("browser agent read operation must not include a request body")
	}

	headers := map[string]string{"accept": "application/json"}
	if id == OperationConversationCreate {
		if strings.TrimSpace(deviceID) == "" {
			return browserRequest{}, operationSpec{}, errors.New("browser agent device identifier is missing")
		}
		sessionID, err := newOperationUUID()
		if err != nil {
			return browserRequest{}, operationSpec{}, err
		}
		traceID, err := newOperationUUID()
		if err != nil {
			return browserRequest{}, operationSpec{}, err
		}
		headers = map[string]string{
			"accept":              "text/event-stream",
			"content-type":        "application/json",
			"oai-device-id":       deviceID,
			"oai-language":        "en-US",
			"oai-session-id":      sessionID,
			"x-oai-turn-trace-id": traceID,
		}
	}
	request := browserRequest{
		OperationID: id,
		Method:      spec.method,
		Path:        spec.path,
		Headers:     headers,
		Body:        append([]byte(nil), body...),
	}
	validated, err := validateOperationRequest(request)
	if err != nil {
		return browserRequest{}, operationSpec{}, err
	}
	return validated, spec, nil
}

func validateOperationRequest(request browserRequest) (browserRequest, error) {
	spec, ok := operationSpecs[request.OperationID]
	if !ok {
		return browserRequest{}, fmt.Errorf("unsupported browser agent operation %q", request.OperationID)
	}
	if request.Method != spec.method || request.Path != spec.path {
		return browserRequest{}, errors.New("browser request does not match the fixed operation contract")
	}
	if len(request.Body) > maxRequestBodyBytes || (spec.maxRequestBytes > 0 && len(request.Body) > spec.maxRequestBytes) {
		return browserRequest{}, errors.New("browser request body exceeds the configured limit")
	}
	if spec.method == http.MethodGet && len(request.Body) != 0 {
		return browserRequest{}, errors.New("browser read operation must not include a request body")
	}
	if len(request.Headers) > 8 {
		return browserRequest{}, errors.New("browser request contains too many headers")
	}
	filtered := make(map[string]string, len(request.Headers))
	total := 0
	for rawName, value := range request.Headers {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if _, ok := requestHeaderAllowlist[name]; !ok {
			return browserRequest{}, fmt.Errorf("browser request header %q is not allowed", rawName)
		}
		if containsForbiddenControl(name) || containsForbiddenControl(value) || len(value) > 4096 {
			return browserRequest{}, errors.New("browser request contains an invalid header")
		}
		if _, exists := filtered[name]; exists {
			return browserRequest{}, errors.New("browser request contains duplicate normalized headers")
		}
		switch name {
		case "accept":
			expected := "application/json"
			if request.OperationID == OperationConversationCreate {
				expected = "text/event-stream"
			}
			if value != expected {
				return browserRequest{}, errors.New("browser operation has an invalid Accept header")
			}
		case "content-type":
			if request.OperationID != OperationConversationCreate || value != "application/json" {
				return browserRequest{}, errors.New("browser operation has an invalid Content-Type header")
			}
		case "oai-device-id":
			if request.OperationID != OperationConversationCreate || len(value) > 64 || strings.TrimSpace(value) == "" {
				return browserRequest{}, errors.New("browser operation has an invalid device identifier")
			}
		case "oai-language":
			if request.OperationID != OperationConversationCreate || value != "en-US" {
				return browserRequest{}, errors.New("browser operation has an invalid language header")
			}
		case "oai-session-id", "x-oai-turn-trace-id":
			if request.OperationID != OperationConversationCreate || !isCanonicalUUID(value) {
				return browserRequest{}, errors.New("browser operation has an invalid request identifier header")
			}
		default:
			return browserRequest{}, fmt.Errorf("browser operation header %q is not part of Contract v1", name)
		}
		total += len(name) + len(value)
		filtered[name] = value
	}
	if total > maxRequestHeader {
		return browserRequest{}, errors.New("browser request headers exceed the size limit")
	}
	if _, ok := filtered["accept"]; !ok {
		return browserRequest{}, errors.New("browser operation is missing its Accept header")
	}
	if request.OperationID == OperationConversationCreate {
		for _, required := range []string{"content-type", "oai-device-id", "oai-language", "oai-session-id", "x-oai-turn-trace-id"} {
			if _, ok := filtered[required]; !ok {
				return browserRequest{}, fmt.Errorf("browser conversation operation is missing %q", required)
			}
		}
	}
	request.Headers = filtered
	return request, nil
}

func (a *Agent) Execute(ctx context.Context, request OperationRequest, emit func(ResponseEvent) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		return errors.New("browser agent response callback is nil")
	}
	if request.ID != OperationModelsList && request.ID != OperationConversationCreate {
		return errors.New("identity operations must use the dedicated identity verification methods")
	}
	if request.AccountID <= 0 || strings.TrimSpace(request.ProfileID) == "" {
		return errors.New("browser operation requires an account and profile binding")
	}
	if a == nil || request.ProfileID != a.config.Profile {
		return errors.New("browser operation profile does not match the local Agent profile")
	}
	browserRequest, spec, err := buildOperationRequest(request.ID, request.Body, a.deviceID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var catalog strings.Builder
	remaining := spec.maxResponseBytes
	if err := a.ensureBoundIdentity(ctx, request.AccountID, request.ProfileID); err != nil {
		return err
	}
	status := 0
	err = a.fetch(ctx, browserRequest, func(event ResponseEvent) error {
		if event.Type == "headers" {
			status = event.Status
		}
		if err := ConsumeResponse(&remaining, event.Data); err != nil {
			return err
		}
		if status == http.StatusForbidden {
			return ErrUpstreamInteractionRequired
		}
		if status == http.StatusUnauthorized {
			return ErrReauthenticationRequired
		}
		if event.Type == "headers" && status == http.StatusOK && request.ID == OperationConversationCreate &&
			!strings.HasPrefix(strings.ToLower(event.Headers["content-type"]), "text/event-stream") {
			return ErrUnsupportedUpstream
		}
		if request.ID == OperationModelsList && event.Type == "chunk" && status == http.StatusOK {
			_, _ = catalog.WriteString(event.Data)
		}
		return emit(event)
	})
	if status == http.StatusUnauthorized {
		a.invalidateIdentityBinding()
		return ErrReauthenticationRequired
	}
	if status == http.StatusForbidden {
		a.invalidateIdentityBinding()
		return ErrUpstreamInteractionRequired
	}
	if status >= 400 {
		return &UpstreamHTTPError{StatusCode: status}
	}
	if err == nil && (status != http.StatusOK || (request.ID == OperationModelsList && !validCatalog(catalog.String()))) {
		err = ErrUnsupportedUpstream
	}
	if errors.Is(err, ErrUnsupportedUpstream) {
		a.invalidateIdentityBinding()
	}
	return err
}

// VerifyIdentity reads both same-origin identity endpoints and requires their
// stable user IDs to agree. The page context sanitizes each response before it
// crosses the CDP boundary.
func (a *Agent) VerifyIdentity(ctx context.Context) (Identity, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.cdp == nil || a.hiddenSession == "" {
		return Identity{}, errors.New("browser agent is not ready")
	}
	a.identityMu.Lock()
	defer a.identityMu.Unlock()
	return a.verifyIdentityLocked(ctx)
}

// ConfirmIdentityBinding must be called only after the Gateway has displayed
// the detected identity and the user has explicitly confirmed that account.
// It re-verifies the live profile before storing an in-memory routing binding.
func (a *Agent) ConfirmIdentityBinding(ctx context.Context, accountID int64, profileID, expectedUserID string) (Identity, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.cdp == nil || a.hiddenSession == "" {
		return Identity{}, errors.New("browser agent is not ready")
	}
	if accountID <= 0 || strings.TrimSpace(profileID) == "" || profileID != a.config.Profile {
		return Identity{}, errors.New("identity binding account or profile scope is invalid")
	}
	expectedUserID = strings.TrimSpace(expectedUserID)
	if expectedUserID == "" || containsForbiddenControl(expectedUserID) || len(expectedUserID) > 256 {
		return Identity{}, errors.New("confirmed ChatGPT user ID is invalid")
	}
	a.identityMu.Lock()
	defer a.identityMu.Unlock()
	identity, err := a.verifyIdentityLocked(ctx)
	if err != nil {
		return Identity{}, err
	}
	if identity.ID != expectedUserID {
		return Identity{}, ErrIdentityMismatch
	}
	if err := a.checkCatalog(ctx); err != nil {
		a.clearIdentityBindingLocked()
		return Identity{}, err
	}
	a.boundIdentityID = identity.ID
	a.bindingAccountID = accountID
	a.bindingProfileID = profileID
	a.profileVerifiedAt = time.Now()
	return identity, nil
}

func (a *Agent) verifyIdentityLocked(ctx context.Context) (Identity, error) {
	sessionIdentity, err := a.readIdentity(ctx, OperationIdentitySessionRead)
	if err != nil {
		return Identity{}, err
	}
	profileIdentity, err := a.readIdentity(ctx, OperationIdentityProfileRead)
	if err != nil {
		return Identity{}, err
	}
	if sessionIdentity.ID == "" || profileIdentity.ID == "" || sessionIdentity.ID != profileIdentity.ID {
		return Identity{}, ErrIdentityMismatch
	}
	if sessionIdentity.Email == "" {
		sessionIdentity.Email = profileIdentity.Email
	}
	if sessionIdentity.Name == "" {
		sessionIdentity.Name = profileIdentity.Name
	}
	return sessionIdentity, nil
}

func (a *Agent) readIdentity(ctx context.Context, operation OperationID) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, _, err := buildOperationRequest(operation, nil, a.deviceID)
	if err != nil {
		return Identity{}, err
	}
	var body bytes.Buffer
	status := 0
	err = a.fetch(ctx, request, func(event ResponseEvent) error {
		switch event.Type {
		case "headers":
			status = event.Status
		case "chunk":
			if body.Len()+len(event.Data) > 64<<10 {
				return ErrResponseTooLarge
			}
			_, _ = body.WriteString(event.Data)
		}
		return nil
	})
	if status == http.StatusUnauthorized {
		return Identity{}, ErrReauthenticationRequired
	}
	if status == http.StatusForbidden {
		return Identity{}, ErrUpstreamInteractionRequired
	}
	if status != http.StatusOK {
		if status >= 400 {
			return Identity{}, &UpstreamHTTPError{StatusCode: status}
		}
		if err != nil {
			return Identity{}, err
		}
		return Identity{}, errors.New("ChatGPT identity endpoint returned an unexpected status")
	}
	if err != nil {
		return Identity{}, err
	}
	var identity Identity
	if err := json.Unmarshal(body.Bytes(), &identity); err != nil {
		return Identity{}, errors.New("ChatGPT identity response was not a sanitized identity object")
	}
	identity.ID = strings.TrimSpace(identity.ID)
	if identity.ID == "" || len(identity.ID) > 256 || containsForbiddenControl(identity.ID) {
		return Identity{}, errors.New("ChatGPT identity response did not contain a valid stable user ID")
	}
	if len(identity.Email) > 320 || containsForbiddenControl(identity.Email) {
		identity.Email = ""
	}
	if len(identity.Name) > 128 || containsForbiddenControl(identity.Name) {
		identity.Name = ""
	}
	return identity, nil
}

func (a *Agent) ensureBoundIdentity(ctx context.Context, accountID int64, profileID string) error {
	a.identityMu.Lock()
	defer a.identityMu.Unlock()
	if a.boundIdentityID == "" || a.bindingAccountID != accountID || a.bindingProfileID != profileID {
		return ErrIdentityNotBound
	}
	sessionIdentity, err := a.readIdentity(ctx, OperationIdentitySessionRead)
	if err != nil {
		a.clearIdentityBindingLocked()
		if errors.Is(err, ErrUpstreamInteractionRequired) || errors.Is(err, ErrUnsupportedUpstream) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrReauthenticationRequired, err)
	}
	if sessionIdentity.ID != a.boundIdentityID {
		a.clearIdentityBindingLocked()
		return ErrIdentityMismatch
	}
	if time.Since(a.profileVerifiedAt) >= identityProfileRefreshInterval {
		profileIdentity, profileErr := a.readIdentity(ctx, OperationIdentityProfileRead)
		if profileErr != nil {
			a.clearIdentityBindingLocked()
			if errors.Is(profileErr, ErrUpstreamInteractionRequired) || errors.Is(profileErr, ErrUnsupportedUpstream) {
				return profileErr
			}
			return fmt.Errorf("%w: %v", ErrReauthenticationRequired, profileErr)
		}
		if profileIdentity.ID != a.boundIdentityID {
			a.clearIdentityBindingLocked()
			return ErrIdentityMismatch
		}
		a.profileVerifiedAt = time.Now()
	}
	return nil
}

func (a *Agent) invalidateIdentityBinding() {
	if a == nil {
		return
	}
	a.identityMu.Lock()
	a.clearIdentityBindingLocked()
	a.identityMu.Unlock()
}

func (a *Agent) clearIdentityBindingLocked() {
	a.boundIdentityID = ""
	a.bindingAccountID = 0
	a.bindingProfileID = ""
	a.profileVerifiedAt = time.Time{}
}

func newOperationUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate browser operation identifier: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func isCanonicalUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			isDecimalDigit := r >= '0' && r <= '9'
			isLowerHexDigit := r >= 'a' && r <= 'f'
			if !isDecimalDigit && !isLowerHexDigit {
				return false
			}
		}
	}
	return true
}

type conversationPayload struct {
	Action                     string                `json:"action"`
	Messages                   []conversationMessage `json:"messages"`
	ParentMessageID            string                `json:"parent_message_id"`
	Model                      string                `json:"model"`
	ClientPrepareState         string                `json:"client_prepare_state"`
	TimezoneOffsetMin          int                   `json:"timezone_offset_min"`
	Timezone                   string                `json:"timezone"`
	HistoryAndTrainingDisabled bool                  `json:"history_and_training_disabled"`
	ConversationMode           struct {
		Kind string `json:"kind"`
	} `json:"conversation_mode"`
	EnableMessageFollowups bool              `json:"enable_message_followups"`
	SystemHints            []json.RawMessage `json:"system_hints"`
	SupportsBuffering      bool              `json:"supports_buffering"`
	SupportedEncodings     []string          `json:"supported_encodings"`
	ClientContextualInfo   struct {
		AppName string `json:"app_name"`
	} `json:"client_contextual_info"`
	ParagenCOTSummaryDisplay string `json:"paragen_cot_summary_display_override"`
	ForceParallelSwitch      string `json:"force_parallel_switch"`
}

type conversationMessage struct {
	ID     string `json:"id"`
	Author struct {
		Role string `json:"role"`
	} `json:"author"`
	Content struct {
		ContentType string   `json:"content_type"`
		Parts       []string `json:"parts"`
	} `json:"content"`
	Metadata struct {
		SelectedGitHubRepos    []json.RawMessage `json:"selected_github_repos"`
		SelectedAllGitHubRepos bool              `json:"selected_all_github_repos"`
		SerializationMetadata  struct {
			CustomSymbolOffsets []json.RawMessage `json:"custom_symbol_offsets"`
		} `json:"serialization_metadata"`
	} `json:"metadata"`
	CreateTime float64 `json:"create_time"`
}

func validateConversationPayload(body []byte) error {
	if len(body) == 0 || len(body) > maxRequestBodyBytes || !json.Valid(body) {
		return errors.New("conversation operation requires a valid bounded JSON body")
	}
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var payload conversationPayload
	if err := decoder.Decode(&payload); err != nil {
		return fmt.Errorf("conversation operation payload does not match Contract v1: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("conversation operation payload contains trailing JSON data")
	}
	if payload.Action != "next" || len(payload.Messages) == 0 || len(payload.Messages) > 1000 ||
		strings.TrimSpace(payload.Model) == "" || len(payload.Model) > 128 ||
		strings.TrimSpace(payload.ParentMessageID) == "" || len(payload.ParentMessageID) > 128 ||
		payload.ClientPrepareState != "none" || !payload.HistoryAndTrainingDisabled ||
		payload.ConversationMode.Kind != "primary_assistant" || !payload.EnableMessageFollowups ||
		len(payload.SystemHints) != 0 || !payload.SupportsBuffering ||
		len(payload.SupportedEncodings) != 1 || payload.SupportedEncodings[0] != "v1" ||
		payload.ClientContextualInfo.AppName != "chatgpt.com" ||
		payload.ParagenCOTSummaryDisplay != "allow" || payload.ForceParallelSwitch != "auto" {
		return errors.New("conversation operation payload contains unsupported or invalid Contract v1 values")
	}
	if payload.Timezone == "" || len(payload.Timezone) > 64 || payload.TimezoneOffsetMin < -840 || payload.TimezoneOffsetMin > 840 {
		return errors.New("conversation operation timezone is invalid")
	}
	if _, err := time.LoadLocation(payload.Timezone); err != nil {
		return errors.New("conversation operation timezone is not a valid IANA timezone")
	}
	seen := make(map[string]struct{}, len(payload.Messages))
	for _, message := range payload.Messages {
		if strings.TrimSpace(message.ID) == "" || len(message.ID) > 64 ||
			(message.Author.Role != "system" && message.Author.Role != "user" && message.Author.Role != "assistant") ||
			message.Content.ContentType != "text" || len(message.Content.Parts) != 1 ||
			len(message.Content.Parts[0]) > 1<<20 || message.CreateTime <= 0 ||
			len(message.Metadata.SelectedGitHubRepos) != 0 || message.Metadata.SelectedAllGitHubRepos ||
			len(message.Metadata.SerializationMetadata.CustomSymbolOffsets) != 0 {
			return errors.New("conversation operation supports only bounded plain-text messages")
		}
		if _, exists := seen[message.ID]; exists {
			return errors.New("conversation operation contains duplicate message IDs")
		}
		seen[message.ID] = struct{}{}
	}
	return nil
}

func rejectDuplicateJSONKeys(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	nodes := 0
	if err := consumeJSONValue(decoder, 0, &nodes); err != nil {
		return errors.New("conversation operation payload contains invalid or duplicate JSON keys")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("conversation operation payload contains trailing JSON data")
	}
	return nil
}

func consumeJSONValue(decoder *json.Decoder, depth int, nodes *int) error {
	*nodes = *nodes + 1
	if depth > 64 || *nodes > 100000 {
		return errors.New("JSON complexity limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("JSON object key is not a string")
			}
			normalized := strings.ToLower(key)
			if _, exists := seen[normalized]; exists {
				return errors.New("duplicate JSON object key")
			}
			seen[normalized] = struct{}{}
			if err := consumeJSONValue(decoder, depth+1, nodes); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return errors.New("unterminated JSON object")
		}
	case '[':
		for decoder.More() {
			if err := consumeJSONValue(decoder, depth+1, nodes); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return errors.New("unterminated JSON array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}
