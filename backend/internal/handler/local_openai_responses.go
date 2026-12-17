package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// bufferUnaryResponse delays a non-streaming response until its local
// transaction succeeds. Streaming requests are never passed to this writer.
type bufferUnaryResponse struct {
	gin.ResponseWriter
	mu       sync.Mutex
	body     bytes.Buffer
	status   int
	written  bool
	overflow bool
}

func (w *bufferUnaryResponse) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.written && code > 0 {
		w.status = code
	}
}
func (w *bufferUnaryResponse) WriteHeaderNow() { w.mu.Lock(); w.written = true; w.mu.Unlock() }
func (w *bufferUnaryResponse) Status() int     { w.mu.Lock(); defer w.mu.Unlock(); return w.status }
func (w *bufferUnaryResponse) Written() bool   { w.mu.Lock(); defer w.mu.Unlock(); return w.written }
func (w *bufferUnaryResponse) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.written {
		return -1
	}
	return w.body.Len()
}
func (w *bufferUnaryResponse) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written = true
	if w.body.Len()+len(p) > localopenai.MaxMetadataBytes {
		w.overflow = true
		return 0, localopenai.ErrLimit
	}
	return w.body.Write(p)
}
func (w *bufferUnaryResponse) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *bufferUnaryResponse) Flush()                            { w.WriteHeaderNow() }

// responseStreamCaptureWriter streams nonterminal SSE frames immediately while
// withholding the terminal response event until local storage has committed.
type responseStreamCaptureWriter struct {
	gin.ResponseWriter
	pending        []byte
	trailing       []byte
	terminalFrame  []byte
	terminalType   string
	response       json.RawMessage
	terminalSeen   bool
	doneSeen       bool
	sequenceSeen   bool
	upstreamFailed bool
	sequenceNumber int64
	writeErr       error
}

const maxResponseSSEFrameBytes = localopenai.MaxMetadataBytes + (1 << 20)

var errInvalidResponseStream = errors.New("invalid Responses SSE terminal sequence")

func (w *responseStreamCaptureWriter) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseStreamCaptureWriter) WriteHeaderNow() {
	w.ResponseWriter.WriteHeaderNow()
}

func (w *responseStreamCaptureWriter) WriteString(value string) (int, error) {
	return w.Write([]byte(value))
}

func (w *responseStreamCaptureWriter) Flush() {
	w.ResponseWriter.Flush()
}

func (w *responseStreamCaptureWriter) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	// A streaming request can still fail before opening an SSE stream.
	// Preserve its ordinary HTTP error body and status without SSE parsing.
	if !w.isSSE() {
		if w.Status() >= 200 && w.Status() < 300 {
			w.writeErr = errInvalidResponseStream
			return 0, w.writeErr
		}
		return w.ResponseWriter.Write(p)
	}
	w.Header().Del("Content-Length")
	written := len(p)
	for len(p) > 0 {
		chunkSize := len(p)
		if chunkSize > 64<<10 {
			chunkSize = 64 << 10
		}
		w.pending = append(w.pending, p[:chunkSize]...)
		if err := w.processFrames(); err != nil {
			w.writeErr = err
			return 0, err
		}
		p = p[chunkSize:]
	}
	return written, nil
}

