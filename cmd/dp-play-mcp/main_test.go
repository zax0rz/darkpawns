package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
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

func TestMCPOutputSchemaAndJSONPreservesObservedEmptyCollections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	observedEmptyState := mudclient.StateSnapshot{
		Connected: true,
		GMCP:      true,
		EOR:       true,
		Inventory: mudclient.Tracked[[]mudclient.ItemEntry]{
			Known: true,
			Fresh: true,
			Seq:   11,
			Value: []mudclient.ItemEntry{},
		},
		Equipment: mudclient.Tracked[map[string]mudclient.ItemEntry]{
			Known: true,
			Fresh: false, // stale known-empty
			Seq:   12,
			Value: map[string]mudclient.ItemEntry{},
		},
		Affects: mudclient.Tracked[mudclient.Affects]{
			Known: true,
			Fresh: true,
			Seq:   13,
			Value: mudclient.Affects{Affects: []string{}},
		},
		Room: mudclient.Tracked[mudclient.RoomInfo]{
			Known: true,
			Fresh: false,
			Seq:   14,
			Value: mudclient.RoomInfo{Num: 3001, Name: "Cell", Area: "Jail", Environment: "Inside", Exits: map[string]int{}},
		},
		Entities: mudclient.Tracked[mudclient.RoomEntities]{
			Known: true,
			Fresh: true,
			Seq:   15,
			Value: mudclient.RoomEntities{Num: 3001, Players: []mudclient.RoomPlayer{}, Mobs: []mudclient.RoomMob{}, Items: []mudclient.RoomItem{}},
		},
		Group: mudclient.Tracked[mudclient.GroupInfo]{
			Known: true,
			Fresh: true,
			Seq:   16,
			Value: mudclient.GroupInfo{Grouped: false, Members: []mudclient.GroupMember{}},
		},
	}

	nilKnownState := mudclient.StateSnapshot{
		Connected: true,
		Inventory: mudclient.Tracked[[]mudclient.ItemEntry]{Known: true, Fresh: true, Seq: 21, Value: nil},
		Equipment: mudclient.Tracked[map[string]mudclient.ItemEntry]{Known: true, Fresh: true, Seq: 22, Value: nil},
	}

	s := mcp.NewServer(&mcp.Implementation{Name: "schema-empty-test", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "observe"}, func(context.Context, *mcp.CallToolRequest, observeArgs) (*mcp.CallToolResult, mudclient.ObserveResult, error) {
		return nil, mudclient.ObserveResult{
			SessionID: "default",
			Seq:       16,
			State:     observedEmptyState,
		}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "send_command"}, func(context.Context, *mcp.CallToolRequest, sendCommandArgs) (*mcp.CallToolResult, mudclient.CommandResult, error) {
		return nil, mudclient.CommandResult{
			SessionID: "default",
			Command:   "inv",
			Seq:       22,
			State:     nilKnownState,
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
		t.Fatalf("observe with observed-empty collections failed schema validation: %v", err)
	}
	if obsRes.IsError {
		t.Fatalf("observe returned tool error: %+v", obsRes)
	}
	obsPayload := mustDecodeStructuredState(t, obsRes)

	invBucket := obsPayload["inventory"].(map[string]any)
	if invBucket["known"] != true || invBucket["fresh"] != true {
		t.Fatalf("inventory metadata = %#v", invBucket)
	}
	invVal, ok := invBucket["value"].([]any)
	if !ok || len(invVal) != 0 {
		t.Fatalf("inventory value = %#v, want empty JSON array []", invBucket)
	}

	eqBucket := obsPayload["equipment"].(map[string]any)
	if eqBucket["known"] != true || eqBucket["fresh"] != false {
		t.Fatalf("equipment metadata = %#v", eqBucket)
	}
	eqVal, ok := eqBucket["value"].(map[string]any)
	if !ok || len(eqVal) != 0 {
		t.Fatalf("equipment value = %#v, want empty JSON object {}", eqBucket)
	}

	// Unknown bucket (vitals) must omit value.
	vitalsBucket := obsPayload["vitals"].(map[string]any)
	if vitalsBucket["known"] != false {
		t.Fatalf("vitals metadata = %#v", vitalsBucket)
	}
	if _, hasVal := vitalsBucket["value"]; hasVal {
		t.Fatalf("unknown vitals should omit value: %#v", vitalsBucket)
	}

	// Known nil inventory/equipment must validate against MCP schema AND omit value (not null, not invented []/{}).
	cmdRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "send_command",
		Arguments: map[string]any{"command": "inv"},
	})
	if err != nil {
		t.Fatalf("send_command with known-nil collections failed schema validation: %v", err)
	}
	if cmdRes.IsError {
		t.Fatalf("send_command returned tool error: %+v", cmdRes)
	}
	cmdPayload := mustDecodeStructuredState(t, cmdRes)
	for _, key := range []string{"inventory", "equipment"} {
		bucket := cmdPayload[key].(map[string]any)
		if bucket["known"] != true {
			t.Fatalf("%s metadata = %#v", key, bucket)
		}
		if _, hasVal := bucket["value"]; hasVal {
			t.Fatalf("known-nil %s must omit value instead of inventing empty/null: %#v", key, bucket)
		}
	}
}

