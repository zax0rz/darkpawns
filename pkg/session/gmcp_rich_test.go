package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

func findGMCP(entries []queued, pkg string) (string, bool) {
	for _, e := range entries {
		if e.kind == MsgGMCP && e.pkg == pkg {
			return e.payload, true
		}
	}
	return "", false
}

func TestGMCPExternalDiscord(t *testing.T) {
	t.Cleanup(func() { SetGMCPDiscord(GMCPDiscordConfig{}) })

	// Unconfigured: emits nothing on connect or Hello/Get.
	s := newGMCPSession(t)
	s.EnableGMCP()
	got := drainQueued(t, s)
	if _, ok := findGMCP(got, "External.Discord.Info"); ok {
		t.Fatal("External.Discord.Info sent when unconfigured")
	}
	if _, ok := findGMCP(got, "External.Discord.Status"); ok {
		t.Fatal("External.Discord.Status sent when unconfigured")
	}
	s.HandleGMCP("External.Discord.Hello", "{}")
	s.HandleGMCP("External.Discord.Get", "")
	if got := drainQueued(t, s); len(got) != 0 {
		t.Fatalf("unconfigured Hello/Get sent %+v", got)
	}

	// Configured: emits Info and Status with defaults and pinned starttime.
	SetGMCPDiscord(GMCPDiscordConfig{
		ApplicationID: "123456789012345678",
		InviteURL:     "https://darkpawns.org/discord/",
	})
	s = newGMCPSession(t)
	s.EnableGMCP()
	got = drainQueued(t, s)

	infoRaw, ok := findGMCP(got, "External.Discord.Info")
	if !ok {
		t.Fatalf("missing External.Discord.Info in %+v", got)
	}
	var info gmcpDiscordInfo
	if err := json.Unmarshal([]byte(infoRaw), &info); err != nil {
		t.Fatalf("decode Discord.Info: %v", err)
	}
	if info.ApplicationID != "123456789012345678" || info.InviteURL != "https://darkpawns.org/discord/" {
		t.Fatalf("Discord.Info = %+v", info)
	}

	statusRaw, ok := findGMCP(got, "External.Discord.Status")
	if !ok {
		t.Fatalf("missing External.Discord.Status in %+v", got)
	}
	if strings.Contains(statusRaw, `"details"`) || strings.Contains(statusRaw, `"state"`) {
		t.Fatalf("Discord.Status must not emit per-character details/state: %s", statusRaw)
	}
	var status gmcpDiscordStatus
	if err := json.Unmarshal([]byte(statusRaw), &status); err != nil {
		t.Fatalf("decode Discord.Status: %v", err)
	}
	if status.Game != "Dark Pawns MUD" || status.StartTime == 0 || len(status.SmallImage) != 1 || status.SmallImage[0] != "darkpawns" || status.SmallImageText != "Dark Pawns MUD" {
		t.Fatalf("Discord.Status = %+v", status)
	}

	// External.Discord.Hello replies with Info + Status; Get replies with Status with same StartTime.
	s.HandleGMCP("External.Discord.Hello", "{}")
	helloGot := drainQueued(t, s)
	if _, ok := findGMCP(helloGot, "External.Discord.Info"); !ok {
		t.Fatalf("Hello did not reply with Discord.Info: %+v", helloGot)
	}
	statusRaw2, ok := findGMCP(helloGot, "External.Discord.Status")
	if !ok {
		t.Fatalf("Hello did not reply with Discord.Status: %+v", helloGot)
	}
	var status2 gmcpDiscordStatus
	if err := json.Unmarshal([]byte(statusRaw2), &status2); err != nil {
		t.Fatalf("decode Discord.Status 2: %v", err)
	}
	if status2.StartTime != status.StartTime {
		t.Fatalf("starttime drifted from %d to %d", status.StartTime, status2.StartTime)
	}

	s.HandleGMCP("External.Discord.Get", "")
	getGot := drainQueued(t, s)
	if len(getGot) != 1 || getGot[0].pkg != "External.Discord.Status" {
		t.Fatalf("Get reply = %+v, want single External.Discord.Status", getGot)
	}
}

func TestGMCPAffectsFiltersInternalBitsAndHidesDuration(t *testing.T) {
	s := newGMCPSession(t)
	s.player.MasterAffects = []*engine.MasterAffect{
		{Type: 1, Duration: 12, Bitvector: 0},       // armor (visible)
		{Type: 36, Duration: 5, Bitvector: 1 << 18}, // AFF_SNEAK (hidden in do_score)
	}
	s.EnableGMCP()
	got := drainQueued(t, s)
	raw, ok := findGMCP(got, "Char.Affects")
	if !ok {
		t.Fatalf("missing Char.Affects in %+v", got)
	}
	if strings.Contains(raw, "duration") || strings.Contains(raw, "12") {
		t.Fatalf("Char.Affects leaked duration (R4): %s", raw)
	}
	var aff gmcpCharAffects
	if err := json.Unmarshal([]byte(raw), &aff); err != nil {
		t.Fatalf("decode Char.Affects: %v", err)
	}
	if len(aff.Affects) != 1 || aff.Affects[0] != "holy ward" {
		t.Fatalf("Char.Affects = %+v, want [holy ward]", aff.Affects)
	}
}

