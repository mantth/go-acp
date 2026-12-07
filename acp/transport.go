package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
)

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("acp json-rpc error (%d): %s", e.Code, e.Message)
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// InboundHandler handles incoming JSON-RPC requests and notifications from the peer.
// For notifications (isRequest == false), the returned result and error are ignored.
type InboundHandler func(ctx context.Context, method string, params json.RawMessage, isRequest bool) (any, error)

// Conn is a bidirectional newline-delimited JSON-RPC 2.0 connection used by both ACP Clients and Agents.
type Conn struct {
	r       io.Reader
	w       io.Writer
	handler InboundHandler

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendMu  sync.Mutex
	pending map[string]chan rpcEnvelope

	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
	readErr   error
}

// NewConn creates and starts a bidirectional ndjson JSON-RPC 2.0 connection.
func NewConn(r io.Reader, w io.Writer, handler InboundHandler) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Conn{
		r:       r,
		w:       w,
		handler: handler,
		pending: make(map[string]chan rpcEnvelope),
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Done returns a channel closed when the underlying reader reaches EOF or errors.
func (c *Conn) Done() <-chan struct{} {
	return c.done
}

// Close cancels in-flight handlers and stops waiting on pending calls.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		if closer, ok := c.w.(io.Closer); ok {
			_ = closer.Close()
		}
	})
	return nil
}

// Call sends a JSON-RPC 2.0 request and waits for the peer's response.
func (c *Conn) Call(ctx context.Context, method string, params any, out any) error {
	id := c.nextID.Add(1)
	idKey := fmt.Sprintf("%d", id)
	respCh := make(chan rpcEnvelope, 1)

	c.pendMu.Lock()
	c.pending[idKey] = respCh
	c.pendMu.Unlock()

	defer func() {
		c.pendMu.Lock()
		delete(c.pending, idKey)
		c.pendMu.Unlock()
	}()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := c.writeJSON(req); err != nil {
		return fmt.Errorf("acp call %s write: %w", method, err)
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		if c.readErr != nil {
			return fmt.Errorf("acp connection closed during %s: %w", method, c.readErr)
		}
		return fmt.Errorf("acp connection closed during %s", method)
	case env := <-respCh:
		if env.Error != nil {
			return env.Error
		}
		if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
			if err := json.Unmarshal(env.Result, out); err != nil {
				return fmt.Errorf("acp decode %s result: %w", method, err)
			}
		}
		return nil
	}
}

// Notify sends a one-way JSON-RPC 2.0 notification (no id, no response expected).
func (c *Conn) Notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return c.writeJSON(msg)
}

func (c *Conn) writeJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(raw)
	return err
}

func (c *Conn) readLoop() {
	defer close(c.done)
	defer c.cancel()

	sc := bufio.NewScanner(c.r)
	// Support frames up to 10 MiB per ACP production guidance.
	sc.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var env rpcEnvelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			continue
		}

		// Response to an outbound request.
		if env.Method == "" && len(env.ID) > 0 {
			idKey := normalizeRPCID(env.ID)
			c.pendMu.Lock()
			ch, ok := c.pending[idKey]
			c.pendMu.Unlock()
			if ok {
				ch <- env
			}
			continue
		}

		// Inbound notification (run sequentially in receive order to preserve streaming order).
		if env.Method != "" && len(env.ID) == 0 {
			if c.handler != nil {
				_, _ = c.handler(c.ctx, env.Method, env.Params, false)
			}
			continue
		}

		// Inbound request (handle concurrently so handler can issue nested calls back to peer).
		if env.Method != "" && len(env.ID) > 0 {
			go c.handleInboundRequest(env)
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		c.readErr = err
	}
}

func (c *Conn) handleInboundRequest(env rpcEnvelope) {
	if c.handler == nil {
		_ = c.writeError(env.ID, ErrCodeMethodNotFound, fmt.Sprintf("method %q not implemented", env.Method))
		return
	}
	res, err := c.handler(c.ctx, env.Method, env.Params, true)
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			_ = c.writeError(env.ID, rpcErr.Code, rpcErr.Message)
			return
		}
		_ = c.writeError(env.ID, ErrCodeInternalError, err.Error())
		return
	}
	if res == nil {
		res = map[string]any{}
	}
	_ = c.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      env.ID,
		"result":  res,
	})
}

func (c *Conn) writeError(id json.RawMessage, code int, msg string) error {
	return c.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   RPCError{Code: code, Message: msg},
	})
}

func normalizeRPCID(raw json.RawMessage) string {
	return strings.Trim(strings.TrimSpace(string(raw)), `"`)
}