func TestMCPResourcesPreserveObservedEmptyAndUnknownCollections(t *testing.T) {
	host, port := startEmptyInventoryFakeMUD(t)
	mgr := mudclient.NewManager(mudclient.ManagerConfig{
		Profiles: map[string]mudclient.Profile{
			"default": {Host: host, Port: port, Username: "Pippin", Password: "pw"},
		},
	})
	defer mgr.CloseAll()

	server := newMCPServer(mgr)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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

	connRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "connect",
		Arguments: map[string]any{"profile": "default"},
	})
	if err != nil {
		t.Fatalf("connect tool failed: %v", err)
	}
	if connRes.IsError {
		t.Fatalf("connect tool returned error: %+v", connRes)
	}

	connState := mustDecodeStructuredState(t, connRes)
	if invVal, ok := connState["inventory"].(map[string]any)["value"].([]any); !ok || len(invVal) != 0 {
		t.Fatalf("connect tool inventory lost empty array: %#v", connState["inventory"])
	}
	if eqVal, ok := connState["equipment"].(map[string]any)["value"].(map[string]any); !ok || len(eqVal) != 0 {
		t.Fatalf("connect tool equipment lost empty object: %#v", connState["equipment"])
	}

	readResource := func(name string, dest any) string {
		t.Helper()
		res, err := clientSession.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mud://sessions/default/" + name})
		if err != nil {
			t.Fatalf("ReadResource(%s): %v", name, err)
		}
		if len(res.Contents) != 1 {
			t.Fatalf("ReadResource(%s) contents=%d", name, len(res.Contents))
		}
		body := res.Contents[0].Text
		if err := json.Unmarshal([]byte(body), dest); err != nil {
			t.Fatalf("decode %s resource: %v", name, err)
		}
		return body
	}

	// Check mud://sessions/default/inventory resource directly.
	var invResource map[string]map[string]any
	invText := readResource("inventory", &invResource)
	if invVal, ok := invResource["inventory"]["value"].([]any); !ok || len(invVal) != 0 {
		t.Fatalf("inventory resource lost observed-empty array: %s", invText)
	}
	if eqVal, ok := invResource["equipment"]["value"].(map[string]any); !ok || len(eqVal) != 0 {
		t.Fatalf("equipment resource lost observed-empty object: %s", invText)
	}

	// Check mud://sessions/default/character resource (known empty affects, unknown world_time).
	var charResource map[string]map[string]any
	charText := readResource("character", &charResource)
	affectsVal := charResource["affects"]["value"].(map[string]any)
	if list, ok := affectsVal["affects"].([]any); !ok || len(list) != 0 {
		t.Fatalf("character resource lost empty affects: %s", charText)
	}
	if _, hasVal := charResource["world_time"]["value"]; hasVal {
		t.Fatalf("unknown world_time in character resource should omit value: %s", charText)
	}

	// Check mud://sessions/default/party resource.
	var partyResource map[string]any
	partyText := readResource("party", &partyResource)
	partyVal := partyResource["value"].(map[string]any)
	if members, ok := partyVal["members"].([]any); !ok || len(members) != 0 {
		t.Fatalf("party resource lost empty members: %s", partyText)
	}

	// Check mud://sessions/default/room resource while lit with empty exits and entities.
	var litRoomResource map[string]map[string]any
	litRoomText := readResource("room", &litRoomResource)
	exitsVal, ok := litRoomResource["room"]["value"].(map[string]any)["exits"].(map[string]any)
	if !ok || len(exitsVal) != 0 {
		t.Fatalf("lit room resource lost empty exits: %s", litRoomText)
	}
	entVal := litRoomResource["entities"]["value"].(map[string]any)
	for _, field := range []string{"players", "mobs", "items"} {
		if arr, ok := entVal[field].([]any); !ok || len(arr) != 0 {
			t.Fatalf("lit room entities.%s lost empty array: %s", field, litRoomText)
		}
	}

	// Move into darkness and verify mud://sessions/default/room omits value for unknown room/entities.
	darkCmd, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "send_command",
		Arguments: map[string]any{"command": "n"},
	})
	if err != nil || darkCmd.IsError {
		t.Fatalf("send_command(n) err=%v res=%+v", err, darkCmd)
	}
	var roomResource map[string]map[string]any
	roomText := readResource("room", &roomResource)
	for _, k := range []string{"room", "entities"} {
		if roomResource[k]["known"] != false || roomResource[k]["fresh"] != false {
			t.Fatalf("dark %s resource = %#v", k, roomResource[k])
		}
		if _, hasVal := roomResource[k]["value"]; hasVal {
			t.Fatalf("dark %s resource must omit value: %s", k, roomText)
		}
	}
}

