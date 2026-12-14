package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/zax0rz/darkpawns/pkg/mudclient"
)

func TestMCPServerListsToolsAndPrompt(t *testing.T) {
	mgr := mudclient.NewManager(mudclient.ManagerConfig{})
	defer mgr.CloseAll()

	server := newMCPServer(mgr)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer clientSession.Close()

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	gotNames := map[string]bool{}
	for _, tool := range tools.Tools {
		gotNames[tool.Name] = true
		// Verify no password field is exposed in any tool schema.
		schemaBytes, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(strings.ToLower(string(schemaBytes)), "password") {
			t.Fatalf("tool %q exposes password in schema: %s", tool.Name, schemaBytes)
		}
	}
	for _, want := range []string{"connect", "observe", "send_command", "wait", "disconnect"} {
		if !gotNames[want] {
			t.Fatalf("missing tool %q in %+v", want, gotNames)
		}
	}

	prompt, err := clientSession.GetPrompt(ctx, &mcp.GetPromptParams{Name: "play_dark_pawns"})
	if err != nil || len(prompt.Messages) == 0 {
		t.Fatalf("GetPrompt(play_dark_pawns) err=%v msgs=%d", err, len(prompt.Messages))
	}
}

func TestMCPOutputSchemaAcceptsUnknownAndZeroState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	s := mcp.NewServer(&mcp.Implementation{Name: "schema-test", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "observe"}, func(context.Context, *mcp.CallToolRequest, observeArgs) (*mcp.CallToolResult, mudclient.ObserveResult, error) {
		return nil, mudclient.ObserveResult{
			SessionID: "default",
			State:     mudclient.StateSnapshot{Connected: true},
		}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "send_command"}, func(context.Context, *mcp.CallToolRequest, sendCommandArgs) (*mcp.CallToolResult, mudclient.CommandResult, error) {
		return nil, mudclient.CommandResult{
			SessionID: "default",
			Command:   "look",
			State:     mudclient.StateSnapshot{Connected: true},
		}, nil
	})

	a, b := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, a, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer ss.Close()

	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(ctx, b, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer cs.Close()

	obsRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "observe", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("observe with zero/unknown state failed schema validation: %v", err)
	}
	if obsRes.IsError {
		t.Fatalf("observe with zero/unknown state returned tool error: %+v", obsRes)
	}

	cmdRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "send_command",
		Arguments: map[string]any{"command": "look"},
	})
	if err != nil {
		t.Fatalf("send_command with zero/unknown state failed schema validation: %v", err)
	}
	if cmdRes.IsError {
		t.Fatalf("send_command with zero/unknown state returned tool error: %+v", cmdRes)
	}
}
