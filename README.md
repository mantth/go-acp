# go-acp

A **zero-dependency** Go SDK for the **[Agent Client Protocol (ACP)](https://agentclientprotocol.com/)** — build both **ACP Clients** (editors, orchestrators, multi-agent hubs) and **ACP Agents** over bidirectional newline-delimited JSON-RPC 2.0 on stdio.

[English](./README.md) · [简体中文](./README.zh-CN.md)

---

## Features

- **Zero External Dependencies**: Pure Go standard library (`go 1.24+`), fast builds, no CGO required.
- **Full Bidirectional ACP v1 Support**:
  - **Client API**: `Initialize`, `NewSession`, `LoadSession`, `Prompt` / `PromptText`, `Cancel`, `SetSessionMode`, plus inbound handlers for `session/update`, `session/request_permission`, and optional `fs/read_text_file` & `fs/write_text_file`.
  - **Agent API**: Implement `acp.AgentHandler` (plus optional `SessionLoader` / `SessionModeSetter`) and serve over stdio in one line with `acp.ServeStdio(ctx, handler)`.
- **Managed Subprocess Spawner (`SpawnClient`)**: Launches local ACP agents (`gemini --acp`, `opencode acp`, `claude-code-acp`, `codex-acp`, etc.) with streaming `stderr`, graceful `Shutdown`, and cross-platform process-group cleanup (Unix `Setpgid` + Windows `CREATE_NEW_PROCESS_GROUP` / `taskkill`).
- **MCP Integration Helpers**: Spec-compliant `NewHTTPMCPServer` and mandatory `NewStdioMCPServer` constructors matching ACP v1 `mcpServers` capability negotiation.

## Installation

```bash
go get github.com/mantth/go-acp
```

## Quick Start

### 1. Drive an ACP Agent (Client)

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/mantth/go-acp/acp"
)

func main() {
	ctx := context.Background()

	client, err := acp.SpawnClient(ctx, acp.SpawnOptions{
		Command: "gemini",
		Args:    []string{"--acp"},
	}, acp.FuncClientHandler{
		SessionUpdate: func(_ context.Context, note acp.SessionNotification) {
			if note.Update.SessionUpdate == acp.SessionUpdateAgentMessageChunk && note.Update.Content != nil {
				fmt.Print(note.Update.Content.Text)
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Shutdown(context.Background())

	initResp, err := client.Initialize(ctx, acp.InitializeRequest{
		ClientInfo: &acp.Implementation{Name: "my-app", Version: "0.1.0"},
	})
	if err != nil {
		log.Fatal(err)
	}

	var mcps []acp.MCPServer
	if initResp.AgentCapabilities.SupportsHTTPMCP() {
		mcps = append(mcps, acp.NewHTTPMCPServer("my-mcp", "http://127.0.0.1:8080/mcp"))
	}

	sess, err := client.NewSession(ctx, acp.NewSessionRequest{
		Cwd:        "/abs/path/to/workspace",
		MCPServers: mcps,
	})
	if err != nil {
		log.Fatal(err)
	}

	resp, err := client.PromptText(ctx, sess.SessionID, "Summarize this repository.")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\nDone (stopReason=%s)\n", resp.StopReason)
}
```

### 2. Build an ACP Agent (Server)

```go
type myAgent struct{}

func (myAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersion,
		AgentInfo:       &acp.Implementation{Name: "my-go-agent", Version: "0.1.0"},
	}, nil
}

func (myAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionID: "session-1"}, nil
}

func (myAgent) Prompt(_ context.Context, peer *acp.AgentPeer, req acp.PromptRequest) (acp.PromptResponse, error) {
	_ = peer.SendUpdate(req.SessionID, acp.AgentMessageUpdate("Hello from Go ACP Agent!"))
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (myAgent) Cancel(_ context.Context, _ acp.CancelNotification) {}

func main() {
	_ = acp.ServeStdio(context.Background(), myAgent{})
}
```

## Running Examples & Tests

```bash
# Run unit & protocol tests
go test -v -race ./...

# Run end-to-end client -> echo-agent example
go run ./examples/simple-client
```

## License

[MIT](./LICENSE)
