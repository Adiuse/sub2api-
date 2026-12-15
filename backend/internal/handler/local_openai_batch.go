package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *LocalOpenAIHandler) batchOwner(c *gin.Context) (localopenai.Owner, bool) {
	owner, ok := localOwner(c)
	if !ok {
		return owner, false
	}
	key, _ := middleware2.GetAPIKeyFromContext(c)
	if key.Group == nil || key.Group.Platform != service.PlatformOpenAI {
		localError(c, localopenai.ErrInvalid)
		return owner, false
	}
	return owner, true
}
func (h *LocalOpenAIHandler) createBatch(c *gin.Context) {
	owner, ok := h.batchOwner(c)
	if !ok {
		return
	}
	if h.batch == nil {
		localError(c, errors.New("batch worker unavailable"))
		return
	}
	var req struct {
		InputFileID      string            `json:"input_file_id"`
		Endpoint         string            `json:"endpoint"`
		CompletionWindow string            `json:"completion_window"`
		Metadata         map[string]string `json:"metadata"`
	}
	if localDecode(c, &req) != nil || req.CompletionWindow != "24h" || req.InputFileID == "" {
		localError(c, localopenai.ErrInvalid)
		return
	}
	meta, err := localopenai.ValidateBatchMetadata(req.Metadata)
	if err != nil {
		localError(c, err)
		return
	}
	clientIP := ip.GetSecurityClientIP(c, h.batch.trustForwarded)
	// Save the resolved security address, never untrusted forwarding headers.
	if net.ParseIP(clientIP) == nil {
		localError(c, localopenai.ErrInvalid)
		return
	}
	b, err := h.store.CreateBatch(c.Request.Context(), owner, req.InputFileID, req.Endpoint, clientIP, meta)
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// The local extension accepts a plain-text file, performs independent map
// requests, and runs one explicit final synthesis through the same queue.
func (h *LocalOpenAIHandler) createLongContextBatch(c *gin.Context) {
	owner, ok := h.batchOwner(c)
	if !ok {
		return
	}
	if h.batch == nil {
		localError(c, errors.New("batch worker unavailable"))
		return
	}
	var req struct {
		InputFileID      string            `json:"input_file_id"`
		Endpoint         string            `json:"endpoint"`
		CompletionWindow string            `json:"completion_window"`
		Model            string            `json:"model"`
		ChunkTask        string            `json:"chunk_task"`
		AggregateTask    string            `json:"aggregate_task"`
		ChunkBytes       int               `json:"chunk_bytes"`
		AggregateBytes   int               `json:"aggregate_bytes"`
		Metadata         map[string]string `json:"metadata"`
	}
	if localDecode(c, &req) != nil || req.CompletionWindow != "24h" || req.InputFileID == "" {
		localError(c, localopenai.ErrInvalid)
		return
	}
	if req.ChunkBytes == 0 {
		req.ChunkBytes = localopenai.DefaultChunkBytes
	}
	if req.AggregateBytes == 0 {
		req.AggregateBytes = localopenai.DefaultAggregateBytes
	}
	meta, err := localopenai.ValidateBatchMetadata(req.Metadata)
	if err != nil {
		localError(c, err)
		return
	}
	clientIP := ip.GetSecurityClientIP(c, h.batch.trustForwarded)
	if net.ParseIP(clientIP) == nil {
		localError(c, localopenai.ErrInvalid)
		return
	}
	b, err := h.store.CreateLongContextBatch(c.Request.Context(), owner, req.InputFileID, req.Endpoint, clientIP, meta, localopenai.LongContextRequest{
		Model: req.Model, ChunkTask: req.ChunkTask, AggregateTask: req.AggregateTask, ChunkBytes: req.ChunkBytes, AggregateBytes: req.AggregateBytes,
	})
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, b)
}

