package acp

import "encoding/json"

// Implementation describes a client or agent implementation.
type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// ---------- Initialize ----------

type ClientCapabilities struct {
	FS       *FileSystemCapability `json:"fs,omitempty"`
	Terminal bool                  `json:"terminal,omitempty"`
	Meta     map[string]any        `json:"_meta,omitempty"`
}

type FileSystemCapability struct {
	ReadTextFile  bool `json:"readTextFile,omitempty"`
	WriteTextFile bool `json:"writeTextFile,omitempty"`
}

type InitializeRequest struct {
	ProtocolVersion    int                 `json:"protocolVersion"`
	ClientCapabilities *ClientCapabilities `json:"clientCapabilities,omitempty"`
	ClientInfo         *Implementation     `json:"clientInfo,omitempty"`
	Meta               map[string]any      `json:"_meta,omitempty"`
}

type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embeddedContext,omitempty"`
}

type MCPCapabilities struct {
	HTTP bool `json:"http,omitempty"`
	SSE  bool `json:"sse,omitempty"`
}

type SessionCapabilities struct {
	SystemPrompt any `json:"systemPrompt,omitempty"`
}

type AgentCapabilities struct {
	LoadSession         bool                 `json:"loadSession,omitempty"`
	PromptCapabilities  *PromptCapabilities  `json:"promptCapabilities,omitempty"`
	MCPCapabilities     *MCPCapabilities     `json:"mcpCapabilities,omitempty"`
	SessionCapabilities *SessionCapabilities `json:"sessionCapabilities,omitempty"`
	Meta                map[string]any       `json:"_meta,omitempty"`
}

// SupportsHTTPMCP reports whether the agent explicitly advertises HTTP MCP transport.
func (c *AgentCapabilities) SupportsHTTPMCP() bool {
	return c != nil && c.MCPCapabilities != nil && c.MCPCapabilities.HTTP
}

// SupportsSystemPrompt reports whether the agent advertises sessionCapabilities.systemPrompt.
func (c *AgentCapabilities) SupportsSystemPrompt() bool {
	if c == nil || c.SessionCapabilities == nil {
		return false
	}
	v := c.SessionCapabilities.SystemPrompt
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return true
}

type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type InitializeResponse struct {
	ProtocolVersion   int                `json:"protocolVersion"`
	AgentCapabilities *AgentCapabilities `json:"agentCapabilities,omitempty"`
	AgentInfo         *Implementation    `json:"agentInfo,omitempty"`
	AuthMethods       []AuthMethod       `json:"authMethods,omitempty"`
	Meta              map[string]any     `json:"_meta,omitempty"`
}

// ---------- MCP Servers ----------

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer represents an ACP v1 McpServer union (stdio, http, or sse).
// Per ACP v1 schema, stdio omits "type" while http/sse set Type="http" or "sse".
type MCPServer struct {
	Type    string        `json:"type,omitempty"`
	Name    string        `json:"name"`
	URL     string        `json:"url,omitempty"`
	Headers []HTTPHeader  `json:"headers,omitempty"`
	Command string        `json:"command,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Env     []EnvVariable `json:"env,omitempty"`
}

// MarshalJSON serializes MCPServer per the ACP v1 schema discriminated union.
//
// The schema marks "args" and "env" as required for the stdio variant and
// "headers" as required for the http/sse variants. Without a custom marshaler,
// Go's `omitempty` drops empty (but required) collections entirely, producing
// payloads like {"name":...,"command":...} that strict agents (e.g. the
// official @agentclientprotocol/sdk validators) reject with -32602
// "Invalid params". This marshaler guarantees empty collections are emitted
// as `[]` so required keys are always present.
func (m MCPServer) MarshalJSON() ([]byte, error) {
	if m.Type == "http" || m.Type == "sse" {
		headers := m.Headers
		if headers == nil {
			headers = []HTTPHeader{}
		}
		return json.Marshal(struct {
			Type    string       `json:"type"`
			Name    string       `json:"name"`
			URL     string       `json:"url"`
			Headers []HTTPHeader `json:"headers"`
		}{m.Type, m.Name, m.URL, headers})
	}
	args := m.Args
	if args == nil {
		args = []string{}
	}
	env := m.Env
	if env == nil {
		env = []EnvVariable{}
	}
	return json.Marshal(struct {
		Name    string        `json:"name"`
		Command string        `json:"command"`
		Args    []string      `json:"args"`
		Env     []EnvVariable `json:"env"`
	}{m.Name, m.Command, args, env})
}

// NewHTTPMCPServer constructs an HTTP MCPServer entry.
func NewHTTPMCPServer(name, url string, headers ...HTTPHeader) MCPServer {
	if headers == nil {
		headers = []HTTPHeader{}
	}
	return MCPServer{
		Type:    "http",
		Name:    name,
		URL:     url,
		Headers: headers,
	}
}

// NewStdioMCPServer constructs a mandatory-support Stdio MCPServer entry (without "type").
func NewStdioMCPServer(name, command string, args []string, env ...EnvVariable) MCPServer {
	if args == nil {
		args = []string{}
	}
	if env == nil {
		env = []EnvVariable{}
	}
	return MCPServer{
		Name:    name,
		Command: command,
		Args:    args,
		Env:     env,
	}
}

// ---------- Sessions ----------

type NewSessionRequest struct {
	Cwd                   string         `json:"cwd"`
	AdditionalDirectories []string       `json:"additionalDirectories,omitempty"`
	MCPServers            []MCPServer    `json:"mcpServers"`
	SystemPrompt          any            `json:"systemPrompt,omitempty"`
	Meta                  map[string]any `json:"_meta,omitempty"`
}

type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

type NewSessionResponse struct {
	SessionID string            `json:"sessionId"`
	Modes     *SessionModeState `json:"modes,omitempty"`
	Meta      map[string]any    `json:"_meta,omitempty"`
}

type LoadSessionRequest struct {
	SessionID             string         `json:"sessionId"`
	Cwd                   string         `json:"cwd"`
	AdditionalDirectories []string       `json:"additionalDirectories,omitempty"`
	MCPServers            []MCPServer    `json:"mcpServers"`
	SystemPrompt          any            `json:"systemPrompt,omitempty"`
	Meta                  map[string]any `json:"_meta,omitempty"`
}

type LoadSessionResponse struct {
	Modes *SessionModeState `json:"modes,omitempty"`
	Meta  map[string]any    `json:"_meta,omitempty"`
}

type SetSessionModeRequest struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type CancelNotification struct {
	SessionID string `json:"sessionId"`
}

// ---------- Prompts & Content Blocks ----------

type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
}

// TextContent creates a plain text ContentBlock.
func TextContent(text string) ContentBlock {
	return ContentBlock{Type: "text", Text: text}
}

type PromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
	Meta      map[string]any `json:"_meta,omitempty"`
}

type StopReason string

const (
	StopReasonEndTurn         StopReason = "end_turn"
	StopReasonMaxTokens       StopReason = "max_tokens"
	StopReasonMaxTurnRequests StopReason = "max_turn_requests"
	StopReasonRefusal         StopReason = "refusal"
	StopReasonCancelled       StopReason = "cancelled"
)

type PromptResponse struct {
	StopReason StopReason     `json:"stopReason"`
	Meta       map[string]any `json:"_meta,omitempty"`
}

// ---------- Session Updates (Agent -> Client notifications) ----------

const (
	SessionUpdateUserMessageChunk   = "user_message_chunk"
	SessionUpdateAgentMessageChunk  = "agent_message_chunk"
	SessionUpdateAgentThoughtChunk  = "agent_thought_chunk"
	SessionUpdateToolCall           = "tool_call"
	SessionUpdateToolCallUpdate     = "tool_call_update"
	SessionUpdatePlan               = "plan"
	SessionUpdateCurrentModeUpdate  = "current_mode_update"
	SessionUpdateAvailableCommands  = "available_commands_update"
)

type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority,omitempty"` // high | medium | low
	Status   string `json:"status,omitempty"`   // pending | in_progress | completed
}

type SessionUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       *ContentBlock   `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	RawInput      json.RawMessage `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage `json:"rawOutput,omitempty"`
	Entries       []PlanEntry     `json:"entries,omitempty"`
	CurrentModeID string          `json:"currentModeId,omitempty"`
}

type SessionNotification struct {
	SessionID string         `json:"sessionId"`
	Update    SessionUpdate  `json:"update"`
	Meta      map[string]any `json:"_meta,omitempty"`
}

func AgentMessageUpdate(text string) SessionUpdate {
	b := TextContent(text)
	return SessionUpdate{SessionUpdate: SessionUpdateAgentMessageChunk, Content: &b}
}

func AgentThoughtUpdate(text string) SessionUpdate {
	b := TextContent(text)
	return SessionUpdate{SessionUpdate: SessionUpdateAgentThoughtChunk, Content: &b}
}

func ToolCallProgressUpdate(toolCallID, title, status string) SessionUpdate {
	return SessionUpdate{
		SessionUpdate: SessionUpdateToolCallUpdate,
		ToolCallID:    toolCallID,
		Title:         title,
		Status:        status,
	}
}

// ---------- Permission Requests (Agent -> Client) ----------

type PermissionOptionKind string

const (
	PermissionAllowOnce    PermissionOptionKind = "allow_once"
	PermissionAllowAlways  PermissionOptionKind = "allow_always"
	PermissionRejectOnce   PermissionOptionKind = "reject_once"
	PermissionRejectAlways PermissionOptionKind = "reject_always"
)

type PermissionOption struct {
	OptionID string               `json:"optionId"`
	Name     string               `json:"name"`
	Kind     PermissionOptionKind `json:"kind"`
}

type PermissionToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Title      string          `json:"title,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Status     string          `json:"status,omitempty"`
	RawInput   json.RawMessage `json:"rawInput,omitempty"`
}

type RequestPermissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  PermissionToolCall `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
	Meta      map[string]any     `json:"_meta,omitempty"`
}

type RequestPermissionOutcome struct {
	Outcome  string `json:"outcome"` // "selected" | "cancelled"
	OptionID string `json:"optionId,omitempty"`
}

type RequestPermissionResponse struct {
	Outcome RequestPermissionOutcome `json:"outcome"`
	Meta    map[string]any           `json:"_meta,omitempty"`
}

func SelectPermission(optionID string) RequestPermissionResponse {
	return RequestPermissionResponse{
		Outcome: RequestPermissionOutcome{
			Outcome:  "selected",
			OptionID: optionID,
		},
	}
}

func CancelPermission() RequestPermissionResponse {
	return RequestPermissionResponse{
		Outcome: RequestPermissionOutcome{Outcome: "cancelled"},
	}
}

// ---------- File System Callbacks (Agent -> Client, optional) ----------

type ReadTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Line      *int   `json:"line,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
}

type ReadTextFileResponse struct {
	Content string `json:"content"`
}

type WriteTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
}

type WriteTextFileResponse struct{}
