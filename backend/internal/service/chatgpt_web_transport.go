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

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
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
		return nil, errors.New("ChatGPT Web transport requires a regular OpenAI OAuth account")
	}
	return account, nil
}

func (s *OpenAIGatewayService) newChatGPTWebClientForAccount(ctx context.Context, credentialAccount *Account) (*chatgptweb.Client, string, error) {
	if !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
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
	if !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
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
	if !credentialAccount.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) {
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
	credentialAccount, err := s.chatGPTWebCredentialAccount(ctx, account)
	if err != nil {
		return nil, err
	}
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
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
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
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
	if !isChatGPTWebUnauthorized(err) || emittedText || ctx.Err() != nil {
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
	Model    string `json:"model"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Stream        bool `json:"stream"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	Tools               []json.RawMessage `json:"tools"`
	ToolChoice          json.RawMessage   `json:"tool_choice"`
	Functions           []json.RawMessage `json:"functions"`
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
	if request.Model == "" || len(request.Messages) == 0 {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "model and messages are required")
		return nil, errors.New("ChatGPT Web request requires model and messages")
	}
	if len(request.Tools) > 0 || len(request.Functions) > 0 || len(request.ToolChoice) > 0 ||
		len(request.ResponseFormat) > 0 || request.Logprobs ||
		(request.N != nil && *request.N != 1) ||
		(request.Temperature != nil && *request.Temperature != 1) ||
		(request.TopP != nil && *request.TopP != 1) ||
		(request.PresencePenalty != nil && *request.PresencePenalty != 0) ||
		(request.FrequencyPenalty != nil && *request.FrequencyPenalty != 0) ||
		request.MaxTokens != nil || request.MaxCompletionTokens != nil ||
		(len(request.Stop) > 0 && string(request.Stop) != "null") {
		writeChatGPTWebClientError(c, http.StatusBadRequest, "ChatGPT Web transport supports text-only chat without tools, JSON mode, sampling controls, or output-token limits")
		return nil, errors.New("unsupported ChatGPT Web chat-completions parameter")
	}

	messages := make([]chatgptweb.Message, 0, len(request.Messages))
	for index, message := range request.Messages {
		role := strings.TrimSpace(message.Role)
		switch role {
		case "system", "developer", "user", "assistant":
		default:
			writeChatGPTWebClientError(c, http.StatusBadRequest, fmt.Sprintf("messages[%d].role is not supported by ChatGPT Web transport", index))
			return nil, fmt.Errorf("unsupported ChatGPT Web message role %q", role)
		}
		content, err := chatGPTWebMessageContent(message.Content)
		if err != nil {
			writeChatGPTWebClientError(c, http.StatusBadRequest, fmt.Sprintf("messages[%d].content must contain text only", index))
			return nil, err
		}
		messages = append(messages, chatgptweb.Message{Role: role, Content: content})
	}

	billingModel := resolveOpenAIForwardModel(account, request.Model, defaultMappedModel)
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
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

	// Web does not return the official API usage contract. Mark estimates
	// on both unary and streaming Chat Completions as on the Responses adapter.
	c.Header("X-Sub2API-Usage-Estimated", "true")
	var output strings.Builder
	var firstToken *int
	if request.Stream {
		roleSent := false
		writeChunk := func(delta map[string]any, finishReason any, usage *OpenAIUsage) error {
			return writeChatGPTWebSSEChunk(c, completionID, request.Model, created, delta, finishReason, usage)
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
				return result, err
			}
			return nil, chatGPTWebFailoverError(ctx, err)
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
		if err := writeChunk(map[string]any{}, "stop", usage); err != nil {
			result.ClientDisconnect = true
			return result, err
		}
		if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
			result.ClientDisconnect = true
			return result, err
		}
		c.Writer.Flush()
		return result, nil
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
		_, _ = output.WriteString(event.Text)
		if firstToken == nil && event.Text != "" {
			elapsed := int(time.Since(started).Milliseconds())
			firstToken = &elapsed
		}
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
		if output.Len() > 0 {
			return result, err
		}
		return nil, chatGPTWebFailoverError(ctx, err)
	}
	if output.Len() == 0 {
		return nil, errors.New("ChatGPT Web completed without visible assistant text")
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
		"usage": gin.H{
			"prompt_tokens":     result.Usage.InputTokens,
			"completion_tokens": result.Usage.OutputTokens,
			"total_tokens":      result.Usage.InputTokens + result.Usage.OutputTokens,
		},
	})
	return result, nil
}

func chatGPTWebMessageContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", errors.New("message content is empty")
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil || len(parts) == 0 {
		return "", errors.New("message content must be a string or text parts")
	}
	var builder strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "text", "input_text", "output_text":
			_, _ = builder.WriteString(part.Text)
		default:
			return "", fmt.Errorf("unsupported ChatGPT Web content part type %q", part.Type)
		}
	}
	return builder.String(), nil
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
	}
	outputTokens := fallback(output)
	if err == nil {
		if encoded, countErr := codec.Count(output); countErr == nil {
			outputTokens = encoded
		}
	}
	return OpenAIUsage{InputTokens: input, OutputTokens: outputTokens}
}

func writeChatGPTWebSSEChunk(c *gin.Context, id, model string, created int64, delta map[string]any, finishReason any, usage *OpenAIUsage) error {
	choice := gin.H{"index": 0, "delta": delta, "finish_reason": finishReason}
	chunk := gin.H{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []gin.H{choice},
	}
	if usage != nil {
		chunk["usage"] = gin.H{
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
	c.JSON(status, gin.H{"error": gin.H{"type": "invalid_request_error", "message": message}})
}

func chatGPTWebFailoverError(ctx context.Context, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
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
