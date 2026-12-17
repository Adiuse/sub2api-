package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

const chatGPTWebFailoverResponseBody = `{"error":{"type":"upstream_error","message":"ChatGPT Web upstream request failed"}}`

type chatGPTWebTransportContextKey struct{}

func WithChatGPTWebTransport(ctx context.Context) context.Context {
	return context.WithValue(ctx, chatGPTWebTransportContextKey{}, true)
}

func IsChatGPTWebTransport(ctx context.Context) bool {
	enabled, _ := ctx.Value(chatGPTWebTransportContextKey{}).(bool)
	return enabled
}

func (s *OpenAIGatewayService) chatGPTWebCredentialAccount(_ context.Context, account *Account) (*Account, error) {
	if !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
		return nil, errors.New("ChatGPT Web requires an eligible OpenAI account")
	}
	return account, nil
}

func (s *OpenAIGatewayService) newChatGPTWebClientForAccount(ctx context.Context, credentialAccount *Account) (*chatgptweb.Client, string, error) {
	if credentialAccount.IsBrowserOnly() || !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
		return nil, "", errors.New("ChatGPT Web transport requires a regular OpenAI OAuth account")
	}
	token, authMode, err := s.GetAccessToken(ctx, credentialAccount)
	if err != nil {
		return nil, "", fmt.Errorf("get ChatGPT Web access token: %w", err)
	}
	if authMode != "oauth" {
		return nil, "", errors.New("ChatGPT Web transport requires OAuth authentication")
	}
	client, err := s.newChatGPTWebClientWithToken(ctx, credentialAccount, token)
	return client, token, err
}

func (s *OpenAIGatewayService) newChatGPTWebClientWithToken(ctx context.Context, credentialAccount *Account, token string) (*chatgptweb.Client, error) {
	if credentialAccount.IsBrowserOnly() || !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
		return nil, errors.New("ChatGPT Web transport requires a regular OpenAI OAuth account")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("ChatGPT Web access token is empty")
	}

	proxyURL := ""
	if credentialAccount.Proxy != nil && credentialAccount.Proxy.IsActive() && !credentialAccount.Proxy.IsExpired(time.Now()) {
		proxyURL = credentialAccount.Proxy.URL()
	}

	brokerURL := ""
	brokerKey := ""
	brokerTimeout := 0
	if s.cfg != nil {
		brokerURL = s.cfg.Gateway.ChatGPTWebRequirementsBrokerURL
		brokerKey = s.cfg.Gateway.ChatGPTWebRequirementsBrokerKey
		brokerTimeout = s.cfg.Gateway.ChatGPTWebRequirementsBrokerTimeoutSeconds
	}
	requirements, err := chatgptweb.NewHTTPRequirementsBroker(
		brokerURL,
		brokerKey,
		time.Duration(brokerTimeout)*time.Second,
	)
	if err != nil {
		return nil, fmt.Errorf("configure ChatGPT Web requirements broker: %w", err)
	}

	return chatgptweb.New(chatgptweb.Config{
		Upstream:           s.httpUpstream,
		AccessToken:        token,
		ChatGPTAccountID:   credentialAccount.GetChatGPTAccountID(),
		DeviceID:           credentialAccount.GetOpenAIDeviceID(),
		UserAgent:          credentialAccount.GetOpenAIUserAgent(),
		ProxyURL:           proxyURL,
		AccountID:          credentialAccount.ID,
		AccountConcurrency: credentialAccount.Concurrency,
		Requirements:       requirements,
	})
}

func (s *OpenAIGatewayService) refreshChatGPTWebAccessToken(ctx context.Context, credentialAccount *Account, rejectedToken string) (string, error) {
	if credentialAccount.IsBrowserOnly() || !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
		return "", errors.New("ChatGPT Web transport requires a regular OpenAI OAuth account")
	}
	if s.openAITokenProvider == nil {
		return "", errors.New("OpenAI OAuth token provider is not configured")
	}
	return s.openAITokenProvider.refreshAccessTokenAfterRejection(ctx, credentialAccount, rejectedToken)
}

func isChatGPTWebUnauthorized(err error) bool {
	var upstreamErr *chatgptweb.UpstreamError
	return errors.As(err, &upstreamErr) && upstreamErr.StatusCode == http.StatusUnauthorized
}