func (h *LocalOpenAIHandler) getBatch(c *gin.Context) {
	owner, ok := h.batchOwner(c)
	if !ok {
		return
	}
	b, err := h.store.GetBatch(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, b)
}
func (h *LocalOpenAIHandler) listBatches(c *gin.Context) {
	owner, ok := h.batchOwner(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	bs, err := h.store.ListBatches(c.Request.Context(), owner, c.Query("after"), limit+1)
	if err != nil {
		localError(c, err)
		return
	}
	more := len(bs) > limit
	if more {
		bs = bs[:limit]
	}
	data := make([]json.RawMessage, 0, len(bs))
	for _, b := range bs {
		raw, err := json.Marshal(b)
		if err != nil {
			localError(c, err)
			return
		}
		data = append(data, raw)
	}
	c.JSON(200, localList(data, more))
}
func (h *LocalOpenAIHandler) cancelBatch(c *gin.Context) {
	owner, ok := h.batchOwner(c)
	if !ok {
		return
	}
	b, err := h.store.CancelBatch(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, b)
}

type localBatchWorker struct {
	store          *localopenai.Store
	router         http.Handler
	trustForwarded bool
	cancel         context.CancelFunc
	done           chan struct{}
}

func (h *LocalOpenAIHandler) StartTextBatchWorker(router http.Handler, trustForwarded bool) {
	if h == nil || h.store == nil {
		return
	}
	h.batchMu.Lock()
	defer h.batchMu.Unlock()
	if h.batch != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &localBatchWorker{store: h.store, router: router, trustForwarded: trustForwarded, cancel: cancel, done: make(chan struct{})}
	h.batch = w
	go w.run(ctx)
}
func (h *LocalOpenAIHandler) StopTextBatchWorker(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.batchMu.Lock()
	w := h.batch
	h.batchMu.Unlock()
	if w == nil {
		return nil
	}
	w.cancel()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (w *localBatchWorker) run(ctx context.Context) {
	defer close(w.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	nextCleanup := time.Time{}
	for {
		if ctx.Err() != nil {
			return
		}
		if time.Now().After(nextCleanup) {
			cleanCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := w.store.CleanupBatches(cleanCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("local text batch cleanup failed")
			}
			nextCleanup = time.Now().Add(time.Minute)
		}
		claimCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		claim, err := w.store.ClaimBatch(claimCtx)
		cancel()
		if err == nil && claim != nil {
			if claim.Finalize {
				finalCtx, done := context.WithTimeout(ctx, 30*time.Second)
				err = w.store.FinalizeBatch(finalCtx, *claim)
				done()
			} else {
				r := dispatchLocalBatch(ctx, w.router, *claim)
				// Finish is deliberately independent of the upstream request
				// deadline. If the process dies, the lease will fail this item.
				finishCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				err = w.store.FinishBatchItem(finishCtx, *claim, r)
				done()
			}
			if err == nil {
				continue
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("local text batch worker operation failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type boundedBatchResponse struct {
	header   http.Header
	body     bytes.Buffer
	status   int
	overflow bool
}

func (w *boundedBatchResponse) Header() http.Header { return w.header }
func (w *boundedBatchResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *boundedBatchResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.overflow || w.body.Len()+len(p) > localopenai.MaxBatchResultBytes {
		w.overflow = true
		return len(p), nil
	}
	return w.body.Write(p)
}
func (w *boundedBatchResponse) Flush() {
	if w.status == 0 {
		w.status = 200
	}
}
func dispatchLocalBatch(parent context.Context, router http.Handler, claim localopenai.BatchClaim) (result localopenai.BatchResult) {
	defer func() {
		if recover() != nil {
			result = localopenai.BatchResult{ErrorCode: "interrupted"}
		}
	}()
	if router == nil || net.ParseIP(claim.ClientIP) == nil {
		return localopenai.BatchResult{ErrorCode: "invalid_dispatch"}
	}
	if claim.Endpoint != "/v1/chat/completions" && claim.Endpoint != "/v1/responses" {
		return localopenai.BatchResult{ErrorCode: "invalid_dispatch"}
	}
	deadline := time.Now().Add(localopenai.BatchDispatchTimeout)
	if claim.Deadline.Before(deadline) {
		deadline = claim.Deadline
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	if ctx.Err() != nil {
		if !time.Now().Before(claim.Deadline) {
			return localopenai.BatchResult{ErrorCode: "batch_expired"}
		}
		return localopenai.BatchResult{ErrorCode: "interrupted"}
	}
	ctx = middleware2.WithLocalBatchAuth(ctx, claim.Owner.KeyID, claim.Owner.GroupID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claim.Endpoint, bytes.NewReader(claim.Body))
	if err != nil {
		return localopenai.BatchResult{ErrorCode: "invalid_dispatch"}
	}
	req.RemoteAddr = net.JoinHostPort(claim.ClientIP, "0")
	req.Header.Set("Content-Type", "application/json")
	w := &boundedBatchResponse{header: make(http.Header)}
	router.ServeHTTP(w, req)
	if ctx.Err() != nil {
		if !time.Now().Before(claim.Deadline) {
			return localopenai.BatchResult{ErrorCode: "batch_expired"}
		}
		return localopenai.BatchResult{ErrorCode: "interrupted"}
	}
	if w.overflow {
		return localopenai.BatchResult{ErrorCode: "batch_output_limit"}
	}
	if !validLocalBatchResponse(claim.Endpoint, w.status, w.body.Bytes()) {
		return localopenai.BatchResult{ErrorCode: "invalid_response"}
	}
	return localopenai.BatchResult{Status: w.status, RequestID: w.header.Get("X-Client-Request-ID"), Body: append(json.RawMessage(nil), w.body.Bytes()...)}
}

func validLocalBatchResponse(endpoint string, status int, body []byte) bool {
	if (endpoint != "/v1/responses" && endpoint != "/v1/chat/completions") || !localJSONNoDuplicateKeys(body) {
		return false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil || object == nil {
		return false
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return status >= 400 && status <= 599 && localJSONNoDuplicateKeys(object["error"])
	}
	if raw := object["error"]; len(raw) != 0 && string(raw) != "null" {
		return false
	}
	var id, kind string
	if len(object["id"]) == 0 || json.Unmarshal(object["id"], &id) != nil || strings.TrimSpace(id) == "" {
		return false
	}
	if len(object["object"]) == 0 || json.Unmarshal(object["object"], &kind) != nil {
		return false
	}
	switch endpoint {
	case "/v1/responses":
		var items []json.RawMessage
		if kind != "response" || string(object["status"]) != `"completed"` ||
			json.Unmarshal(object["output"], &items) != nil || items == nil {
			return false
		}
		for _, item := range items {
			var entry struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(item, &entry) != nil || strings.TrimSpace(entry.Type) == "" {
				return false
			}
		}
		return true
	case "/v1/chat/completions":
		var choices []struct {
			Message struct {
				Role string `json:"role"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		}
		if kind != "chat.completion" || json.Unmarshal(object["choices"], &choices) != nil || len(choices) == 0 {
			return false
		}
		for _, choice := range choices {
			if choice.Message.Role != "assistant" || strings.TrimSpace(choice.FinishReason) == "" {
				return false
			}
		}
		return true
	default:
		return false
	}
}