func (w *responseStreamCaptureWriter) processFrames() error {
	for {
		start, delimiter := responseSSEFrameBoundary(w.pending)
		if start < 0 {
			if len(w.pending) > maxResponseSSEFrameBytes {
				return localopenai.ErrLimit
			}
			return nil
		}
		end := start + delimiter
		if end > maxResponseSSEFrameBytes {
			return localopenai.ErrLimit
		}
		frame := append([]byte(nil), w.pending[:end]...)
		w.pending = append(w.pending[:0], w.pending[end:]...)
		eventType, data := parseResponseSSEFrame(frame)
		var envelope struct {
			Type           string          `json:"type"`
			SequenceNumber *int64          `json:"sequence_number"`
			Response       json.RawMessage `json:"response"`
		}
		doneMarker := bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]"))
		// Clients may stop reading at [DONE]. Do not forward that marker
		// unless an actual terminal response event is already withheld.
		if doneMarker && (!w.terminalSeen || w.doneSeen || eventType != "") {
			return errInvalidResponseStream
		}
		if len(data) > 0 && !doneMarker {
			if !localJSONNoDuplicateKeys(data) || json.Unmarshal(data, &envelope) != nil ||
				(eventType != "" && envelope.Type != "" && envelope.Type != eventType) {
				return errInvalidResponseStream
			}
			if n := envelope.SequenceNumber; n != nil {
				if *n < 0 || (w.sequenceSeen && *n <= w.sequenceNumber) {
					return errInvalidResponseStream
				}
				w.sequenceSeen = true
				w.sequenceNumber = *n
			}
		}
		if eventType == "" {
			eventType = envelope.Type
		}
		terminal := eventType == "response.completed" || eventType == "response.incomplete" || eventType == "response.failed"
		if doneMarker {
			w.doneSeen = true
		}
		if eventType == "error" {
			w.upstreamFailed = true
			// A late error is delivered instead of the withheld success.
			if err := w.writeFrame(frame); err != nil {
				return err
			}
			w.ResponseWriter.Flush()
			continue
		}
		// Both the SSE event and JSON type are visible to clients. A delta
		// label must never allow a terminal payload to bypass storage.
		if terminal && len(envelope.Response) == 0 {
			return errInvalidResponseStream
		}
		if w.terminalSeen {
			if terminal || (!doneMarker && len(data) > 0) {
				return errInvalidResponseStream
			}
			if len(w.trailing)+len(frame) > localopenai.MaxMetadataBytes {
				return localopenai.ErrLimit
			}
			w.trailing = append(w.trailing, frame...)
			continue
		}
		switch eventType {
		case "response.completed", "response.incomplete", "response.failed":
			w.terminalSeen = true
			w.terminalFrame = frame
			w.terminalType = eventType
			w.response = append(json.RawMessage(nil), envelope.Response...)
			continue
		}
		if err := w.writeFrame(frame); err != nil {
			return err
		}
		w.ResponseWriter.Flush()
	}
}

func responseSSEFrameBoundary(data []byte) (int, int) {
	lf := bytes.Index(data, []byte("\n\n"))
	crlf := bytes.Index(data, []byte("\r\n\r\n"))
	if crlf >= 0 && (lf < 0 || crlf < lf) {
		return crlf, 4
	}
	if lf >= 0 {
		return lf, 2
	}
	return -1, 0
}

func parseResponseSSEFrame(frame []byte) (string, []byte) {
	var eventType string
	var dataLines [][]byte
	for _, line := range bytes.Split(frame, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		switch {
		case bytes.HasPrefix(line, []byte("event:")):
			eventType = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			value := line[len("data:"):]
			if len(value) > 0 && value[0] == ' ' {
				value = value[1:]
			}
			dataLines = append(dataLines, value)
		}
	}
	return eventType, bytes.Join(dataLines, []byte("\n"))
}

func (w *responseStreamCaptureWriter) finishPending() error {
	// An SSE frame requires its terminating blank line. Never expose a
	// partial terminal event before its response has been validated/stored.
	// Appending an error to a partial frame would also corrupt the SSE grammar.
	if len(bytes.TrimSpace(w.pending)) != 0 {
		return errInvalidResponseStream
	}
	w.pending = nil
	return nil
}

func (w *responseStreamCaptureWriter) writeFrame(frame []byte) error {
	n, err := w.ResponseWriter.Write(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return errors.New("short write while forwarding Responses SSE")
	}
	return nil
}

func (w *responseStreamCaptureWriter) writeTerminalAndTrailing() error {
	if len(w.terminalFrame) > 0 {
		if err := w.writeFrame(w.terminalFrame); err != nil {
			return err
		}
	}
	if len(w.trailing) > 0 {
		if err := w.writeFrame(w.trailing); err != nil {
			return err
		}
	}
	w.ResponseWriter.Flush()
	return nil
}

func (w *responseStreamCaptureWriter) isSSE() bool {
	mediaType, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	return err == nil && mediaType == "text/event-stream"
}

func (w *responseStreamCaptureWriter) writePersistenceError(code, message string) error {
	payload, err := json.Marshal(struct {
		Type           string  `json:"type"`
		Code           string  `json:"code"`
		Message        string  `json:"message"`
		Param          *string `json:"param"`
		SequenceNumber int64   `json:"sequence_number"`
	}{
		Type: "error", Code: code, Message: message, SequenceNumber: w.sequenceNumber + 1,
	})
	if err != nil {
		return err
	}
	frame := append([]byte("event: error\ndata: "), payload...)
	frame = append(frame, '\n', '\n')
	if err := w.writeFrame(frame); err != nil {
		return err
	}
	w.ResponseWriter.Flush()
	return nil
}

