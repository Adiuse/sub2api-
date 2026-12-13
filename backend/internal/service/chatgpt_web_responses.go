package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

// The adapter supports the independent Web text-output and bounded attachment
// protocol. Reject unsupported fields rather than silently ignoring them.
type chatGPTWebResponsesInput struct {
	model    string
	stream   bool
	messages []chatgptweb.Message
}

func parseChatGPTWebResponses(body []byte) (chatGPTWebResponsesInput, error) {
	return parseChatGPTWebResponsesContext(context.Background(), body)
}

func parseChatGPTWebResponsesContext(ctx context.Context, body []byte) (chatGPTWebResponsesInput, error) {
	var input chatGPTWebResponsesInput
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return input, errors.New("invalid Responses request")
	}
	for key, value := range fields {
		switch key {
		case "model", "input", "instructions", "stream", "store":
		case "tools":
			var tools []json.RawMessage
			if json.Unmarshal(value, &tools) != nil || len(tools) != 0 {
				return input, errors.New("ChatGPT Web does not support custom tools")
			}
		case "tool_choice":
			if !webDefaultChoice(value) {
				return input, errors.New("ChatGPT Web does not support tool choice")
			}
		case "temperature", "top_p":
			var n *float64
			if json.Unmarshal(value, &n) != nil || (n != nil && *n != 1) {
				return input, fmt.Errorf("ChatGPT Web does not support non-default %s", key)
			}
		case "text":
			if string(value) != "null" {
				var format struct {
					Format json.RawMessage `json:"format"`
				}
				if decodeWebPart(value, &format) != nil || !webTextFormat(format.Format) {
					return input, errors.New("ChatGPT Web does not support structured output")
				}
			}
		case "parallel_tool_calls":
			var flag *bool
			if json.Unmarshal(value, &flag) != nil {
				return input, errors.New("invalid parallel_tool_calls")
			}
		default:
			if string(value) != "null" {
				return input, fmt.Errorf("ChatGPT Web Responses does not support %s", key)
			}
		}
	}
	if json.Unmarshal(fields["model"], &input.model) != nil || strings.TrimSpace(input.model) == "" {
		return input, errors.New("model is required")
	}
	for _, key := range []string{"stream", "store"} {
		if raw, ok := fields[key]; ok {
			var flag bool
			if json.Unmarshal(raw, &flag) != nil {
				return input, fmt.Errorf("%s must be boolean", key)
			}
			if key == "stream" {
				input.stream = flag
			}
		}
	}
	if raw, ok := fields["instructions"]; ok {
		var instructions string
		if json.Unmarshal(raw, &instructions) != nil {
			return input, errors.New("instructions must be text")
		}
		if instructions != "" {
			input.messages = append(input.messages, chatgptweb.Message{Role: "developer", Content: instructions})
		}
	}
	var text string
	if json.Unmarshal(fields["input"], &text) == nil && text != "" {
		input.messages = append(input.messages, chatgptweb.Message{Role: "user", Content: text})
		return input, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(fields["input"], &items) != nil || len(items) == 0 || len(items) > 1000 {
		return input, errors.New("input must contain messages (maximum 1000)")
	}
	for i, raw := range items {
		var itemFields map[string]json.RawMessage
		if json.Unmarshal(raw, &itemFields) != nil || itemFields == nil {
			return input, fmt.Errorf("input[%d] is not an object", i)
		}
		for key := range itemFields {
			switch key {
			case "type", "role", "content", "id", "status":
			default:
				return input, fmt.Errorf("input[%d] has unsupported field %s", i, key)
			}
		}
		var item struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil {
			return input, fmt.Errorf("input[%d] is invalid", i)
		}
		if item.Type != "" && item.Type != "message" {
			return input, fmt.Errorf("input[%d] is not a supported message", i)
		}
		switch item.Role {
		case "user", "assistant", "developer", "system":
		default:
			return input, fmt.Errorf("input[%d] has an unsupported role", i)
		}
		message, err := parseWebMessage(ctx, item.Role, item.Content)
		if err != nil || (message.Content == "" && len(message.Attachments) == 0) {
			return input, fmt.Errorf("input[%d] has invalid or unsupported content", i)
		}
		input.messages = append(input.messages, message)
	}
	if err := chatgptweb.ValidateMessages(ctx, input.messages); err != nil {
		return input, err
	}
	return input, nil
}

func ValidateChatGPTWebResponses(body []byte) error {
	_, err := parseChatGPTWebResponses(body)
	return err
}

func ValidateChatGPTWebResponsesContext(ctx context.Context, body []byte) error {
	ctx, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	_, err := parseChatGPTWebResponsesContext(ctx, body)
	return err
}

type chatGPTWebResponseOutput struct {
	c                    *gin.Context
	id, messageID, model string
	created              int64
	sequence             int
}