func (s *OpenAIGatewayService) FetchChatGPTWebModels(ctx context.Context, account *Account) ([]chatgptweb.Model, error) {
	if policy, pinned := browserAgentPolicy(ctx); pinned {
		if account == nil || account.ID != policy.AccountID || s.browserAgentService == nil {
			return nil, errors.New("pinned browser catalog is unavailable")
		}
		return s.browserAgentService.Models(ctx, account.ID)
	}
	credentialAccount, err := s.chatGPTWebCredentialAccount(ctx, account)
	if err != nil {
		return nil, err
	}
	if s.browserAgentService != nil {
		bound, bindingErr := s.browserAgentService.HasBinding(ctx, credentialAccount.ID)
		if bindingErr != nil {
			return nil, fmt.Errorf("check ChatGPT Browser Agent binding: %w", bindingErr)
		}
		if bound {
			return s.browserAgentService.Models(ctx, credentialAccount.ID)
		}
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)))
	client, rejectedToken, err := s.newChatGPTWebClientForAccount(ctx, credentialAccount)
	if err != nil {
		return nil, err
	}
	models, err := client.Models(ctx)
	if !isChatGPTWebUnauthorized(err) || ctx.Err() != nil {
		return models, err
	}

	token, refreshErr := s.refreshChatGPTWebAccessToken(ctx, credentialAccount, rejectedToken)
	if refreshErr != nil {
		return nil, fmt.Errorf("ChatGPT Web rejected the OAuth access token and refresh failed: %w", refreshErr)
	}
	client, err = s.newChatGPTWebClientWithToken(ctx, credentialAccount, token)
	if err != nil {
		return nil, err
	}
	return client.Models(ctx)
}

func (s *OpenAIGatewayService) streamChatGPTWebWithAuthRetry(
	ctx context.Context,
	account *Account,
	model string,
	messages []chatgptweb.Message,
	emit func(chatgptweb.Event) error,
) error {
	if emit == nil {
		return errors.New("ChatGPT Web stream callback is nil")
	}
	credentialAccount, err := s.chatGPTWebCredentialAccount(ctx, account)
	if err != nil {
		return err
	}
	if boundAccountID, hasBindingSnapshot := browserAgentBindingFromContext(ctx); hasBindingSnapshot {
		if boundAccountID != credentialAccount.ID || s.browserAgentService == nil {
			return preserveBrowserAgentExecutionError(errors.New("browser agent binding snapshot does not match the selected account"))
		}
		// Once a request starts on a bound account, revocation or ownership loss
		// must fail this request rather than silently switching to OAuth.
		return preserveBrowserAgentExecutionError(s.browserAgentService.Stream(ctx, credentialAccount.ID, model, messages, emit))
	}
	if s.browserAgentService != nil {
		bound, bindingErr := s.browserAgentService.HasBinding(ctx, credentialAccount.ID)
		if bindingErr != nil {
			return preserveBrowserAgentExecutionError(fmt.Errorf("check ChatGPT Browser Agent binding: %w", bindingErr))
		}
		if bound {
			return preserveBrowserAgentExecutionError(s.browserAgentService.Stream(ctx, credentialAccount.ID, model, messages, emit))
		}
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)))
	client, rejectedToken, err := s.newChatGPTWebClientForAccount(ctx, credentialAccount)
	if err != nil {
		return err
	}

	emittedText := false
	err = client.Stream(ctx, model, messages, func(event chatgptweb.Event) error {
		if event.Text != "" {
			emittedText = true
		}
		return emit(event)
	})
	if !shouldRetryChatGPTWebUnauthorized(ctx, err, emittedText) {
		return err
	}

	token, refreshErr := s.refreshChatGPTWebAccessToken(ctx, credentialAccount, rejectedToken)
	if refreshErr != nil {
		return fmt.Errorf("ChatGPT Web rejected the OAuth access token and refresh failed: %w", refreshErr)
	}
	client, err = s.newChatGPTWebClientWithToken(ctx, credentialAccount, token)
	if err != nil {
		return err
	}
	return client.Stream(ctx, model, messages, emit)
}