var errConversationChanged = errors.New("conversation was changed concurrently")

func localInput(raw json.RawMessage) ([]json.RawMessage, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		msg, err := json.Marshal(map[string]string{"type": "message", "role": "user", "content": text})
		return []json.RawMessage{msg}, err
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil, localopenai.ErrInvalid
	}
	return items, nil
}

// Keep the supported item types structured. Local IDs are storage identifiers,
// not upstream item IDs; call_id must stay unchanged to pair tool output.
func localMessageHistory(items []json.RawMessage) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(items))
	originalIDs := map[string]json.RawMessage{}
	for _, raw := range items {
		var v map[string]json.RawMessage
		if json.Unmarshal(raw, &v) == nil && localString(v[localUpstreamItemID]) {
			originalIDs[itemID(raw)] = v[localUpstreamItemID]
		}
	}
	for _, raw := range items {
		var item map[string]json.RawMessage
		if json.Unmarshal(raw, &item) != nil || item == nil {
			return nil, localopenai.ErrInvalid
		}
		var typ, role string
		_ = json.Unmarshal(item["type"], &typ)
		_ = json.Unmarshal(item["role"], &role)
		switch typ {
		case "", "message":
			switch role {
			case "user", "assistant", "developer", "system":
			default:
				return nil, localopenai.ErrInvalid
			}
			content, err := localReplayContent(item["content"], role)
			if err != nil {
				return nil, err
			}
			item = map[string]json.RawMessage{"type": json.RawMessage(`"message"`), "role": item["role"], "content": content}
		case "function_call":
			if !localString(item["call_id"]) || !localString(item["name"]) || !localString(item["arguments"]) {
				return nil, localopenai.ErrInvalid
			}
			item = map[string]json.RawMessage{"type": item["type"], "call_id": item["call_id"], "name": item["name"], "arguments": item["arguments"]}
		case "custom_tool_call":
			if !localString(item["call_id"]) || !localString(item["name"]) || !localStringValue(item["input"]) {
				return nil, localopenai.ErrInvalid
			}
			item = map[string]json.RawMessage{"type": item["type"], "call_id": item["call_id"], "name": item["name"], "input": item["input"]}
		case "function_call_output", "custom_tool_call_output":
			if !localString(item["call_id"]) || !localToolOutput(item["output"]) {
				return nil, localopenai.ErrInvalid
			}
			item = map[string]json.RawMessage{"type": item["type"], "call_id": item["call_id"], "output": item["output"]}
		default:
			if localUpstream := item[localUpstreamItemID]; localString(localUpstream) {
				item["id"] = localUpstream
			} else {
				var id string
				_ = json.Unmarshal(item["id"], &id)
				if strings.HasPrefix(id, "item_local_") {
					delete(item, "id")
				}
			}
			if typ == "mcp_approval_response" || typ == "local_shell_call_output" {
				field := "approval_request_id"
				if typ == "local_shell_call_output" {
					field = "id"
				}
				var id string
				_ = json.Unmarshal(item[field], &id)
				if original, ok := originalIDs[id]; ok {
					item[field] = original
				}
			}
			delete(item, localUpstreamItemID)
			delete(item, localUpstreamItemAccount)
			if err := localValidateAdvancedItem(item, typ); err != nil {
				return nil, err
			}
		}
		msg, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, nil
}

func localString(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s != ""
}

// Unlike json.Unmarshal into a string, this distinguishes JSON null from an
// explicitly empty string (valid tool output).
func localStringValue(raw json.RawMessage) bool {
	var s *string
	return json.Unmarshal(raw, &s) == nil && s != nil
}