func TestGMCPItemsGroupAndIndoorWeather(t *testing.T) {
	lit := []string{"0", "0", "0", "0"}
	indoors := []string{"8", "0", "0", "0"} // ROOM_INDOORS (bit 3)
	w, err := game.NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Square", Zone: 1, Sector: 1, Flags: lit},
			{VNum: 1002, Name: "Inn", Zone: 1, Sector: 0, Flags: indoors},
		},
		Objs: []parser.Obj{
			{VNum: 3138, Keywords: "waterskin skin", ShortDesc: "a waterskin"},
			{VNum: 3020, Keywords: "sword short", ShortDesc: "a short sword", WearFlags: [4]int{8192, 0, 0, 0}},
		},
		Mobs: []parser.Mob{
			{VNum: 3010, Keywords: "cityguard guard", ShortDesc: "a cityguard", Level: 10},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)

	m := newTestManager(t, w, nil)
	leader := makeTestSession(t, m, "Zax", 1001, true)
	follower := makeTestSession(t, m, "Ally", 1002, true)
	w.AddPlayer(leader.player)
	w.AddPlayer(follower.player)
	leader.player.SetInGroup(true)
	follower.player.SetFollowing("Zax")
	follower.player.SetInGroup(true)

	// Give leader an inventory item and spawn a mob in room 1001.
	waterskin := w.CreateObject(3138, 1001)
	if waterskin == nil {
		t.Fatal("CreateObject(3138) returned nil")
	}
	if err := w.PlaceObjectInPlayerInventory(waterskin, leader.player); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SpawnMob(3010, 1001); err != nil {
		t.Fatal(err)
	}

	leader.EnableGMCP()
	got := drainQueued(t, leader)

	// Char.Items.Inv contains the waterskin.
	invRaw, ok := findGMCP(got, "Char.Items.Inv")
	if !ok || !strings.Contains(invRaw, `"name":"a waterskin"`) || !strings.Contains(invRaw, `"vnum":3138`) {
		t.Fatalf("Char.Items.Inv = %s (ok=%v)", invRaw, ok)
	}

	// Group.Info lists leader (same_room=true) and follower (same_room=false).
	grpRaw, ok := findGMCP(got, "Group.Info")
	if !ok {
		t.Fatalf("missing Group.Info in %+v", got)
	}
	var grp gmcpGroupInfo
	if err := json.Unmarshal([]byte(grpRaw), &grp); err != nil {
		t.Fatalf("decode Group.Info: %v", err)
	}
	if !grp.Grouped || grp.Leader != "Zax" || len(grp.Members) != 2 {
		t.Fatalf("Group.Info = %+v", grp)
	}
	if !grp.Members[0].Leader || !grp.Members[0].SameRoom || grp.Members[1].Leader || grp.Members[1].SameRoom {
		t.Fatalf("Group.Info members = %+v", grp.Members)
	}

	// World.Time includes sky outdoors (1001) and omits sky indoors (1002, R4).
	wtOutdoor, ok := findGMCP(got, "World.Time")
	if !ok || !strings.Contains(wtOutdoor, `"sky":`) {
		t.Fatalf("outdoor World.Time should include sky: %s", wtOutdoor)
	}
	follower.EnableGMCP()
	fGot := drainQueued(t, follower)
	wtIndoor, ok := findGMCP(fGot, "World.Time")
	if !ok || strings.Contains(wtIndoor, `"sky":`) {
		t.Fatalf("indoor World.Time must omit sky (R4): %s", wtIndoor)
	}

	// Room.Entities lists the visible cityguard in room 1001.
	leader.gmcpRoomInfoForPlayer(1001, leader.player)
	rGot := drainQueued(t, leader)
	entRaw, ok := findGMCP(rGot, "Room.Entities")
	if !ok {
		t.Fatalf("missing Room.Entities in %+v", rGot)
	}
	var ent gmcpRoomEntities
	if err := json.Unmarshal([]byte(entRaw), &ent); err != nil {
		t.Fatalf("decode Room.Entities: %v", err)
	}
	if ent.Num != 1001 || len(ent.Mobs) != 1 || ent.Mobs[0].Name != "a cityguard" || ent.Mobs[0].Target != "cityguard" {
		t.Fatalf("Room.Entities = %+v", ent)
	}
}
