// Command dp-play-mcp is a Model Context Protocol (MCP) stdio server that lets
// AI agents play Dark Pawns as ordinary mortal characters over standard telnet
// and GMCP via pkg/mudclient.
//
// All logs write to stderr so stdout remains a clean JSON-RPC stream.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/zax0rz/darkpawns/pkg/mudclient"
)

const serverVersion = "0.1.0"

func main() {
	if err := run(); err != nil {
		slog.Error("dp-play-mcp failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	recordDir := flag.String("record-dir", os.Getenv("DP_MCP_RECORD_DIR"), "directory for JSONL trajectory recording (empty disables)")
	recordPrivate := flag.Bool("record-private-comms", false, "include tell/group/clan comms in trajectory recordings")
	modeFlag := flag.String("mode", string(mudclient.ModeNative), "trajectory mode tag: native or benchmark")
	flag.Parse()

	// Never write logs to stdout under MCP stdio transport.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	profiles, err := mudclient.LoadProfilesFromEnv()
	if err != nil {
		return fmt.Errorf("load MCP profiles: %w", err)
	}

	mode := mudclient.ModeNative
	if strings.EqualFold(*modeFlag, string(mudclient.ModeBenchmark)) {
		mode = mudclient.ModeBenchmark
	}

	mgr := mudclient.NewManager(mudclient.ManagerConfig{
		Profiles:            profiles,
		RecordDir:           *recordDir,
		IncludePrivateComms: *recordPrivate,
		Mode:                mode,
	})
	defer mgr.CloseAll()

	server := newMCPServer(mgr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

type connectArgs struct {
	Profile   string `json:"profile,omitempty" jsonschema:"configured character profile alias from DP_MCP_PROFILES (credentials stay outside model arguments)"`
	SessionID string `json:"session_id,omitempty" jsonschema:"session identifier for multiplay (defaults to profile name or 'default')"`
	Host      string `json:"host,omitempty" jsonschema:"override server host (defaults to profile host or darkpawns.org)"`
	Port      int    `json:"port,omitempty" jsonschema:"override server port (7777 plaintext, 7778 TLS)"`
	TLS       *bool  `json:"tls,omitempty" jsonschema:"use TLS telnet"`
}

type observeArgs struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"session identifier (defaults to 'default')"`
	AfterSeq  uint64 `json:"after_seq,omitempty" jsonschema:"return only events with seq greater than this value"`
}

type sendCommandArgs struct {
	Command   string `json:"command" jsonschema:"ordinary mortal game command to execute (e.g. 'look', 'n', 'kill 2.guard')"`
	SessionID string `json:"session_id,omitempty" jsonschema:"session identifier (defaults to 'default')"`
	AfterSeq  uint64 `json:"after_seq,omitempty" jsonschema:"return events since this seq (defaults to immediately before sending)"`
	WaitMS    int    `json:"wait_ms,omitempty" jsonschema:"max milliseconds to wait for the EOR prompt (default 600, max 5000)"`
}

type waitArgs struct {
	Seconds   float64 `json:"seconds,omitempty" jsonschema:"seconds to wait for async events (default 2, max 15)"`
	SessionID string  `json:"session_id,omitempty" jsonschema:"session identifier (defaults to 'default')"`
	AfterSeq  uint64  `json:"after_seq,omitempty" jsonschema:"return events since this seq"`
}

type disconnectArgs struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"session identifier (defaults to 'default')"`
	Quit      *bool  `json:"quit,omitempty" jsonschema:"send 'quit' before closing the socket (default true)"`
}

type disconnectResult struct {
	SessionID string `json:"session_id"`
	Closed    bool   `json:"closed"`
}

func newMCPServer(mgr *mudclient.Manager) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "darkpawns-play",
		Version: serverVersion,
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "connect",
		Description: "Open a persistent ordinary mortal session to Dark Pawns over telnet+GMCP+EOR. Uses configured profile credentials so passwords never appear in tool arguments.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args connectArgs) (*mcp.CallToolResult, mudclient.ObserveResult, error) {
		client, err := mgr.Connect(ctx, mudclient.ConnectRequest{
			SessionID: args.SessionID,
			Profile:   args.Profile,
			Host:      args.Host,
			Port:      args.Port,
			TLS:       args.TLS,
		})
		if err != nil {
			return nil, mudclient.ObserveResult{}, err
		}
		obs := client.Observe(0)
		return nil, obs, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "observe",
		Description: "Retrieve current freshness-annotated GMCP state and unseen events since after_seq without sending any command.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, args observeArgs) (*mcp.CallToolResult, mudclient.ObserveResult, error) {
		client, err := mgr.Get(args.SessionID)
		if err != nil {
			return nil, mudclient.ObserveResult{}, err
		}
		return nil, client.Observe(args.AfterSeq), nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "send_command",
		Description: "Execute one ordinary mortal game command, wait for the EOR prompt boundary (never auto-retrying), and return rendered text, events since after_seq, and updated freshness-annotated state.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args sendCommandArgs) (*mcp.CallToolResult, mudclient.CommandResult, error) {
		client, err := mgr.Get(args.SessionID)
		if err != nil {
			return nil, mudclient.CommandResult{}, err
		}
		waitMS := args.WaitMS
		if waitMS <= 0 {
			waitMS = 600
		}
		if waitMS > 5000 {
			waitMS = 5000
		}
		res, err := client.SendCommand(ctx, args.Command, args.AfterSeq, time.Duration(waitMS)*time.Millisecond)
		if err != nil {
			return nil, mudclient.CommandResult{}, err
		}
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "wait",
		Description: "Wait a bounded duration (default 2s, max 15s) to collect asynchronous game events such as combat rounds, regeneration ticks, or room arrivals.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args waitArgs) (*mcp.CallToolResult, mudclient.ObserveResult, error) {
		client, err := mgr.Get(args.SessionID)
		if err != nil {
			return nil, mudclient.ObserveResult{}, err
		}
		secs := args.Seconds
		if secs <= 0 {
			secs = 2
		}
		if secs > 15 {
			secs = 15
		}
		obs := client.Wait(ctx, time.Duration(secs*float64(time.Second)), args.AfterSeq)
		return nil, obs, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "disconnect",
		Description: "Close an active Dark Pawns session cleanly.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args disconnectArgs) (*mcp.CallToolResult, disconnectResult, error) {
		sendQuit := true
		if args.Quit != nil {
			sendQuit = *args.Quit
		}
		id := args.SessionID
		if strings.TrimSpace(id) == "" {
			id = "default"
		}
		if err := mgr.Disconnect(ctx, id, sendQuit); err != nil {
			return nil, disconnectResult{}, err
		}
		return nil, disconnectResult{SessionID: id, Closed: true}, nil
	})

	registerResources(server, mgr)
	registerPrompts(server)
	return server
}

