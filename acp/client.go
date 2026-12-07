package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
)

// ClientHandler handles callbacks sent from the ACP Agent to the Client.
type ClientHandler interface {
	OnSessionUpdate(ctx context.Context, note SessionNotification)
	OnRequestPermission(ctx context.Context, req RequestPermissionRequest) (RequestPermissionResponse, error)
}

// FSHandler is an optional interface that a ClientHandler may implement to support
// fs/read_text_file and fs/write_text_file callbacks from the Agent.
type FSHandler interface {
	OnReadTextFile(ctx context.Context, req ReadTextFileRequest) (ReadTextFileResponse, error)
	OnWriteTextFile(ctx context.Context, req WriteTextFileRequest) (WriteTextFileResponse, error)
}

// FuncClientHandler is a convenience adapter implementing ClientHandler with function fields.
type FuncClientHandler struct {
	SessionUpdate     func(ctx context.Context, note SessionNotification)
	RequestPermission func(ctx context.Context, req RequestPermissionRequest) (RequestPermissionResponse, error)
}

func (f FuncClientHandler) OnSessionUpdate(ctx context.Context, note SessionNotification) {
	if f.SessionUpdate != nil {
		f.SessionUpdate(ctx, note)
	}
}

func (f FuncClientHandler) OnRequestPermission(ctx context.Context, req RequestPermissionRequest) (RequestPermissionResponse, error) {
	if f.RequestPermission != nil {
		return f.RequestPermission(ctx, req)
	}
	// Default: select first allow option if available, otherwise cancel.
	for _, opt := range req.Options {
		if opt.Kind == PermissionAllowOnce || opt.Kind == PermissionAllowAlways {
			return SelectPermission(opt.OptionID), nil
		}
	}
	return CancelPermission(), nil
}

// Client is an ACP v1 client driving an ACP Agent over a bidirectional JSON-RPC 2.0 stream.
type Client struct {
	conn    *Conn
	handler ClientHandler
}

// NewClient connects an ACP Client over the provided reader (agent stdout) and writer (agent stdin).
func NewClient(r io.Reader, w io.Writer, handler ClientHandler) *Client {
	if handler == nil {
		handler = FuncClientHandler{}
	}
	c := &Client{handler: handler}
	c.conn = NewConn(r, w, c.handleInbound)
	return c
}

func (c *Client) handleInbound(ctx context.Context, method string, params json.RawMessage, isRequest bool) (any, error) {
	switch method {
	case MethodSessionUpdate:
		var note SessionNotification
		if err := json.Unmarshal(params, &note); err == nil {
			c.handler.OnSessionUpdate(ctx, note)
		}
		return nil, nil

	case MethodSessionRequestPermission:
		var req RequestPermissionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return c.handler.OnRequestPermission(ctx, req)

	case MethodFSReadTextFile:
		fsHandler, ok := c.handler.(FSHandler)
		if !ok {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: "fs/read_text_file not supported"}
		}
		var req ReadTextFileRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return fsHandler.OnReadTextFile(ctx, req)

	case MethodFSWriteTextFile:
		fsHandler, ok := c.handler.(FSHandler)
		if !ok {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: "fs/write_text_file not supported"}
		}
		var req WriteTextFileRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return fsHandler.OnWriteTextFile(ctx, req)

	default:
		if isRequest {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: fmt.Sprintf("method %q not supported", method)}
		}
		return nil, nil
	}
}

// Done returns a channel closed when the underlying connection closes.
func (c *Client) Done() <-chan struct{} { return c.conn.Done() }

// Close closes the underlying JSON-RPC connection.
func (c *Client) Close() error { return c.conn.Close() }

// Initialize performs the ACP initialize handshake.
func (c *Client) Initialize(ctx context.Context, req InitializeRequest) (*InitializeResponse, error) {
	if req.ProtocolVersion == 0 {
		req.ProtocolVersion = ProtocolVersion
	}
	if req.ClientCapabilities == nil {
		_, hasFS := c.handler.(FSHandler)
		req.ClientCapabilities = &ClientCapabilities{
			FS: &FileSystemCapability{
				ReadTextFile:  hasFS,
				WriteTextFile: hasFS,
			},
			Terminal: false,
		}
	}
	var resp InitializeResponse
	if err := c.conn.Call(ctx, MethodInitialize, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// NewSession creates a new ACP session.
func (c *Client) NewSession(ctx context.Context, req NewSessionRequest) (*NewSessionResponse, error) {
	if req.MCPServers == nil {
		req.MCPServers = []MCPServer{}
	}
	var resp NewSessionResponse
	if err := c.conn.Call(ctx, MethodSessionNew, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// LoadSession resumes an existing ACP session (requires agentCapabilities.loadSession == true).
func (c *Client) LoadSession(ctx context.Context, req LoadSessionRequest) (*LoadSessionResponse, error) {
	if req.MCPServers == nil {
		req.MCPServers = []MCPServer{}
	}
	var resp LoadSessionResponse
	if err := c.conn.Call(ctx, MethodSessionLoad, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Prompt sends a prompt turn to the active session and waits for the stop reason.
func (c *Client) Prompt(ctx context.Context, req PromptRequest) (*PromptResponse, error) {
	var resp PromptResponse
	if err := c.conn.Call(ctx, MethodSessionPrompt, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// PromptText is a convenience helper sending a single plain-text prompt block.
func (c *Client) PromptText(ctx context.Context, sessionID, text string) (*PromptResponse, error) {
	return c.Prompt(ctx, PromptRequest{
		SessionID: sessionID,
		Prompt:    []ContentBlock{TextContent(text)},
	})
}

// Cancel sends a session/cancel notification to interrupt an in-flight turn.
func (c *Client) Cancel(sessionID string) error {
	return c.conn.Notify(MethodSessionCancel, CancelNotification{SessionID: sessionID})
}

// SetSessionMode switches the session mode if supported by the agent.
func (c *Client) SetSessionMode(ctx context.Context, sessionID, modeID string) error {
	return c.conn.Call(ctx, MethodSessionSetMode, SetSessionModeRequest{
		SessionID: sessionID,
		ModeID:    modeID,
	}, nil)
}
