package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mantth/go-acp/acp"
)

func main() {
	cmdFlag := flag.String("cmd", "go", "ACP agent executable to spawn")
	argsFlag := flag.String("args", "run ./examples/echo-agent", "Space-separated arguments for the ACP agent")
	promptFlag := flag.String("prompt", "Hello from go-acp!", "Prompt text to send")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cwd, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	absCwd, _ := filepath.Abs(cwd)

	handler := acp.FuncClientHandler{
		SessionUpdate: func(_ context.Context, note acp.SessionNotification) {
			u := note.Update
			switch u.SessionUpdate {
			case acp.SessionUpdateAgentThoughtChunk:
				if u.Content != nil {
					fmt.Printf("[thought] %s\n", u.Content.Text)
				}
			case acp.SessionUpdateAgentMessageChunk:
				if u.Content != nil {
					fmt.Printf("[agent] %s\n", u.Content.Text)
				}
			case acp.SessionUpdateToolCall, acp.SessionUpdateToolCallUpdate:
				fmt.Printf("[tool] %s (%s)\n", u.Title, u.Status)
			}
		},
	}

	spawned, err := acp.SpawnClient(ctx, acp.SpawnOptions{
		Command: *cmdFlag,
		Args:    strings.Fields(*argsFlag),
		Dir:     absCwd,
		OnStderr: func(line string) {
			fmt.Fprintf(os.Stderr, "[agent stderr] %s\n", line)
		},
	}, handler)
	if err != nil {
		log.Fatalf("spawn failed: %v", err)
	}
	defer spawned.Shutdown(context.Background())

	initResp, err := spawned.Initialize(ctx, acp.InitializeRequest{
		ClientInfo: &acp.Implementation{Name: "go-acp-example-client", Version: "0.1.0"},
	})
	if err != nil {
		log.Fatalf("initialize failed: %v", err)
	}
	fmt.Printf("Connected (protocol v%d)\n", initResp.ProtocolVersion)

	sessResp, err := spawned.NewSession(ctx, acp.NewSessionRequest{
		Cwd:        absCwd,
		MCPServers: []acp.MCPServer{},
	})
	if err != nil {
		log.Fatalf("session/new failed: %v", err)
	}

	promptResp, err := spawned.PromptText(ctx, sessResp.SessionID, *promptFlag)
	if err != nil {
		log.Fatalf("session/prompt failed: %v", err)
	}
	fmt.Printf("Done (stopReason=%s)\n", promptResp.StopReason)
}