type chatGPTWebChatRequest struct {
	Model         string                  `json:"model"`
	Messages      []apicompat.ChatMessage `json:"messages"`
	Stream        bool                    `json:"stream"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	Tools               []json.RawMessage `json:"tools"`
	ToolChoice          json.RawMessage   `json:"tool_choice"`
	Functions           []json.RawMessage `json:"functions"`
	FunctionCall        json.RawMessage   `json:"function_call"`
	ParallelToolCalls   *bool             `json:"parallel_tool_calls"`
	ResponseFormat      json.RawMessage   `json:"response_format"`
	Temperature         *float64          `json:"temperature"`
	TopP                *float64          `json:"top_p"`
	PresencePenalty     *float64          `json:"presence_penalty"`
	FrequencyPenalty    *float64          `json:"frequency_penalty"`
	MaxTokens           *int              `json:"max_tokens"`
	MaxCompletionTokens *int              `json:"max_completion_tokens"`
	N                   *int              `json:"n"`
	Stop                json.RawMessage   `json:"stop"`
	Logprobs            bool              `json:"logprobs"`
}

func (s *OpenAIGatewayService) ForwardChatGPTWeb(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	defaultMappedModel string,
) (*OpenAIForwardResult, error) {
	ctx, _, err := s.checkAgentContent(ctx, c, account, body)
	if err != nil {
		return nil, err
	}
	var request chatGPTWebChatRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if !json.Valid(body) {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "Failed to parse ChatGPT Web chat request")
		return nil, errors.New("invalid ChatGPT Web chat request")
	}
	if err := decoder.Decode(&request); err != nil {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "Invalid or unsupported ChatGPT Web chat field")
		return nil, err
	}
	request.Model = strings.TrimSpace(request.Model)
	if request.Model == "" || len(request.Messages) == 0 || len(request.Messages) > 1000 {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "model and messages are required")
		return nil, errors.New("ChatGPT Web request requires model and messages")
	}
	if request.Logprobs ||
		(request.N != nil && *request.N != 1) ||
		(request.Temperature != nil && *request.Temperature != 1) ||
		(request.TopP != nil && *request.TopP != 1) ||
		(request.PresencePenalty != nil && *request.PresencePenalty != 0) ||
		(request.FrequencyPenalty != nil && *request.FrequencyPenalty != 0) {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "ChatGPT Web transport does not support non-default sampling controls, logprobs or multiple candidates")
		return nil, errors.New("unsupported ChatGPT Web chat-completions parameter")
	}

	ctx, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	messages, compatibility, err := parseWebLocalChat(ctx, body, request)
	if err != nil {
		writeChatGPTWebClientError(c, http.StatusBadRequest, err.Error())
		return nil, err
	}
	if len(messages) > 1000 {
		writeChatGPTWebClientError(c, 400, "too many Web messages")
		return nil, errors.New("too many Web messages")
	}
	if err := chatgptweb.ValidateMessages(ctx, messages); err != nil {
		writeChatGPTWebClientError(c, 400, err.Error())
		return nil, err
	}
	messages = compatibility.prepare(messages)
	if len(messages) > 1000 {
		writeChatGPTWebClientError(c, 400, "Too many Web messages after compatibility instructions")
		return nil, errors.New("too many Web messages after local compatibility instructions")
	}
	billingModel := resolveOpenAIForwardModel(account, request.Model, defaultMappedModel)
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)))
	started := time.Now()
	created := started.Unix()
	completionID := "chatcmpl_" + newChatGPTWebID()
	result := &OpenAIForwardResult{
		RequestID:        newChatGPTWebID(),
		ResponseID:       completionID,
		Model:            request.Model,
		BillingModel:     billingModel,
		UpstreamModel:    upstreamModel,
		UpstreamEndpoint: "/backend-api/f/conversation",
		Stream:           request.Stream,
	}

	ctx = context.WithValue(ctx, browserGatewayRequestIDKey{}, result.RequestID)
	// Web does not return the official API usage contract. Mark estimates
	// on both unary and streaming Chat Completions as on the Responses adapter.
	c.Header("X-Sub2API-Usage-Estimated", "true")
	var output strings.Builder
	var firstToken *int
	if request.Stream && !compatibility.active() {
		roleSent := false
		writeChunk := func(delta map[string]any, finishReason any, usage *OpenAIUsage) error {
			return writeChatGPTWebSSEChunk(c, completionID, request.Model, created, delta, finishReason, request.StreamOptions.IncludeUsage, usage)
		}
		err := s.streamChatGPTWebWithAuthRetry(ctx, account, upstreamModel, messages, func(event chatgptweb.Event) error {
			if event.ConversationID != "" {
				result.ResponseID = event.ConversationID
			} else if event.MessageID != "" && result.ResponseID == completionID {
				result.ResponseID = event.MessageID
			}
			if event.Model != "" {
				result.UpstreamResponseModel = event.Model
			}
			if event.Text == "" {
				return nil
			}
			if c.Request.Context().Err() != nil {
				return c.Request.Context().Err()
			}
			if firstToken == nil {
				elapsed := int(time.Since(started).Milliseconds())
				firstToken = &elapsed
			}
			_, _ = output.WriteString(event.Text)
			if !roleSent {
				c.Header("Content-Type", "text/event-stream; charset=utf-8")
				c.Header("Cache-Control", "no-cache")
				c.Header("Connection", "keep-alive")
				if err := writeChunk(map[string]any{"role": "assistant"}, nil, nil); err != nil {
					return err
				}
				roleSent = true
			}
			return writeChunk(map[string]any{"content": event.Text}, nil, nil)
		})
		result.Duration = time.Since(started)
		result.FirstTokenMs = firstToken
		result.Usage = estimateChatGPTWebUsage(upstreamModel, messages, output.String())
		if err != nil {
			if c.Request.Context().Err() != nil {
				result.ClientDisconnect = true
				return result, err
			}
			if output.Len() > 0 {
				if _, pinned := browserAgentPolicy(ctx); pinned {
					writeWebLocalOutputError(c)
				}
				return result, err
			}
			return nil, finishWebDispatchError(ctx, c, err)
		}
		if output.Len() == 0 {
			return nil, errors.New("ChatGPT Web completed without visible assistant text")
		}
		if !roleSent {
			c.Header("Content-Type", "text/event-stream; charset=utf-8")
			c.Header("Cache-Control", "no-cache")
			c.Header("Connection", "keep-alive")
			if err := writeChunk(map[string]any{"role": "assistant"}, nil, nil); err != nil {
				result.ClientDisconnect = true
				return result, err
			}
		}
		var usage *OpenAIUsage
		if request.StreamOptions.IncludeUsage {
			usage = &result.Usage
		}
		if err := writeChunk(map[string]any{}, "stop", nil); err != nil {
			result.ClientDisconnect = true
			return result, err
		}
		if usage != nil {
			if err := writeChunk(map[string]any{}, nil, usage); err != nil {
				result.ClientDisconnect = true
				return result, err
			}
		}
		if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
			result.ClientDisconnect = true
			return result, err
		}
		c.Writer.Flush()
		return result, nil
	}

	err = s.streamChatGPTWebWithAuthRetry(ctx, account, upstreamModel, messages, func(event chatgptweb.Event) error {
		if event.ConversationID != "" {
			result.ResponseID = event.ConversationID
		} else if event.MessageID != "" && result.ResponseID == completionID {
			result.ResponseID = event.MessageID
		}
		if event.Model != "" {
			result.UpstreamResponseModel = event.Model
		}
		if firstToken == nil && event.Text != "" {
			elapsed := int(time.Since(started).Milliseconds())
			firstToken = &elapsed
		}
		if compatibility.active() && len(event.Text) > webLocalMaxOutputBytes-output.Len() {
			return errors.New("web local output exceeded buffer limit")
		}
		_, _ = output.WriteString(event.Text)
		return nil
	})
	result.Duration = time.Since(started)
	result.FirstTokenMs = firstToken
	result.Usage = estimateChatGPTWebUsage(upstreamModel, messages, output.String())
	if err != nil {
		if c.Request.Context().Err() != nil {
			result.ClientDisconnect = true
			return result, err
		}
		// Never silently replay a partially executed, billable generation.
		if output.Len() > 0 || (compatibility.active() && firstToken != nil) {
			if _, pinned := browserAgentPolicy(ctx); pinned {
				writeWebLocalOutputError(c)
			}
			return result, err
		}
		return nil, finishWebDispatchError(ctx, c, err)
	}
	if output.Len() == 0 {
		return nil, errors.New("ChatGPT Web completed without visible assistant text")
	}
	if compatibility.active() {
		local, parseErr := compatibility.parseForwardOutput(ctx, upstreamModel, output.String(), result)
		if parseErr != nil {
			writeWebLocalOutputError(c)
			return result, parseErr
		}
		if err := writeWebLocalChat(c, request, completionID, created, result.Usage, compatibility, local); err != nil {
			return result, err
		}
		return result, nil
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      completionID,
		"object":  "chat.completion",
		"created": created,
		"model":   request.Model,
		"choices": []gin.H{{
			"index": 0,
			"message": gin.H{
				"role":    "assistant",
				"content": output.String(),
			},
			"finish_reason": "stop",
		}},
		"usage": nil,
		"sub2api_usage_estimate": gin.H{
			"prompt_tokens":     result.Usage.InputTokens,
			"completion_tokens": result.Usage.OutputTokens,
			"total_tokens":      result.Usage.InputTokens + result.Usage.OutputTokens,
		},
	})
	return result, nil
}

func estimateChatGPTWebUsage(model string, messages []chatgptweb.Message, output string) OpenAIUsage {
	codec, err := openAIInputTokensCodecForModel(model)
	fallback := func(value string) int {
		count := len([]rune(value)) / 4
		if count < 1 && strings.TrimSpace(value) != "" {
			return 1
		}
		return count
	}
	input := 0
	for _, message := range messages {
		count := fallback(message.Content)
		if err == nil {
			if encoded, countErr := codec.Count(message.Content); countErr == nil {
				count = encoded
			}
		}
		input += count + 4
		for _, a := range message.Attachments {
			if a.Width == 0 {
				value := string(a.Data)
				n := fallback(value)
				if err == nil {
					if measured, countErr := codec.Count(value); countErr == nil {
						n = measured
					}
				}
				input += n
			}
		}
	}
	outputTokens := fallback(output)
	if err == nil {
		if encoded, countErr := codec.Count(output); countErr == nil {
			outputTokens = encoded
		}
	}
	return OpenAIUsage{InputTokens: input, OutputTokens: outputTokens}
}

func writeChatGPTWebSSEChunk(c *gin.Context, id, model string, created int64, delta map[string]any, finishReason any, includeUsage bool, usage *OpenAIUsage) error {
	choice := gin.H{"index": 0, "delta": delta, "finish_reason": finishReason}
	chunk := gin.H{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []gin.H{choice},
	}
	if includeUsage {
		chunk["usage"] = nil
	}
	if usage != nil {
		chunk["choices"] = []gin.H{}
		chunk["usage"] = nil
		chunk["sub2api_usage_estimate"] = gin.H{
			"prompt_tokens":     usage.InputTokens,
			"completion_tokens": usage.OutputTokens,
			"total_tokens":      usage.InputTokens + usage.OutputTokens,
		}
	}
	payload, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", payload); err != nil {
		return err
	}
	c.Writer.Flush()
	return nil
}

func writeChatGPTWebClientError(c *gin.Context, status int, message string) {
	kind := "invalid_request_error"
	if status == http.StatusTooManyRequests {
		kind = "rate_limit_error"
	} else if status >= 500 {
		kind = "upstream_error"
	}
	writeWebError(c, status, kind, kind, message)
}

func writeWebError(c *gin.Context, status int, kind, code, message string) {
	payload := gin.H{"error": gin.H{"type": kind, "code": code, "message": message}}
	if c.Writer.Written() {
		// Before conversion finishes only queue heartbeats may have been
		// written. No Responses lifecycle event has consumed sequence 0.
		if c.Request != nil && strings.HasSuffix(c.Request.URL.Path, "/responses") {
			payload = gin.H{"type": "error", "code": code, "message": message, "param": nil, "sequence_number": 0}
		}
		data, _ := json.Marshal(payload)
		if _, err := fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", data); err == nil {
			c.Writer.Flush()
		}
		return
	}
	c.JSON(status, payload)
}

var errBrowserAgentOffline = errors.New("the paired ChatGPT Browser Agent is offline or not ready")
var errBrowserAgentBusy = errors.New("the paired ChatGPT Browser Agent has no free slots")

func finishWebDispatchError(ctx context.Context, c *gin.Context, err error) error {
	if _, pinned := browserAgentPolicy(ctx); pinned && ctx.Err() == nil {
		var upstream *chatgptweb.UpstreamError
		switch {
		case errors.Is(err, errBrowserAgentOffline):
			writeChatGPTWebClientError(c, http.StatusServiceUnavailable, "Pinned Browser Agent is offline or not ready")
		case errors.Is(err, context.DeadlineExceeded):
			writeChatGPTWebClientError(c, http.StatusGatewayTimeout, "Pinned Browser Agent timed out")
		case errors.Is(err, errBrowserAgentBusy), errors.As(err, &upstream) && upstream.StatusCode == http.StatusTooManyRequests:
			writeChatGPTWebClientError(c, http.StatusTooManyRequests, "Pinned Browser Agent is rate or concurrency limited")
		case errors.As(err, &upstream) && (upstream.StatusCode == http.StatusUnauthorized || upstream.StatusCode == http.StatusForbidden):
			writeChatGPTWebClientError(c, http.StatusServiceUnavailable, "Pinned browser profile needs authentication or user interaction")
		case errors.As(err, &upstream) && upstream.StatusCode == http.StatusBadRequest:
			writeChatGPTWebClientError(c, http.StatusBadRequest, "Model or converted payload exceeds the Browser Agent contract")
		}
	}
	return chatGPTWebFailoverError(ctx, err)
}

func shouldRetryChatGPTWebUnauthorized(ctx context.Context, err error, emittedText bool) bool {
	if err == nil || emittedText || (ctx != nil && ctx.Err() != nil) {
		return false
	}
	var attachmentErr *chatgptweb.AttachmentTurnError
	if errors.As(err, &attachmentErr) {
		// An attachment upload may already have succeeded. Retrying this turn
		// can create duplicate upstream files, so never refresh/replay it.
		return false
	}
	return isChatGPTWebUnauthorized(err)
}

type browserAgentExecutionError struct {
	err error
}

func (e *browserAgentExecutionError) Error() string {
	if e == nil || e.err == nil {
		return "ChatGPT Browser Agent request failed"
	}
	return e.err.Error()
}

func (e *browserAgentExecutionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func preserveBrowserAgentExecutionError(err error) error {
	if err == nil {
		return nil
	}
	return &browserAgentExecutionError{err: err}
}

func chatGPTWebFailoverError(ctx context.Context, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if _, pinned := browserAgentPolicy(ctx); pinned {
		return err
	}
	// A Browser Agent binding is an identity boundary, not an ordinary pooled
	// OAuth account. Never turn its failures into a retry on another account.
	if _, bound := browserAgentBindingFromContext(ctx); bound {
		return err
	}
	var browserAgentErr *browserAgentExecutionError
	if errors.As(err, &browserAgentErr) {
		return err
	}
	var attachmentErr *chatgptweb.AttachmentTurnError
	if errors.As(err, &attachmentErr) {
		return err
	}
	var brokerErr *chatgptweb.RequirementsBrokerError
	if errors.As(err, &brokerErr) {
		return err
	}
	var upstreamErr *chatgptweb.UpstreamError
	if errors.As(err, &upstreamErr) {
		if upstreamErr.StatusCode == http.StatusBadRequest || upstreamErr.StatusCode == http.StatusUnprocessableEntity {
			return err
		}
		status := upstreamErr.StatusCode
		if status < 500 && status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusTooManyRequests {
			status = http.StatusBadGateway
		}
		return &UpstreamFailoverError{
			StatusCode:   status,
			ResponseBody: []byte(chatGPTWebFailoverResponseBody),
		}
	}
	return &UpstreamFailoverError{
		StatusCode:   http.StatusBadGateway,
		ResponseBody: []byte(chatGPTWebFailoverResponseBody),
	}
}

func newChatGPTWebID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(value[:])
}
