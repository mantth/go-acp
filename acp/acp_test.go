package acp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockAgent struct {
	mu           sync.Mutex
	lastMCPs     []MCPServer
	canceledIDs  []string
	loadedIDs    []string
	activeModeID string
}

func (a *mockAgent) Initialize(_ context.Context, _ InitializeRequest) (InitializeResponse, error) {
	return InitializeResponse{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &Implementation{Name: "mock-acp-agent", Version: "1.0.0"},
		AgentCapabilities: &AgentCapabilities{
			LoadSession:         true,
			MCPCapabilities:     &MCPCapabilities{HTTP: true},
			SessionCapabilities: &SessionCapabilities{SystemPrompt: true},
		},
	}, nil
}

func (a *mockAgent) NewSession(_ context.Context, req NewSessionRequest) (NewSessionResponse, error) {
	a.mu.Lock()
	a.lastMCPs = req.MCPServers
	a.mu.Unlock()
	return NewSessionResponse{SessionID: "sess_1"}, nil
}

func (a *mockAgent) LoadSession(_ context.Context, peer *AgentPeer, req LoadSessionRequest) (LoadSessionResponse, error) {
	a.mu.Lock()
	a.loadedIDs = append(a.loadedIDs, req.SessionID)
	a.mu.Unlock()
	_ = peer.SendUpdate(req.SessionID, AgentMessageUpdate("[replayed]"))
	return LoadSessionResponse{}, nil
}

func (a *mockAgent) SetSessionMode(_ context.Context, req SetSessionModeRequest) error {
	a.mu.Lock()
	a.activeModeID = req.ModeID
	a.mu.Unlock()
	return nil
}

func (a *mockAgent) Prompt(ctx context.Context, peer *AgentPeer, req PromptRequest) (PromptResponse, error) {
	_ = peer.SendUpdate(req.SessionID, AgentThoughtUpdate("thinking..."))
	_ = peer.SendUpdate(req.SessionID, ToolCallProgressUpdate("tc_1", "Read config", "in_progress"))

	// Ask client for permission
	perm, err := peer.RequestPermission(ctx, RequestPermissionRequest{
		SessionID: req.SessionID,
		ToolCall:  PermissionToolCall{ToolCallID: "tc_1", Title: "Read config"},
		Options: []PermissionOption{
			{OptionID: "allow_1", Name: "Allow once", Kind: PermissionAllowOnce},
			{OptionID: "deny_1", Name: "Reject", Kind: PermissionRejectOnce},
		},
	})
	if err != nil {
		return PromptResponse{}, err
	}

	// Read a file via client FS callback
	fileResp, err := peer.ReadTextFile(ctx, ReadTextFileRequest{
		SessionID: req.SessionID,
		Path:      "/tmp/demo.txt",
	})
	if err != nil {
		return PromptResponse{}, err
	}

	var input string
	if len(req.Prompt) > 0 {
		input = req.Prompt[0].Text
	}
	_ = peer.SendUpdate(req.SessionID, AgentMessageUpdate("echo:"+input+"|perm="+perm.Outcome.OptionID+"|file="+fileResp.Content))
	return PromptResponse{StopReason: StopReasonEndTurn}, nil
}

func (a *mockAgent) Cancel(_ context.Context, note CancelNotification) {
	a.mu.Lock()
	a.canceledIDs = append(a.canceledIDs, note.SessionID)
	a.mu.Unlock()
}

type mockFSClient struct {
	mu      sync.Mutex
	updates []SessionUpdate
}

func (c *mockFSClient) OnSessionUpdate(_ context.Context, note SessionNotification) {
	c.mu.Lock()
	c.updates = append(c.updates, note.Update)
	c.mu.Unlock()
}

func (c *mockFSClient) OnRequestPermission(_ context.Context, req RequestPermissionRequest) (RequestPermissionResponse, error) {
	for _, o := range req.Options {
		if o.Kind == PermissionAllowOnce {
			return SelectPermission(o.OptionID), nil
		}
	}
	return CancelPermission(), nil
}

func (c *mockFSClient) OnReadTextFile(_ context.Context, _ ReadTextFileRequest) (ReadTextFileResponse, error) {
	return ReadTextFileResponse{Content: "hello-file"}, nil
}

func (c *mockFSClient) OnWriteTextFile(_ context.Context, _ WriteTextFileRequest) (WriteTextFileResponse, error) {
	return WriteTextFileResponse{}, nil
}

