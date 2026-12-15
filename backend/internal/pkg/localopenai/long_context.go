package localopenai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	DefaultChunkBytes     = 32 << 10
	DefaultAggregateBytes = 256 << 10
)

type LongContextRequest struct {
	Model          string
	ChunkTask      string
	AggregateTask  string
	ChunkBytes     int
	AggregateBytes int
}

type longReducer struct {
	Model    string `json:"model"`
	Task     string `json:"task"`
	MaxBytes int    `json:"max_bytes"`
}

func validLongContextRequest(r LongContextRequest) bool {
	return strings.TrimSpace(r.Model) != "" && len(r.Model) <= 256 &&
		strings.TrimSpace(r.ChunkTask) != "" && len(r.ChunkTask) <= 16<<10 &&
		strings.TrimSpace(r.AggregateTask) != "" && len(r.AggregateTask) <= 16<<10 &&
		r.ChunkBytes >= 1024 && r.ChunkBytes <= 128<<10 &&
		r.AggregateBytes >= 4096 && r.AggregateBytes <= MaxMetadataBytes
}

// splitContextText keeps all source bytes and never splits a UTF-8 codepoint.
// Prefer a nearby newline, but do not require one or skip whitespace.
func splitContextText(src []byte, max int) ([][]byte, error) {
	if len(src) == 0 || len(src) > MaxFileBytes || !utf8.Valid(src) || max < 1024 || max > 128<<10 {
		return nil, ErrInvalid
	}
	var chunks [][]byte
	for len(src) > 0 {
		n := min(max, len(src))
		if n < len(src) {
			for n > 0 && !utf8.RuneStart(src[n]) {
				n--
			}
			if i := bytes.LastIndexByte(src[:n], '\n'); i >= n/2 {
				n = i + 1
			}
		}
		if n <= 0 || len(chunks) >= MaxBatchItems-1 {
			return nil, ErrLimit
		}
		chunks = append(chunks, src[:n])
		src = src[n:]
	}
	return chunks, nil
}

func contextRequestBody(endpoint, model, task, content string) (json.RawMessage, error) {
	msgs := []map[string]string{{"role": "user", "content": task}, {"role": "user", "content": content}}
	switch endpoint {
	case "/v1/responses":
		return json.Marshal(map[string]any{"model": model, "input": msgs, "store": false, "stream": false})
	case "/v1/chat/completions":
		return json.Marshal(map[string]any{"model": model, "messages": msgs, "stream": false})
	default:
		return nil, ErrInvalid
	}
}

func buildLongContextLines(data []byte, endpoint string, r LongContextRequest) ([]BatchLine, error) {
	if !validLongContextRequest(r) {
		return nil, ErrInvalid
	}
	chunks, err := splitContextText(data, r.ChunkBytes)
	if err != nil {
		return nil, err
	}
	out := make([]BatchLine, 0, len(chunks)+1)
	total := 0
	for i, chunk := range chunks {
		body, e := contextRequestBody(endpoint, r.Model, r.ChunkTask, fmt.Sprintf("Document chunk %d of %d:\n%s", i+1, len(chunks), chunk))
		if e != nil {
			return nil, e
		}
		total += len(body)
		if total > MaxFileBytes || len(body) > MaxMetadataBytes {
			return nil, ErrLimit
		}
		out = append(out, BatchLine{CustomID: fmt.Sprintf("chunk-%06d", i+1), Body: body})
	}
	reducer, err := json.Marshal(longReducer{Model: r.Model, Task: r.AggregateTask, MaxBytes: r.AggregateBytes})
	if err != nil {
		return nil, err
	}
	if total+len(reducer) > MaxFileBytes {
		return nil, ErrLimit
	}
	return append(out, BatchLine{CustomID: "aggregate", Body: reducer}), nil
}

func chunkResultText(endpoint string, line []byte) (string, error) {
	var envelope struct {
		Response *struct {
			Status int             `json:"status_code"`
			Body   json.RawMessage `json:"body"`
		} `json:"response"`
	}
	if json.Unmarshal(line, &envelope) != nil || envelope.Response == nil || envelope.Response.Status < 200 || envelope.Response.Status >= 300 {
		return "", ErrInvalid
	}
	var output struct {
		Status  string `json:"status"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content      string            `json:"content"`
				Refusal      string            `json:"refusal"`
				ToolCalls    []json.RawMessage `json:"tool_calls"`
				FunctionCall *json.RawMessage  `json:"function_call"`
				Audio        *json.RawMessage  `json:"audio"`
			} `json:"message"`
		} `json:"choices"`
		Output []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if json.Unmarshal(envelope.Response.Body, &output) != nil {
		return "", ErrInvalid
	}
	switch endpoint {
	case "/v1/chat/completions":
		if len(output.Choices) != 1 || output.Choices[0].FinishReason != "stop" || strings.TrimSpace(output.Choices[0].Message.Content) == "" {
			return "", ErrInvalid
		}
		msg := output.Choices[0].Message
		if msg.Refusal != "" || len(msg.ToolCalls) != 0 || msg.FunctionCall != nil || msg.Audio != nil {
			return "", ErrInvalid
		}
		return msg.Content, nil
	case "/v1/responses":
		if output.Status != "completed" {
			return "", ErrInvalid
		}
		var text strings.Builder
		for _, item := range output.Output {
			if item.Status != "" && item.Status != "completed" {
				return "", ErrInvalid
			}
			if item.Type == "reasoning" {
				continue
			}
			if item.Type != "message" || len(item.Content) == 0 {
				return "", ErrInvalid
			}
			for _, p := range item.Content {
				if p.Type != "output_text" {
					return "", ErrInvalid
				}
				_, _ = text.WriteString(p.Text)
				_ = text.WriteByte('\n')
			}
		}
		if strings.TrimSpace(text.String()) == "" {
			return "", ErrInvalid
		}
		return text.String(), nil
	}
	return "", ErrInvalid
}

func reduceContextBody(endpoint string, reducer longReducer, parts []string) (json.RawMessage, error) {
	if len(parts) == 0 || reducer.MaxBytes < 4096 || reducer.MaxBytes > MaxMetadataBytes {
		return nil, ErrInvalid
	}
	var input strings.Builder
	for i, p := range parts {
		if len(p) > reducer.MaxBytes-input.Len() {
			return nil, ErrLimit
		}
		_, _ = fmt.Fprintf(&input, "Chunk %d result:\n%s\n\n", i+1, p)
		if input.Len() > reducer.MaxBytes {
			return nil, ErrLimit
		}
	}
	body, err := contextRequestBody(endpoint, reducer.Model, reducer.Task, input.String())
	if err != nil {
		return nil, err
	}
	if len(body) > reducer.MaxBytes || len(body) > MaxMetadataBytes {
		return nil, ErrLimit
	}
	return body, nil
}