func localToolOutput(raw json.RawMessage) bool {
	if localStringValue(raw) {
		return true
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		var typ string
		_ = json.Unmarshal(part["type"], &typ)
		switch typ {
		case "input_text":
			if !localStringValue(part["text"]) {
				return false
			}
		case "input_image":
			if !localString(part["image_url"]) && !localString(part["file_id"]) {
				return false
			}
		case "input_file":
			if !localString(part["file_id"]) && !localString(part["file_url"]) && !localString(part["file_data"]) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func localReplayContent(raw json.RawMessage, role string) (json.RawMessage, error) {
	if localString(raw) {
		return raw, nil
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return nil, localopenai.ErrInvalid
	}
	var text strings.Builder
	structured := false
	for _, part := range parts {
		var typ string
		_ = json.Unmarshal(part["type"], &typ)
		switch typ {
		case "input_text", "output_text":
			var value string
			if json.Unmarshal(part["text"], &value) != nil || value == "" {
				return nil, localopenai.ErrInvalid
			}
			_, _ = text.WriteString(value)
		case "refusal":
			if role != "assistant" || !localString(part["refusal"]) {
				return nil, localopenai.ErrInvalid
			}
			structured = true
		case "input_image":
			if role != "user" || (!localString(part["image_url"]) && !localString(part["file_id"])) {
				return nil, localopenai.ErrInvalid
			}
			structured = true
		case "input_file":
			if role != "user" || (!localString(part["file_id"]) && !localString(part["file_url"]) && !localString(part["file_data"])) {
				return nil, localopenai.ErrInvalid
			}
			structured = true
		default:
			return nil, localopenai.ErrInvalid
		}
	}
	if structured {
		return raw, nil
	}
	return json.Marshal(text.String())
}

func replaceLocalBody(c *gin.Context, body []byte) {
	c.Request.Body = httputil.NewPrereadBody(body)
	c.Request.ContentLength = int64(len(body))
	c.Request.Header.Del("Content-Encoding")
	c.Request.Header.Del("Content-Length")
}

// responseConversation is a snapshot taken before dispatch. The same snapshot
// check and atomic append are used for unary and streamed generation.
type responseConversation struct {
	id       string
	previous localopenai.Object
	added    []json.RawMessage
}

type localResponseResult struct {
	ID     string            `json:"id"`
	Object string            `json:"object"`
	Status string            `json:"status"`
	Output []json.RawMessage `json:"output"`
}

func (h *LocalOpenAIHandler) persistLocalResponse(c *gin.Context, owner localopenai.Owner, store bool, conv *responseConversation, response []byte, result localResponseResult) error {
	return h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
		if store {
			created := time.Now().UTC()
			expires := created.Add(30 * 24 * time.Hour)
			obj := localopenai.Object{ID: result.ID, Kind: "response", Metadata: response, Created: created, Expires: &expires}
			if input, ok := c.Get(browserResponseInputKey); ok && result.Status == "completed" {
				replay, valid := input.(browserResponseInput)
				if !valid || replay.AccountID != owner.BrowserAccountID {
					return localopenai.ErrInvalid
				}
				if replay.ParentID != "" {
					if err := advanceBrowserResponse(tx, replay, result.ID); err != nil {
						return err
					}
				}
				replay.Items = append(replay.Items, result.Output...)
				var err error
				obj.Content, err = json.Marshal(replay)
				if err != nil || len(replay.Items) > 1000 || len(obj.Content) > localopenai.MaxMetadataBytes {
					return localopenai.ErrLimit
				}
			}
			if err := tx.Put(obj); err != nil {
				return err
			}
		}
		if conv == nil {
			return nil
		}
		latest, err := tx.Get("conversation", conv.id)
		if err != nil {
			return err
		}
		if !bytes.Equal(latest.Metadata, conv.previous.Metadata) {
			return errConversationChanged
		}
		if result.Status != "completed" {
			return nil
		}
		var rec conversationRecord
		if err = json.Unmarshal(latest.Metadata, &rec); err != nil {
			return err
		}
		visible := make([]json.RawMessage, 0, len(result.Output))
		for _, raw := range result.Output {
			var item map[string]json.RawMessage
			if err = json.Unmarshal(raw, &item); err != nil || item == nil {
				return localopenai.ErrInvalid
			}
			delete(item, localUpstreamItemID)
			delete(item, localUpstreamItemAccount)
			if localAdvancedType(raw) != "" {
				if account := c.GetInt64(opsAccountIDKey); account > 0 {
					item[localUpstreamItemAccount], err = json.Marshal(account)
					if err != nil {
						return err
					}
				}
			}
			raw, err = json.Marshal(item)
			if err != nil {
				return err
			}
			visible = append(visible, raw)
		}
		if len(visible) == 0 {
			return localopenai.ErrInvalid
		}
		items, err := prepareLocalItems(append(append([]json.RawMessage(nil), conv.added...), visible...))
		if err != nil {
			return err
		}
		if len(rec.Items)+len(items) > 1000 {
			return localopenai.ErrLimit
		}
		rec.Items = append(rec.Items, items...)
		if err = localMetadata(&latest, rec); err != nil {
			return err
		}
		return tx.Put(latest)
	})
}

// streamStoredResponse persists a streamed response and/or its conversation
// before forwarding the terminal event. A failed transaction is reported as an
// SSE error, never a false response.completed event.
func (h *LocalOpenAIHandler) streamStoredResponse(c *gin.Context, next gin.HandlerFunc, owner localopenai.Owner, store bool, conv *responseConversation) {
	original := c.Writer
	capture := &responseStreamCaptureWriter{ResponseWriter: original}
	c.Writer = capture
	func() {
		defer func() { c.Writer = original }()
		next(c)
	}()

	if !capture.isSSE() {
		if capture.Status() >= 200 && capture.Status() < 300 && !original.Written() {
			original.Header().Del("Content-Length")
			original.Header().Del("Content-Type")
			c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"error": gin.H{"type": "invalid_response", "message": "Expected a Responses event stream"}})
		}
		return
	}
	if capture.writeErr != nil {
		if errors.Is(capture.writeErr, localopenai.ErrLimit) {
			_ = capture.writePersistenceError("response_capture_failed", "The streamed response exceeded the local storage limit")
		} else if errors.Is(capture.writeErr, errInvalidResponseStream) {
			_ = capture.writePersistenceError("invalid_terminal_sequence", "The upstream stream sent an invalid terminal sequence")
		}
		return
	}
	if err := capture.finishPending(); err != nil {
		_ = capture.writePersistenceError("invalid_terminal_sequence", "The upstream stream ended with an incomplete event")
		return
	}
	status := capture.Status()
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return
	}
	if capture.upstreamFailed {
		return
	}
	if !capture.terminalSeen {
		if capture.isSSE() {
			_ = capture.writePersistenceError("missing_terminal_event", "The upstream stream ended without a terminal response event")
		}
		return
	}
	if len(capture.response) == 0 || len(capture.response) > localopenai.MaxMetadataBytes {
		_ = capture.writePersistenceError("invalid_terminal_response", "The upstream terminal event did not contain a storable response")
		return
	}
	var result localResponseResult
	if json.Unmarshal(capture.response, &result) != nil || strings.TrimSpace(result.ID) == "" || result.Object != "response" ||
		(result.Status != "completed" && result.Status != "incomplete" && result.Status != "failed") ||
		capture.terminalType != "response."+result.Status {
		_ = capture.writePersistenceError("invalid_terminal_response", "The upstream terminal event contained an invalid response object")
		return
	}
	if err := h.persistLocalResponse(c, owner, store, conv, capture.response, result); err != nil {
		if errors.Is(err, errConversationChanged) {
			_ = capture.writePersistenceError("conversation_conflict", "Conversation changed concurrently; response was not appended")
		} else {
			_ = capture.writePersistenceError("local_persistence_failed", "The response or conversation could not be stored")
		}
		return
	}
	_ = capture.writeTerminalAndTrailing()
}