func TestClientAgentFullLifecycle(t *testing.T) {
	c2aR, c2aW := io.Pipe()
	a2cR, a2cW := io.Pipe()

	agentImpl := &mockAgent{}
	srv := NewAgentServer(c2aR, a2cW, agentImpl)
	defer srv.Close()

	clientHandler := &mockFSClient{}
	client := NewClient(a2cR, c2aW, clientHandler)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Initialize
	initResp, err := client.Initialize(ctx, InitializeRequest{
		ClientInfo: &Implementation{Name: "test-client", Version: "0.1.0"},
	})
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if initResp.ProtocolVersion != ProtocolVersion {
		t.Fatalf("unexpected protocolVersion: %d", initResp.ProtocolVersion)
	}
	if !initResp.AgentCapabilities.SupportsHTTPMCP() {
		t.Fatalf("expected agent to advertise HTTP MCP capability")
	}
	if !initResp.AgentCapabilities.SupportsSystemPrompt() {
		t.Fatalf("expected agent to advertise systemPrompt capability")
	}

	// 2. NewSession with HTTP & Stdio MCP servers
	sessResp, err := client.NewSession(ctx, NewSessionRequest{
		Cwd: "/workspace",
		MCPServers: []MCPServer{
			NewHTTPMCPServer("ateam", "http://127.0.0.1:8080/mcp", HTTPHeader{Name: "Authorization", Value: "Bearer tok"}),
			NewStdioMCPServer("local-tool", "/usr/bin/env", []string{"foo"}),
		},
		SystemPrompt: "Be concise.",
	})
	if err != nil {
		t.Fatalf("NewSession failed: %v", err)
	}
	if sessResp.SessionID != "sess_1" {
		t.Fatalf("unexpected sessionId: %s", sessResp.SessionID)
	}

	// 3. SetSessionMode
	if err := client.SetSessionMode(ctx, sessResp.SessionID, "architect"); err != nil {
		t.Fatalf("SetSessionMode failed: %v", err)
	}
	agentImpl.mu.Lock()
	mode := agentImpl.activeModeID
	agentImpl.mu.Unlock()
	if mode != "architect" {
		t.Fatalf("expected mode 'architect', got %q", mode)
	}

	// 4. Prompt with permission + FS callback + streaming updates
	promptResp, err := client.PromptText(ctx, sessResp.SessionID, "build sdk")
	if err != nil {
		t.Fatalf("PromptText failed: %v", err)
	}
	if promptResp.StopReason != StopReasonEndTurn {
		t.Fatalf("expected stopReason end_turn, got %s", promptResp.StopReason)
	}

	clientHandler.mu.Lock()
	var texts []string
	for _, u := range clientHandler.updates {
		if u.SessionUpdate == SessionUpdateAgentMessageChunk && u.Content != nil {
			texts = append(texts, u.Content.Text)
		}
	}
	clientHandler.mu.Unlock()

	joined := strings.Join(texts, "")
	if !strings.Contains(joined, "echo:build sdk|perm=allow_1|file=hello-file") {
		t.Fatalf("unexpected streamed message output: %q", joined)
	}

	// 5. LoadSession
	if _, err := client.LoadSession(ctx, LoadSessionRequest{SessionID: "sess_1", Cwd: "/workspace"}); err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}

	// 6. Cancel notification
	if err := client.Cancel("sess_1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		agentImpl.mu.Lock()
		n := len(agentImpl.canceledIDs)
		agentImpl.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	agentImpl.mu.Lock()
	if len(agentImpl.canceledIDs) != 1 || agentImpl.canceledIDs[0] != "sess_1" {
		agentImpl.mu.Unlock()
		t.Fatalf("expected cancel notification for sess_1")
	}
	agentImpl.mu.Unlock()
}

