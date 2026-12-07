package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// AgentPeer lets an ACP Agent implementation push session/update notifications
// and invoke callbacks (such as permission prompts or file reads) on the connected Client.
type AgentPeer struct {
	conn *Conn
}

// SendUpdate streams a session/update notification to the Client.
func (p *AgentPeer) SendUpdate(sessionID string, update SessionUpdate) error {
	return p.conn.Notify(MethodSessionUpdate, SessionNotification{
		SessionID: sessionID,
		Update:    update,
	})
}

// RequestPermission asks the Client for user/policy permission before running a tool call.
func (p *AgentPeer) RequestPermission(ctx context.Context, req RequestPermissionRequest) (*RequestPermissionResponse, error) {
	var resp RequestPermissionResponse
	if err := p.conn.Call(ctx, MethodSessionRequestPermission, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ReadTextFile asks the Client to read a text file (requires clientCapabilities.fs.readTextFile).
func (p *AgentPeer) ReadTextFile(ctx context.Context, req ReadTextFileRequest) (*ReadTextFileResponse, error) {
	var resp ReadTextFileResponse
	if err := p.conn.Call(ctx, MethodFSReadTextFile, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// WriteTextFile asks the Client to write a text file (requires clientCapabilities.fs.writeTextFile).
func (p *AgentPeer) WriteTextFile(ctx context.Context, req WriteTextFileRequest) error {
	return p.conn.Call(ctx, MethodFSWriteTextFile, req, nil)
}

// AgentHandler defines the baseline methods every ACP Agent implements.
type AgentHandler interface {
	Initialize(ctx context.Context, req InitializeRequest) (InitializeResponse, error)
	NewSession(ctx context.Context, req NewSessionRequest) (NewSessionResponse, error)
	Prompt(ctx context.Context, peer *AgentPeer, req PromptRequest) (PromptResponse, error)
	Cancel(ctx context.Context, note CancelNotification)
}

// SessionLoader is an optional interface an AgentHandler may implement to support session/load.
type SessionLoader interface {
	LoadSession(ctx context.Context, peer *AgentPeer, req LoadSessionRequest) (LoadSessionResponse, error)
}

// SessionModeSetter is an optional interface an AgentHandler may implement to support session/set_mode.
type SessionModeSetter interface {
	SetSessionMode(ctx context.Context, req SetSessionModeRequest) error
}

// AgentServer serves an AgentHandler over a bidirectional JSON-RPC 2.0 stream.
type AgentServer struct {
	conn    *Conn
	peer    *AgentPeer
	handler AgentHandler
}

// NewAgentServer attaches an AgentHandler to the given reader (client->agent) and writer (agent->client).
func NewAgentServer(r io.Reader, w io.Writer, handler AgentHandler) *AgentServer {
	s := &AgentServer{handler: handler}
	s.conn = NewConn(r, w, s.handleInbound)
	s.peer = &AgentPeer{conn: s.conn}
	return s
}

// Peer returns the AgentPeer for sending notifications/requests to the connected Client.
func (s *AgentServer) Peer() *AgentPeer { return s.peer }

// Done returns a channel closed when the Client disconnects.
func (s *AgentServer) Done() <-chan struct{} { return s.conn.Done() }

// Close closes the underlying connection.
func (s *AgentServer) Close() error { return s.conn.Close() }

// ServeStdio runs an ACP Agent over os.Stdin and os.Stdout until ctx is canceled or stdin reaches EOF.
func ServeStdio(ctx context.Context, handler AgentHandler) error {
	srv := NewAgentServer(os.Stdin, os.Stdout, handler)
	select {
	case <-ctx.Done():
		_ = srv.Close()
		return ctx.Err()
	case <-srv.Done():
		return nil
	}
}

func (s *AgentServer) handleInbound(ctx context.Context, method string, params json.RawMessage, isRequest bool) (any, error) {
	switch method {
	case MethodInitialize:
		var req InitializeRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		resp, err := s.handler.Initialize(ctx, req)
		if err != nil {
			return nil, err
		}
		if resp.ProtocolVersion == 0 {
			resp.ProtocolVersion = ProtocolVersion
		}
		return resp, nil

	case MethodSessionNew:
		var req NewSessionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return s.handler.NewSession(ctx, req)

	case MethodSessionLoad:
		loader, ok := s.handler.(SessionLoader)
		if !ok {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: "session/load not supported"}
		}
		var req LoadSessionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return loader.LoadSession(ctx, s.peer, req)

	case MethodSessionPrompt:
		var req PromptRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		return s.handler.Prompt(ctx, s.peer, req)

	case MethodSessionCancel:
		var note CancelNotification
		if err := json.Unmarshal(params, &note); err == nil {
			s.handler.Cancel(ctx, note)
		}
		return nil, nil

	case MethodSessionSetMode:
		setter, ok := s.handler.(SessionModeSetter)
		if !ok {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: "session/set_mode not supported"}
		}
		var req SetSessionModeRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: ErrCodeInvalidParams, Message: err.Error()}
		}
		if err := setter.SetSessionMode(ctx, req); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	default:
		if isRequest {
			return nil, &RPCError{Code: ErrCodeMethodNotFound, Message: fmt.Sprintf("method %q not implemented", method)}
		}
		return nil, nil
	}
}