// WrapResponses handles default/explicit unary and streamed response storage plus supported conversation items.
// The supplied dispatcher is the existing V6 gateway, including its billing,
// moderation, account selection and usage-recording paths.
func (h *LocalOpenAIHandler) WrapResponses(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := middleware2.GetAPIKeyFromContext(c)
		if !ok || key == nil || key.Group == nil || key.Group.Platform != service.PlatformOpenAI {
			next(c)
			return
		}
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			localError(c, localopenai.ErrInvalid)
			return
		}
		if !localJSONNoDuplicateKeys(body) {
			localError(c, localopenai.ErrInvalid)
			return
		}
		replaceLocalBody(c, body)
		var req map[string]json.RawMessage
		if json.Unmarshal(body, &req) != nil || req == nil {
			localError(c, localopenai.ErrInvalid)
			return
		}
		if !localopenai.CanonicalOptions(req, "store", "stream", "conversation", "previous_response_id", "input") {
			localError(c, localopenai.ErrInvalid)
			return
		}
		store := true
		if raw, exists := req["store"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if err := json.Unmarshal(raw, &store); err != nil {
				localError(c, localopenai.ErrInvalid)
				return
			}
		}
		var stream bool
		if raw, exists := req["stream"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if err := json.Unmarshal(raw, &stream); err != nil {
				localError(c, localopenai.ErrInvalid)
				return
			}
		}
		var convID string
		_ = json.Unmarshal(req["conversation"], &convID)
		if convID == "" {
			var ref struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(req["conversation"], &ref)
			convID = ref.ID
		}
		localConv := strings.HasPrefix(convID, "conv_local_")
		if pin, pinned := service.PinnedBrowserAccount(c.Request.Context()); pinned && !localConv {
			if err := h.prepareBrowserResponseInput(c, req, pin, store); err != nil {
				localError(c, err)
				return
			}
		}
		if localConv && c.GetHeader(localLongContextHeader) != "" {
			localError(c, localopenai.ErrInvalid)
			return
		}
		if !localConv && !store {
			next(c)
			return
		}
		// Only conversation replay persists input metadata. Ordinary generation
		// is bounded by the existing gateway request-body limit, not the output
		// storage cap, even when store defaults to true.
		if localConv && len(body) > localopenai.MaxMetadataBytes {
			localError(c, localopenai.ErrLimit)
			return
		}
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		var conv *responseConversation
		if localConv {
			var previous localopenai.Object
			var added []json.RawMessage
			if len(req["previous_response_id"]) > 0 && string(req["previous_response_id"]) != "null" {
				localError(c, localopenai.ErrInvalid)
				return
			}
			previous, err = h.store.Get(c.Request.Context(), owner, "conversation", convID)
			if err != nil {
				localError(c, err)
				return
			}
			var rec conversationRecord
			if err = json.Unmarshal(previous.Metadata, &rec); err != nil {
				localError(c, err)
				return
			}
			added, err = localInput(req["input"])
			if err != nil {
				localError(c, err)
				return
			}
			if err = localCallerItems(added); err != nil {
				localError(c, err)
				return
			}
			added, err = h.resolveLocalItemReferences(c.Request.Context(), owner, added, rec.Items)
			if err != nil {
				localError(c, err)
				return
			}
			all := append(append([]json.RawMessage{}, rec.Items...), added...)
			if owner.BrowserAccountID != 0 {
				if err = browserContinuationItems(added); err != nil {
					localError(c, err)
					return
				}
			}
			account, advanced, err := localAdvancedHistory(all)
			if err != nil {
				localError(c, err)
				return
			}
			if advanced {
				if strings.EqualFold(strings.TrimSpace(c.GetHeader("X-ChatGPT-Web-Transport")), "true") {
					localError(c, localopenai.ErrInvalid)
					return
				}
				c.Set(localAdvancedItemsKey, true)
				c.Set(localAdvancedReasoningOnlyKey, account > 0 && localOnlyAdvancedReasoning(all))
				c.Set(localAdvancedAccountKey, account)
			}
			history, err := localMessageHistory(all)
			if err != nil {
				localError(c, err)
				return
			}
			req["input"], err = json.Marshal(history)
			if err != nil {
				localError(c, err)
				return
			}
			delete(req, "conversation")
			body, err = json.Marshal(req)
			if err != nil || len(body) > localopenai.MaxMetadataBytes {
				localError(c, localopenai.ErrLimit)
				return
			}
			replaceLocalBody(c, body)
			conv = &responseConversation{id: convID, previous: previous, added: added}
		}
		if stream {
			h.streamStoredResponse(c, next, owner, store, conv)
			return
		}
		original := c.Writer
		w := &bufferUnaryResponse{ResponseWriter: original, status: http.StatusOK}
		c.Writer = w
		func() { defer func() { c.Writer = original }(); next(c) }()
		w.mu.Lock()
		response := append([]byte(nil), w.body.Bytes()...)
		overflow, status := w.overflow, w.status
		w.mu.Unlock()
		if overflow {
			c.Writer.Header().Del("Content-Length")
			localError(c, localopenai.ErrLimit)
			return
		}
		if status >= 200 && status < 300 {
			var result localResponseResult
			if !localJSONNoDuplicateKeys(response) || json.Unmarshal(response, &result) != nil || strings.TrimSpace(result.ID) == "" || result.Object != "response" {
				c.Writer.Header().Del("Content-Length")
				localError(c, localopenai.ErrInvalid)
				return
			}
			err = h.persistLocalResponse(c, owner, store, conv, response, result)
			if err != nil {
				c.Writer.Header().Del("Content-Length")
				if errors.Is(err, errConversationChanged) {
					c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Conversation changed concurrently; response was not appended"}})
					return
				}
				localError(c, err)
				return
			}
		}
		c.Writer.Header().Del("Content-Length")
		c.Writer.WriteHeader(status)
		_, _ = c.Writer.Write(response)
	}
}
