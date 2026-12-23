package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpMessage struct {
	ID        uint64          `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type cdpResult struct {
	result json.RawMessage
	err    error
}

type cdpClient struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	mu        sync.Mutex
	nextID    uint64
	pending   map[uint64]chan cdpResult
	events    chan cdpMessage
	done      chan struct{}
	doneOnce  sync.Once
	closeOnce sync.Once
}

func dialCDP(ctx context.Context, endpoint string) (*cdpClient, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		Proxy:            nil,
	}
	conn, response, err := dialer.DialContext(ctx, endpoint, http.Header{})
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("connect to local browser debugging endpoint (HTTP %d): %w", response.StatusCode, err)
		}
		return nil, fmt.Errorf("connect to local browser debugging endpoint: %w", err)
	}
	conn.SetReadLimit(256 << 10)
	client := &cdpClient{
		conn:    conn,
		pending: make(map[uint64]chan cdpResult),
		events:  make(chan cdpMessage, 128),
		done:    make(chan struct{}),
	}
	go client.readLoop()
	return client, nil
}

func (c *cdpClient) readLoop() {
	defer close(c.events)
	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			c.finish(fmt.Errorf("browser debugging connection closed: %w", err))
			return
		}
		var message cdpMessage
		if err := json.Unmarshal(payload, &message); err != nil {
			c.finish(fmt.Errorf("decode browser debugging message: %w", err))
			return
		}
		if message.ID != 0 {
			c.mu.Lock()
			waiter := c.pending[message.ID]
			delete(c.pending, message.ID)
			c.mu.Unlock()
			if waiter != nil {
				if message.Error != nil {
					waiter <- cdpResult{err: fmt.Errorf("browser command %d: %s", message.Error.Code, message.Error.Message)}
				} else {
					waiter <- cdpResult{result: message.Result}
				}
			}
			continue
		}
		if message.Method == "Runtime.bindingCalled" {
			select {
			case c.events <- message:
			case <-c.done:
				return
			default:
				c.finish(errors.New("browser event queue overflow"))
				return
			}
		}
	}
}

func (c *cdpClient) finish(err error) {
	c.doneOnce.Do(func() {
		close(c.done)
		c.mu.Lock()
		pending := c.pending
		c.pending = make(map[uint64]chan cdpResult)
		c.mu.Unlock()
		for _, waiter := range pending {
			waiter <- cdpResult{err: err}
		}
	})
}

func (c *cdpClient) command(ctx context.Context, sessionID, method string, params any, output any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return errors.New("browser debugging connection is closed")
	default:
	}
	c.nextID++
	id := c.nextID
	waiter := make(chan cdpResult, 1)
	c.pending[id] = waiter
	c.mu.Unlock()

	message := map[string]any{"id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	if sessionID != "" {
		message["sessionId"] = sessionID
	}
	c.writeMu.Lock()
	writeErr := ctx.Err()
	if writeErr == nil {
		deadline := time.Now().Add(5 * time.Second)
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
		writeErr = c.conn.SetWriteDeadline(deadline)
		if writeErr == nil {
			writeErr = c.conn.WriteJSON(message)
		}
		if writeErr != nil {
			// A timed-out WebSocket write invalidates the connection.
			_ = c.conn.Close()
		}
	}
	c.writeMu.Unlock()
	if writeErr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("send browser command %s: %w", method, writeErr)
	}

	return c.awaitCommandResult(ctx, id, method, waiter, output)
}

func (c *cdpClient) awaitCommandResult(ctx context.Context, id uint64, method string, waiter <-chan cdpResult, output any) error {
	// Every registered command is completed by readLoop or finish. Waiting on
	// done here would race a reply queued before a subsequent disconnect.
	select {
	case result := <-waiter:
		if result.err != nil {
			return result.err
		}
		if output != nil && len(result.result) > 0 {
			if err := json.Unmarshal(result.result, output); err != nil {
				return fmt.Errorf("decode browser command %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *cdpClient) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.conn.Close()
	})
	<-c.done
	return err
}

func (c *cdpClient) Events() <-chan cdpMessage {
	return c.events
}