func mustDecodeStructuredState(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal structured content %s: %v", raw, err)
	}
	state, ok := obj["state"].(map[string]any)
	if !ok {
		t.Fatalf("missing state object in %s", raw)
	}
	// Verify TextContent fallback carries identical JSON structure.
	if len(res.Content) == 0 {
		t.Fatalf("expected TextContent fallback in MCP tool result")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected *mcp.TextContent, got %T", res.Content[0])
	}
	var textObj map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &textObj); err != nil {
		t.Fatalf("unmarshal text content %q: %v", tc.Text, err)
	}
	textRaw, err := json.Marshal(textObj)
	if err != nil {
		t.Fatalf("remarshal text content: %v", err)
	}
	structRaw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("remarshal structured content: %v", err)
	}
	if !bytes.Equal(textRaw, structRaw) {
		t.Fatalf("text content JSON differs from structured content:\ntext:   %s\nstruct: %s", textRaw, structRaw)
	}
	return state
}

func startEmptyInventoryFakeMUD(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveEmptyInventoryFakeConn(conn)
		}
	}()

	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func serveEmptyInventoryFakeConn(conn net.Conn) {
	defer conn.Close()
	const (
		iac     byte = 255
		will    byte = 251
		sb      byte = 250
		se      byte = 240
		eor     byte = 239
		optEOR  byte = 25
		optGMCP byte = 201
	)
	gmcpFrame := func(pkg, payload string) []byte {
		var out []byte
		out = append(out, iac, sb, optGMCP)
		out = append(out, pkg...)
		out = append(out, ' ')
		out = append(out, payload...)
		out = append(out, iac, se)
		return out
	}

	_, _ = conn.Write([]byte{iac, will, optGMCP, iac, will, optEOR})
	_, _ = conn.Write([]byte("By what name do you wish to be known? "))

	reader := bufio.NewReader(conn)
	readLine := func() (string, error) {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		var clean strings.Builder
		for i := 0; i < len(line); i++ {
			b := line[i]
			if b == iac && i+1 < len(line) {
				if line[i+1] == sb {
					for i < len(line)-1 && (line[i] != iac || line[i+1] != se) {
						i++
					}
					i++
					continue
				}
				i += 2
				continue
			}
			if b != '\r' && b != '\n' {
				clean.WriteByte(b)
			}
		}
		return strings.TrimSpace(clean.String()), nil
	}

	if _, err := readLine(); err != nil {
		return
	}
	_, _ = conn.Write([]byte("Password: "))
	if _, err := readLine(); err != nil {
		return
	}
	_, _ = conn.Write([]byte("PRESS RETURN: "))
	if _, err := readLine(); err != nil {
		return
	}
	_, _ = conn.Write([]byte("1) Enter the game.\r\nMake your choice: "))
	if _, err := readLine(); err != nil {
		return
	}

	_, _ = conn.Write(gmcpFrame("Char.Vitals", `{"hp":20,"maxhp":20,"mp":10,"maxmp":10,"mv":50,"maxmv":50}`))
	_, _ = conn.Write(gmcpFrame("Char.Items.Inv", `[]`))
	_, _ = conn.Write(gmcpFrame("Char.Items.Eq", `{}`))
	_, _ = conn.Write(gmcpFrame("Char.Affects", `{"affects":[]}`))
	_, _ = conn.Write(gmcpFrame("Room.Info", `{"num":3001,"name":"Cell","area":"Jail","environment":"Inside","exits":{}}`))
	_, _ = conn.Write(gmcpFrame("Room.Entities", `{"num":3001,"players":[],"mobs":[],"items":[]}`))
	_, _ = conn.Write(gmcpFrame("Group.Info", `{"grouped":false,"members":[]}`))
	_, _ = conn.Write([]byte("Cell\r\n<20hp 10m 50mv> "))
	_, _ = conn.Write([]byte{iac, eor})

	for {
		cmd, err := readLine()
		if err != nil {
			return
		}
		switch cmd {
		case "n":
			_, _ = conn.Write([]byte("Darkness\r\n\r\nIt is too dark here to see much of anything...\r\n<20hp 10m 49mv> "))
			_, _ = conn.Write([]byte{iac, eor})
		case "quit":
			_, _ = conn.Write([]byte("Goodbye!\r\n"))
			return
		default:
			_, _ = conn.Write([]byte("Ok.\r\n<20hp 10m 49mv> "))
			_, _ = conn.Write([]byte{iac, eor})
		}
	}
}