func TestMCPServerWireFormat(t *testing.T) {
	// stdio entry with an empty env must still serialize all four required keys
	// (name/command/args/env); omitempty must never drop empty-but-required
	// collections (regression for the -32602 "Invalid params" failure against
	// strict agents such as @agentclientprotocol/sdk).
	stdio := NewStdioMCPServer("ateam", "/usr/local/bin/ateam", []string{"mcp"})
	rawStdio, err := json.Marshal(stdio)
	if err != nil {
		t.Fatalf("marshal stdio: %v", err)
	}
	var mStdio map[string]any
	_ = json.Unmarshal(rawStdio, &mStdio)
	if _, exists := mStdio["type"]; exists {
		t.Fatalf("McpServerStdio must omit 'type' field per ACP v1 schema: %s", string(rawStdio))
	}
	for _, key := range []string{"name", "command", "args", "env"} {
		if _, exists := mStdio[key]; !exists {
			t.Fatalf("McpServerStdio must always include required key %q: %s", key, string(rawStdio))
		}
	}
	if _, ok := mStdio["env"].([]any); !ok {
		t.Fatalf("McpServerStdio 'env' must serialize as a JSON array, got %T: %s", mStdio["env"], string(rawStdio))
	}

	// A client-built stdio entry without calling the constructor (nil slices)
	// must serialize identically well.
	zeroStdio, err := json.Marshal(MCPServer{Name: "probe", Command: `C:\ateam\ateam.exe`})
	if err != nil {
		t.Fatalf("marshal zero stdio: %v", err)
	}
	var mZero map[string]any
	_ = json.Unmarshal(zeroStdio, &mZero)
	for _, key := range []string{"name", "command", "args", "env"} {
		if _, exists := mZero[key]; !exists {
			t.Fatalf("zero-value stdio entry missing required key %q: %s", key, string(zeroStdio))
		}
	}

	// http/sse entries must always carry the required "headers" key.
	httpSrv := NewHTTPMCPServer("ateam", "http://127.0.0.1:8080/mcp", HTTPHeader{Name: "Authorization", Value: "Bearer xyz"})
	rawHTTP, err := json.Marshal(httpSrv)
	if err != nil {
		t.Fatalf("marshal http: %v", err)
	}
	var mHTTP map[string]any
	_ = json.Unmarshal(rawHTTP, &mHTTP)
	if mHTTP["type"] != "http" {
		t.Fatalf("McpServerHttp must include type='http': %s", string(rawHTTP))
	}
	for _, key := range []string{"type", "name", "url", "headers"} {
		if _, exists := mHTTP[key]; !exists {
			t.Fatalf("McpServerHttp must always include required key %q: %s", key, string(rawHTTP))
		}
	}

	// http entry without any headers must still emit "headers": [].
	noHdr, err := json.Marshal(NewHTTPMCPServer("probe", "http://127.0.0.1:9/mcp"))
	if err != nil {
		t.Fatalf("marshal http without headers: %v", err)
	}
	var mNoHdr map[string]any
	_ = json.Unmarshal(noHdr, &mNoHdr)
	if _, ok := mNoHdr["headers"].([]any); !ok {
		t.Fatalf("McpServerHttp 'headers' must serialize as a JSON array even when empty: %s", string(noHdr))
	}

	// sse entries follow the http wire shape.
	sseSrv := NewHTTPMCPServer("probe", "http://127.0.0.1:9/mcp")
	sseSrv.Type = "sse"
	rawSSE, err := json.Marshal(sseSrv)
	if err != nil {
		t.Fatalf("marshal sse: %v", err)
	}
	var mSSE map[string]any
	_ = json.Unmarshal(rawSSE, &mSSE)
	if mSSE["type"] != "sse" {
		t.Fatalf("sse entry must include type='sse': %s", string(rawSSE))
	}
}

func TestUnsupportedMethodReturnsMethodNotFound(t *testing.T) {
	c2aR, c2aW := io.Pipe()
	a2cR, a2cW := io.Pipe()

	// Minimal handler without SessionLoader
	srv := NewAgentServer(c2aR, a2cW, minimalAgent{})
	defer srv.Close()
	client := NewClient(a2cR, c2aW, nil)
	defer client.Close()

	_, err := client.LoadSession(context.Background(), LoadSessionRequest{SessionID: "s1", Cwd: "/tmp"})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != ErrCodeMethodNotFound {
		t.Fatalf("expected JSON-RPC -32601 MethodNotFound, got: %v", err)
	}
}

type minimalAgent struct{}

func (minimalAgent) Initialize(_ context.Context, _ InitializeRequest) (InitializeResponse, error) {
	return InitializeResponse{ProtocolVersion: ProtocolVersion}, nil
}
func (minimalAgent) NewSession(_ context.Context, _ NewSessionRequest) (NewSessionResponse, error) {
	return NewSessionResponse{SessionID: "s1"}, nil
}
func (minimalAgent) Prompt(_ context.Context, _ *AgentPeer, _ PromptRequest) (PromptResponse, error) {
	return PromptResponse{StopReason: StopReasonEndTurn}, nil
}
func (minimalAgent) Cancel(_ context.Context, _ CancelNotification) {}