func chatGPTWebResponsePart(text string) gin.H {
	return gin.H{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}
}
func (o *chatGPTWebResponseOutput) message(status string, parts []gin.H) gin.H {
	return gin.H{"id": o.messageID, "type": "message", "role": "assistant", "status": status, "content": parts}
}
func (o *chatGPTWebResponseOutput) response(status string, items []gin.H, usage *OpenAIUsage) gin.H {
	result := gin.H{"id": o.id, "object": "response", "created_at": o.created, "status": status, "model": o.model, "output": items, "error": nil, "incomplete_details": nil, "usage": nil}
	if usage != nil {
		result["sub2api_usage_estimate"] = gin.H{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens, "total_tokens": usage.InputTokens + usage.OutputTokens}
	}
	return result
}
func (o *chatGPTWebResponseOutput) event(typ string, data gin.H) error {
	data["type"] = typ
	data["sequence_number"] = o.sequence
	o.sequence++
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(o.c.Writer, "event: %s\ndata: %s\n\n", typ, payload); err != nil {
		return err
	}
	o.c.Writer.Flush()
	return nil
}
func (o *chatGPTWebResponseOutput) start() error {
	o.c.Header("Content-Type", "text/event-stream; charset=utf-8")
	o.c.Header("Cache-Control", "no-cache")
	for _, typ := range []string{"response.created", "response.in_progress"} {
		if err := o.event(typ, gin.H{"response": o.response("in_progress", []gin.H{}, nil)}); err != nil {
			return err
		}
	}
	if err := o.event("response.output_item.added", gin.H{"output_index": 0, "item": o.message("in_progress", []gin.H{})}); err != nil {
		return err
	}
	return o.event("response.content_part.added", gin.H{"item_id": o.messageID, "output_index": 0, "content_index": 0, "part": chatGPTWebResponsePart("")})
}
func (o *chatGPTWebResponseOutput) delta(text string) error {
	return o.event("response.output_text.delta", gin.H{"item_id": o.messageID, "output_index": 0, "content_index": 0, "delta": text, "logprobs": []any{}})
}
func (o *chatGPTWebResponseOutput) finish(text string, usage OpenAIUsage) error {
	part := chatGPTWebResponsePart(text)
	message := o.message("completed", []gin.H{part})
	if err := o.event("response.output_text.done", gin.H{"item_id": o.messageID, "output_index": 0, "content_index": 0, "text": text, "logprobs": []any{}}); err != nil {
		return err
	}
	if err := o.event("response.content_part.done", gin.H{"item_id": o.messageID, "output_index": 0, "content_index": 0, "part": part}); err != nil {
		return err
	}
	if err := o.event("response.output_item.done", gin.H{"output_index": 0, "item": message}); err != nil {
		return err
	}
	return o.event("response.completed", gin.H{"response": o.response("completed", []gin.H{message}, &usage)})
}

// ForwardChatGPTWebResponses uses the same OAuth-only upstream and retry path
// as Chat Completions. Scheduling, moderation and billing remain in Responses.
func (s *OpenAIGatewayService) ForwardChatGPTWebResponses(ctx context.Context, c *gin.Context, account *Account, body []byte, clientModel string) (*OpenAIForwardResult, error) {
	ctx, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	input, err := parseChatGPTWebResponsesContext(ctx, body)
	if err != nil {
		writeChatGPTWebClientError(c, http.StatusBadRequest, err.Error())
		return nil, err
	}
	if clientModel == "" {
		clientModel = input.model
	}
	billingModel := resolveOpenAIForwardModel(account, input.model, "")
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	started := time.Now()
	o := &chatGPTWebResponseOutput{c: c, id: "resp_" + newChatGPTWebID(), messageID: "msg_" + newChatGPTWebID(), model: clientModel, created: started.Unix()}
	result := &OpenAIForwardResult{RequestID: newChatGPTWebID(), ResponseID: o.id, Model: clientModel, BillingModel: billingModel, UpstreamModel: upstreamModel, UpstreamEndpoint: "/backend-api/f/conversation", Stream: input.stream}
	c.Header("X-Sub2API-Usage-Estimated", "true")
	var text strings.Builder
	var firstToken *int
	err = s.streamChatGPTWebWithAuthRetry(ctx, account, upstreamModel, input.messages, func(event chatgptweb.Event) error {
		if event.Model != "" {
			result.UpstreamResponseModel = event.Model
		}
		if event.Text == "" {
			return nil
		}
		if err := c.Request.Context().Err(); err != nil {
			return err
		}
		first := firstToken == nil
		if first {
			elapsed := int(time.Since(started).Milliseconds())
			firstToken = &elapsed
		}
		_, _ = text.WriteString(event.Text)
		if input.stream {
			if first {
				if err := o.start(); err != nil {
					return err
				}
			}
			return o.delta(event.Text)
		}
		return nil
	})
	result.Duration = time.Since(started)
	result.FirstTokenMs = firstToken
	result.Usage = estimateChatGPTWebUsage(upstreamModel, input.messages, text.String())
	if err != nil {
		if c.Request.Context().Err() != nil {
			result.ClientDisconnect = true
			return result, err
		}
		if text.Len() > 0 {
			return result, err
		}
		return nil, chatGPTWebFailoverError(ctx, err)
	}
	if text.Len() == 0 {
		return nil, errors.New("ChatGPT Web completed without visible assistant text")
	}
	if input.stream {
		if err := o.finish(text.String(), result.Usage); err != nil {
			result.ClientDisconnect = true
			return result, err
		}
	} else {
		c.JSON(http.StatusOK, o.response("completed", []gin.H{o.message("completed", []gin.H{chatGPTWebResponsePart(text.String())})}, &result.Usage))
	}
	return result, nil
}