func registerResources(server *mcp.Server, mgr *mudclient.Manager) {
	templates := []struct {
		uri  string
		name string
		desc string
		kind string
	}{
		{"mud://sessions/{id}/character", "character", "Freshness-annotated character vitals, status, progression, skills, affects, and combat target", "character"},
		{"mud://sessions/{id}/room", "room", "Current Room.Info and Room.Entities (marked unknown/stale in darkness or blindness), plus the door states the game has told this player about", "room"},
		{"mud://sessions/{id}/inventory", "inventory", "Worn equipment and carried inventory", "inventory"},
		{"mud://sessions/{id}/party", "party", "Grouped party members and vitals", "party"},
		{"mud://sessions/{id}/transcript", "transcript", "Recent rendered text transcript", "transcript"},
	}

	for _, tmpl := range templates {
		kind := tmpl.kind
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: tmpl.uri,
			Name:        tmpl.name,
			Description: tmpl.desc,
			MIMEType:    "application/json",
		}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			sessionID, err := extractSessionID(req.Params.URI)
			if err != nil {
				return nil, err
			}
			client, err := mgr.Get(sessionID)
			if err != nil {
				return nil, err
			}
			if kind == "transcript" {
				return &mcp.ReadResourceResult{
					Contents: []*mcp.ResourceContents{{
						URI:      req.Params.URI,
						MIMEType: "text/plain",
						Text:     client.RecentTranscript(60),
					}},
				}, nil
			}
			st := client.State()
			var payload any
			switch kind {
			case "character":
				payload = map[string]any{
					"vitals":      st.Vitals,
					"status":      st.Status,
					"progression": st.Progression,
					"skills":      st.Skills,
					"affects":     st.Affects,
					"combat":      st.Combat,
					"world_time":  st.WorldTime,
				}
			case "room":
				payload = map[string]any{
					"room":     st.Room,
					"entities": st.Entities,
					"doors":    st.Doors,
				}
			case "inventory":
				payload = map[string]any{
					"equipment": st.Equipment,
					"inventory": st.Inventory,
				}
			case "party":
				payload = st.Group
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      req.Params.URI,
					MIMEType: "application/json",
					Text:     string(raw),
				}},
			}, nil
		})
	}
}

func registerPrompts(server *mcp.Server) {
	server.AddPrompt(&mcp.Prompt{
		Name:        "play_dark_pawns",
		Description: "Concise mortal gameplay primer for playing Dark Pawns over MCP.",
	}, func(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "Mortal gameplay primer for Dark Pawns MUD",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{Text: strings.TrimSpace(`
You are playing Dark Pawns, a classic CircleMUD 3.0 dark-fantasy MUD, through an ordinary mortal client.
- Move with n, e, s, w, u, d. Check exits and visible occupants via state.room and state.entities (if known=false, you are in darkness or blind — do not assume previous room contents!).
- state.skills lists the skills the practice command shows you (words only); state.doors holds the door states the game has told you about in the current room, keyed by direction (unknown otherwise).
- Target duplicate mobs or items with numbered keywords from state.entities (e.g. "kill 2.guard", "get 2.bread").
- Track your seq cursor and pass after_seq to observe/send_command/wait so you never miss asynchronous combat or tells.
- Manage hunger, thirst, hit points, mana, and movement deliberately (rest/sleep to regenerate; eat or drink only when needed).
- Use "help <topic>" in-game to learn commands, spells, and mechanics.
`)},
			}},
		}, nil
	})
}

func extractSessionID(uri string) (string, error) {
	const prefix = "mud://sessions/"
	if !strings.HasPrefix(uri, prefix) {
		return "", fmt.Errorf("invalid session resource URI: %q", uri)
	}
	rest := strings.TrimPrefix(uri, prefix)
	id, _, ok := strings.Cut(rest, "/")
	if !ok || id == "" {
		return "", fmt.Errorf("missing session id in URI: %q", uri)
	}
	return id, nil
}
