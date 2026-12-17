package service

import (
	"context"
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

// The adapter supports the independent Web text-output and bounded attachment
// protocol. Reject unsupported fields rather than silently ignoring them.
type chatGPTWebResponsesInput struct {
	model         string
	stream        bool
	messages      []chatgptweb.Message
	compatibility *webLocalCompatibility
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
	var tools []apicompat.ResponsesTool
	var outputFormat json.RawMessage
	var parallel *bool
	var maxTokens *int
	for key, value := range fields {
		switch key {
		case "model", "input", "instructions", "stream", "store":
		case "tools":
			var declarations []json.RawMessage
			if json.Unmarshal(value, &declarations) != nil {
				return input, errors.New("invalid Web function definitions")
			}
			for _, raw := range declarations {
				var tool struct {
					Type string `json:"type"`
					apicompat.ChatFunction
				}
				if decodeWebPart(raw, &tool) != nil || tool.Type != "function" {
					return input, errors.New("invalid Web function declaration")
				}
				tools = append(tools, apicompat.ResponsesTool{Type: tool.Type, Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters, Strict: tool.Strict})
			}
		case "tool_choice":
			// validated by the same local compatibility adapter as Chat.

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
				if decodeWebPart(value, &format) != nil {
					return input, errors.New("unsupported Web text format controls")
				}
				outputFormat = format.Format
			}
		case "parallel_tool_calls":
			if json.Unmarshal(value, &parallel) != nil {
				return input, errors.New("invalid parallel_tool_calls")
			}
		case "max_output_tokens":
			if json.Unmarshal(value, &maxTokens) != nil {
				return input, errors.New("invalid max_output_tokens")
			}

		default:
			if string(value) != "null" {
				return input, fmt.Errorf("ChatGPT Web Responses does not support %s", key)
			}
		}
	}
	compatibility, err := newWebLocalCompatibility(tools, fields["tool_choice"], outputFormat, parallel, maxTokens, nil, false)
	if err != nil {
		return input, err
	}
	input.compatibility = compatibility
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
	for _, item := range items {
		var typ struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(item, &typ) == nil && (typ.Type == "function_call" || typ.Type == "function_call_output") {
			compatibility.history = true
		}
	}
	messages, err := webLocalHistory(ctx, items)
	if err != nil {
		return input, err
	}
	input.messages = append(input.messages, messages...)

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

// Chat and Responses share the account-bound transport and compatibility
// parser. Scheduling, moderation and billing remain in the gateway handlers.
func (s *OpenAIGatewayService) ForwardChatGPTWebResponses(ctx context.Context, c *gin.Context, account *Account, body []byte, clientModel string) (*OpenAIForwardResult, error) {
	ctx, _, err := s.checkAgentContent(ctx, c, account, body)
	if err != nil {
		return nil, err
	}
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
	input.messages = input.compatibility.prepare(input.messages)
	if len(input.messages) > 1000 {
		writeChatGPTWebClientError(c, 400, "Too many Web messages after compatibility instructions")
		return nil, errors.New("too many Web messages after compatibility instructions")
	}
	billingModel := resolveOpenAIForwardModel(account, input.model, "")
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	started := time.Now()
	o := &chatGPTWebResponseOutput{c: c, id: "resp_" + newChatGPTWebID(), messageID: "msg_" + newChatGPTWebID(), model: clientModel, created: started.Unix()}
	result := &OpenAIForwardResult{RequestID: newChatGPTWebID(), ResponseID: o.id, Model: clientModel, BillingModel: billingModel, UpstreamModel: upstreamModel, UpstreamEndpoint: "/backend-api/f/conversation", Stream: input.stream}
	ctx = context.WithValue(ctx, browserGatewayRequestIDKey{}, result.RequestID)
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
		if input.compatibility.active() && len(event.Text) > webLocalMaxOutputBytes-text.Len() {
			return errors.New("web local output exceeded buffer limit")
		}
		_, _ = text.WriteString(event.Text)
		if input.stream && !input.compatibility.active() {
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
		if text.Len() > 0 || (input.compatibility.active() && firstToken != nil) {
			if _, pinned := browserAgentPolicy(ctx); pinned {
				if input.stream && !input.compatibility.active() {
					_ = o.event("error", gin.H{"code": "upstream_error", "message": "ChatGPT Web stream interrupted", "param": nil})
				} else {
					writeWebLocalOutputError(c)
				}
			}
			return result, err
		}
		return nil, finishWebDispatchError(ctx, c, err)
	}
	if text.Len() == 0 {
		return nil, errors.New("ChatGPT Web completed without visible assistant text")
	}
	if input.compatibility.active() {
		local, parseErr := input.compatibility.parseForwardOutput(ctx, upstreamModel, text.String(), result)
		if parseErr != nil {
			writeWebLocalOutputError(c)
			return result, parseErr
		}
		if err := o.writeLocal(input.stream, local, result.Usage); err != nil {
			return result, err
		}
		return result, nil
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

// Structured local Web output is buffered until its schema and tool allowlist
// pass. Only then emit the standard Responses item/event sequence.
func (o *chatGPTWebResponseOutput) writeLocal(stream bool, result webLocalResult, usage OpenAIUsage) error {
	o.c.Header("X-Sub2API-Web-Compatibility", "local")
	status := "completed"
	if result.finish == "length" {
		status = "incomplete"
	}
	items := []gin.H{}
	if len(result.calls) > 0 {
		for _, call := range result.calls {
			items = append(items, gin.H{"id": "fc_" + newChatGPTWebID(), "type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments, "status": "completed"})
		}
	} else {
		items = append(items, o.message(status, []gin.H{chatGPTWebResponsePart(result.text)}))
	}
	response := o.response(status, items, &usage)
	if status == "incomplete" {
		response["incomplete_details"] = gin.H{"reason": "max_output_tokens"}
	}
	if !stream {
		o.c.JSON(200, response)
		return nil
	}
	o.c.Header("Content-Type", "text/event-stream; charset=utf-8")
	o.c.Header("Cache-Control", "no-cache")
	for _, typ := range []string{"response.created", "response.in_progress"} {
		if err := o.event(typ, gin.H{"response": o.response("in_progress", []gin.H{}, nil)}); err != nil {
			return err
		}
	}
	for index, item := range items {
		id := item["id"]
		if len(result.calls) > 0 {
			added := gin.H{"id": id, "type": "function_call", "call_id": item["call_id"], "name": item["name"], "arguments": "", "status": "in_progress"}
			if err := o.event("response.output_item.added", gin.H{"output_index": index, "item": added}); err != nil {
				return err
			}
			if err := o.event("response.function_call_arguments.delta", gin.H{"output_index": index, "item_id": id, "delta": item["arguments"]}); err != nil {
				return err
			}
			if err := o.event("response.function_call_arguments.done", gin.H{"output_index": index, "item_id": id, "name": item["name"], "arguments": item["arguments"]}); err != nil {
				return err
			}
		} else {
			part := chatGPTWebResponsePart(result.text)
			if err := o.event("response.output_item.added", gin.H{"output_index": index, "item": o.message("in_progress", []gin.H{})}); err != nil {
				return err
			}
			if err := o.event("response.content_part.added", gin.H{"output_index": index, "item_id": id, "content_index": 0, "part": chatGPTWebResponsePart("")}); err != nil {
				return err
			}
			if err := o.delta(result.text); err != nil {
				return err
			}
			if err := o.event("response.output_text.done", gin.H{"item_id": id, "output_index": index, "content_index": 0, "text": result.text, "logprobs": []any{}}); err != nil {
				return err
			}
			if err := o.event("response.content_part.done", gin.H{"item_id": id, "output_index": index, "content_index": 0, "part": part}); err != nil {
				return err
			}
		}
		if err := o.event("response.output_item.done", gin.H{"output_index": index, "item": item}); err != nil {
			return err
		}
	}
	return o.event("response."+status, gin.H{"response": response})
}
