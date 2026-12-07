package main

import (
	"context"
	"fmt"
	"log"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mantth/go-acp/acp"
)

type echoAgent struct{}

func (echoAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersion,
		AgentInfo: &acp.Implementation{
			Name:    "go-acp-echo-agent",
			Version: "0.1.0",
		},
		AgentCapabilities: &acp.AgentCapabilities{
			LoadSession: false,
		},
	}, nil
}

func (echoAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionID: "echo-session-1"}, nil
}

func (echoAgent) Prompt(_ context.Context, peer *acp.AgentPeer, req acp.PromptRequest) (acp.PromptResponse, error) {
	_ = peer.SendUpdate(req.SessionID, acp.AgentThoughtUpdate("Reading your message..."))

	var parts []string
	for _, block := range req.Prompt {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	reply := fmt.Sprintf("Echo from go-acp agent: %s", strings.Join(parts, "\n"))
	_ = peer.SendUpdate(req.SessionID, acp.AgentMessageUpdate(reply))

	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (echoAgent) Cancel(_ context.Context, _ acp.CancelNotification) {}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := acp.ServeStdio(ctx, echoAgent{}); err != nil && ctx.Err() == nil {
		log.Fatalf("echo-agent error: %v", err)
	}
}
