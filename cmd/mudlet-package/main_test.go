package main

import (
	"bytes"
	"encoding/xml"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/zax0rz/darkpawns/mudlet"
)

const root = "../../mudlet"

// TestPackageIsCurrent: the committed darkpawns.xml is exactly what the
// sources build, so the file players import cannot drift from src/.
func TestPackageIsCurrent(t *testing.T) {
	built, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(root + "/darkpawns.xml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(built, committed) {
		t.Fatal("mudlet/darkpawns.xml is out of date: run go run ./cmd/mudlet-package")
	}
}

// TestPackageXMLRoundTrips parses the package the way Mudlet's importer
// does and checks every script survives escaping byte for byte.
func TestPackageXMLRoundTrips(t *testing.T) {
	built, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		XMLName xml.Name `xml:"MudletPackage"`
		Scripts []struct {
			Name   string `xml:"name"`
			Script string `xml:"script"`
		} `xml:"ScriptPackage>ScriptGroup>Script"`
		Aliases []struct {
			Regex string `xml:"regex"`
		} `xml:"AliasPackage>Alias"`
	}
	if err := xml.Unmarshal(built, &pkg); err != nil {
		t.Fatalf("package XML does not parse: %v", err)
	}
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkg.Scripts) != len(scripts) {
		t.Fatalf("package has %d scripts, sources have %d", len(pkg.Scripts), len(scripts))
	}
	for i, script := range scripts {
		if pkg.Scripts[i].Name != script.Name || pkg.Scripts[i].Script != script.Source {
			t.Fatalf("script %q did not round-trip through XML", script.Name)
		}
	}
	if len(pkg.Aliases) != 1 {
		t.Fatalf("aliases = %+v", pkg.Aliases)
	}
	// The one alias takes "dp" and everything after it, and nothing else:
	// a word that only starts with "dp" still goes to the game. Any case
	// of "dp" matches (the Lua side lowercases its copy and preserves the
	// argument's case for titles), and the captured argument is unchanged.
	alias := regexp.MustCompile(pkg.Aliases[0].Regex)
	for input, want := range map[string]string{
		"dp": "", "dp map": "map", "dp clear chat": "clear chat", "dp  clear  ": "clear",
		"dp live Boss Raid": "live Boss Raid", "dp live confirm": "live confirm",
		"dp live confirm Boss Raid": "live confirm Boss Raid", "dp clip Big Kill": "clip Big Kill",
		"dp live clips Dragon Run":    "live clips Dragon Run",
		"dp live clips on Dragon Run": "live clips on Dragon Run",
		"dp live clips off Solo Raid": "live clips off Solo Raid",
		"dp live discord Raid":        "live discord Raid",
		"dp live discord on Raid":     "live discord on Raid",
		"dp live discord off Solo":    "live discord off Solo",
		"dp live announce on Raid":    "live announce on Raid",
		"dp panic":                    "panic", "dp stop": "stop",
		"DP": "", "Dp map": "map", "dP share food on": "share food on",
		"DP live Boss Raid": "live Boss Raid", "DP LIVE CLIPS ON Boss Raid": "LIVE CLIPS ON Boss Raid",
		"DP live confirm Boss Raid": "live confirm Boss Raid",
	} {
		match := alias.FindStringSubmatch(input)
		if match == nil || match[1] != want {
			t.Errorf("dp alias on %q = %q, want argument %q", input, match, want)
		}
	}
	for _, input := range []string{"dpx", "d p", "look dp", "DPX", "DP2", "D P", "look DP"} {
		if alias.MatchString(input) {
			t.Errorf("dp alias took %q, which belongs to the game", input)
		}
	}
}

// TestVersionIsSingleSourced: the Go constant the server announces in
// Client.GUI, the version baked into the scripts, and the newest changelog
// entry all agree.
func TestVersionIsSingleSourced(t *testing.T) {
	version, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	if version != mudlet.Version || version == "" {
		t.Fatalf("VERSION %q, mudlet.Version %q", version, mudlet.Version)
	}
	if !strings.Contains(scripts[0].Source, `DarkPawns.version = "`+version+`"`) {
		t.Fatal("core script does not carry the package version")
	}
	changelog, err := os.ReadFile(root + "/CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(changelog), "\n") {
		if strings.HasPrefix(line, "## ") {
			if !strings.HasPrefix(line, "## "+version+" ") && line != "## "+version {
				t.Fatalf("newest CHANGELOG.md entry is %q; add one for %s", line, version)
			}
			return
		}
	}
	t.Fatal("CHANGELOG.md has no version entries")
}

// mudletStub is the slice of Mudlet's Lua API the package touches, recorded
// so a test can load the package and drive it with GMCP events. Anything the
// package calls that is missing here fails the load, the way a nil global
// would put an error in Mudlet's console.
const mudletStub = `
gmcp = {}
calls = {}
local function record(name, ...) table.insert(calls, {name = name, args = {...}}) end

handlers, nextHandler = {}, 0
function registerAnonymousEventHandler(event, fn)
  nextHandler = nextHandler + 1
  handlers[nextHandler] = {event = event, fn = fn}
  return nextHandler
end
function killAnonymousEventHandler(id) handlers[id] = nil end
function fire(event, ...)
  for _, h in pairs(handlers) do
    if h.event == event then h.fn(event, ...) end
  end
end
function handlerCount(event)
  local n = 0
  for _, h in pairs(handlers) do if h.event == event then n = n + 1 end end
  return n
end

local function jsonEscape(s)
  return (tostring(s):gsub('\\', '\\\\'):gsub('"', '\\"'):gsub('\n', '\\n'):gsub('\r', '\\r'):gsub('\t', '\\t'))
end
local function jsonEncode(val)
  local t = type(val)
  if t == "string" then return '"' .. jsonEscape(val) .. '"' end
  if t == "number" or t == "boolean" then return tostring(val) end
  if t == "table" then
    local isArray, count = true, 0
    for k in pairs(val) do
      if type(k) ~= "number" or k < 1 or math.floor(k) ~= k then
        isArray = false
        break
      end
      count = count + 1
    end
    if isArray and count == #val then
      local parts = {}
      for i = 1, #val do parts[i] = jsonEncode(val[i]) end
      return "[" .. table.concat(parts, ",") .. "]"
    end
    local keys = {}
    for k in pairs(val) do table.insert(keys, tostring(k)) end
    table.sort(keys)
    local parts = {}
    for _, k in ipairs(keys) do
      table.insert(parts, '"' .. jsonEscape(k) .. '":' .. jsonEncode(val[k]))
    end
    return "{" .. table.concat(parts, ",") .. "}"
  end
  return "null"
end
yajl = {to_string = jsonEncode}
connected = true
function getConnectionInfo() return "darkpawns.org", 7777, connected end
function sendGMCP(msg) record("sendGMCP", msg) end
function send(cmd, echo) record("send", cmd) end
function clearWindow(name) record("clearWindow", name or "main") end
function getMainWindowSize() return 1000, 700 end
function getMudletHomeDir() return mudletHome end
function setBorderRight(px) record("setBorderRight", px) end
function getTime() return "12:00" end
function cecho(text) record("cecho", text) end
function ansi2decho(text) return text end

-- Qt draws a widget made later over one made earlier, until raised.
stackTop = 0
local function widget(kind, cons)
  stackTop = stackTop + 1
  local w = {kind = kind, cons = cons, hidden = false, log = {}, z = stackTop}
  function w:raise() stackTop = stackTop + 1; self.z = stackTop end
  function w:setStyleSheet(css) self.css = css end
  function w:show() self.hidden = false end
  function w:hide() self.hidden = true end
  function w:echo(text) self.text = text end
  function w:decho(text) table.insert(self.log, text) end
  function w:clear() self.log = {} end
  function w:setValue(current, maximum, text) self.value = {current, maximum, text} end
  function w:setBackgroundImage(path) self.image = path; return true end
  function w:setClickCallback(fn) self.onClick = fn end
  return w
end
Geyser = {Fixed = "fixed", Dynamic = "dynamic"}
for _, kind in ipairs({"VBox", "HBox", "Label", "Gauge", "Mapper", "MiniConsole"}) do
  Geyser[kind] = {new = function(self, cons, parent)
    if kind == "Mapper" then
      for _, pkg in ipairs(installedPackages) do
        if pkg == "generic_mapper" then mapperOpenedWithGenericMapper = true end
      end
    end
    local w = widget(kind, cons)
    if kind == "Mapper" then
      -- One map widget per profile: a second Geyser.Mapper moves the first,
      -- keeping its place in the stack.
      theMapper = theMapper or w
      w.z = theMapper.z
      local raise = w.raise
      function w:raise() raise(self); theMapper.z = self.z end
    end
    if kind == "Gauge" then
      w.front, w.back, w.text = widget("Label"), widget("Label"), widget("Label")
    end
    return w
  end}
end

installedPackages = {"generic_mapper", "run-lua-code"}
function getPackages() return installedPackages end
function uninstallPackage(name)
  record("uninstallPackage", name)
  for i, pkg in ipairs(installedPackages) do
    if pkg == name then table.remove(installedPackages, i) end
  end
end

rooms, areas, nextArea = {}, {}, 0
function addAreaName(name) nextArea = nextArea + 1; areas[name] = nextArea; return nextArea end
function getAreaTable() return areas end
function addRoom(id) rooms[id] = {exits = {}, stubs = {}}; return true end
function roomExists(id) return rooms[id] ~= nil end
function setRoomArea(id, area) rooms[id].area = area end
function getRoomArea(id) return rooms[id].area end
function setRoomCoordinates(id, x, y, z) rooms[id].xyz = {x, y, z} end
function getRoomCoordinates(id) local c = rooms[id].xyz; return c[1], c[2], c[3] end
function setRoomName(id, name) rooms[id].name = name end
function setExit(from, to, dir) rooms[from].exits[dir] = to; return true end
function setExitStub(id, dir, on) rooms[id].stubs[dir] = on or nil end
function setCustomEnvColor(...) end
function setRoomEnv(id, env) rooms[id].env = env end
function centerview(id) centred = id end
function getRooms()
  local out = {}
  for id, room in pairs(rooms) do out[id] = room.name or "" end
  return out
end
mapUserData = {}
function getMapUserData(key) return mapUserData[key] or "" end
function setMapUserData(key, value) mapUserData[key] = value; return true end
function downloadFile(path, url) record("downloadFile", path, url) end
function loadMap(path)
  record("loadMap", path)
  -- the downloaded map replaces the profile's map
  rooms = {[8004] = {exits = {}, stubs = {}, area = 1, xyz = {0, 0, 0}, name = "The Gate Hall"}}
  return true
end
function roomExists(id) return rooms[id] ~= nil end
speedWalkDir = nil
`

// scenario drives the loaded package the way a session on the four-room keep
// in pkg/telnet's GMCP harness would, and asserts what Mudlet would show.
const scenario = `
local function check(ok, msg) if not ok then error(msg, 2) end end
local function sent(name, value)
  for _, c in ipairs(calls) do
    if c.name == name and c.args[1] == value then return true end
  end
  return false
end

-- The generic mapper is gone before the dock opens a map window: it answers
-- mapOpenEvent by sending a blank line and "look" to the game.
check(sent("uninstallPackage", "generic_mapper"), "generic mapper not removed")
check(not mapperOpenedWithGenericMapper, "the map window opened while the generic mapper was still installed")

-- Loading while connected with GMCP already up negotiates immediately.
check(not sent("sendGMCP", 'Core.Supports.Add ["Char 1","Room 1","Comm.Channel 1","Group 1","World 1","MUDcast 1"]'), "negotiated with an empty gmcp table")
fire("sysProtocolEnabled", "GMCP")
check(sent("sendGMCP", 'Core.Supports.Add ["Char 1","Room 1","Comm.Channel 1","Group 1","World 1","MUDcast 1"]'), "no Core.Supports.Add on GMCP enable")
check(DarkPawns.ui.dock and not DarkPawns.ui.dock.hidden, "dock not built")
check(DarkPawns.ui.map.z > DarkPawns.ui.dock.z, "the dock covers the map")

gmcp.Char = {Vitals = {hp = 80, maxhp = 100, mp = 20, maxmp = 20, mv = 98, maxmv = 100},
             Status = {name = "Walker", level = 7, race = "Elven", class = "Magic User", gold = 12}}
fire("gmcp.Char.Vitals")
fire("gmcp.Char.Status")
local hp = DarkPawns.ui.gauges.hp.value
check(hp[1] == 80 and hp[2] == 100, "hp gauge")
check(DarkPawns.ui.readings.hp.text:find("80 / 100", 1, true), "hp reading")
check(DarkPawns.ui.readings.mv.text:find("98 / 100", 1, true) and DarkPawns.ui.readings.mv.text:find("MOVE", 1, true), "move reading")
check(DarkPawns.ui.status.text:find("Walker", 1, true) and DarkPawns.ui.status.text:find("Magic User", 1, true), "status line")

-- Extended v1.2.0 GMCP widgets: progression, world time, combat, affects, party, room, gear, tabs.
gmcp.Char.Progression = {exp = 1200, tnl = 7500, bank_gold = 400, alignment = 100, position = "fighting", fighting = true}
gmcp.World = {Time = {hour = 14, day = 1, month = 1, year = 650, sunlight = "light", sky = "cloudless"}}
gmcp.Char.Combat = {fighting = true, target = "a cityguard", condition = "has some small wounds and scratches", health_bucket = 2}
gmcp.Char.Affects = {affects = {"armor", "sanctuary"}}
gmcp.Char.Items = {
  Eq = {wield = {name = "a short sword", vnum = 3020}},
  Inv = {{name = "a waterskin", vnum = 3138}},
}
gmcp.Group = {Info = {grouped = true, leader = "Walker", members = {
  {name = "Walker", level = 7, class = "Magic User", hp = 80, maxhp = 100, mp = 20, maxmp = 20, mv = 98, maxmv = 100, leader = true, same_room = true},
  {name = "Ally", level = 6, class = "Cleric", hp = 70, maxhp = 90, mp = 40, maxmp = 50, mv = 80, maxmv = 90, leader = false, same_room = false},
}}}
fire("gmcp.Char.Progression")
fire("gmcp.World.Time")
fire("gmcp.Char.Combat")
fire("gmcp.Char.Affects")
fire("gmcp.Char.Items.Eq")
fire("gmcp.Char.Items.Inv")
fire("gmcp.Group.Info")

check(DarkPawns.ui.meta.text:find("7,500 tnl", 1, true) and DarkPawns.ui.meta.text:find("14:00", 1, true), "meta line missing progression/time")
check(DarkPawns.ui.targetReading.text:find("a cityguard", 1, true) and DarkPawns.ui.targetGauge.value[1] == 82, "combat target bar")
check(DarkPawns.ui.affects.text:find("sanctuary", 1, true), "affects strip")
check(DarkPawns.ui.party.text:find("* Walker", 1, true) and DarkPawns.ui.party.text:find("(away)", 1, true), "party snapshot")
check(DarkPawns.ui.gearPane.text:find("a short sword", 1, true) and DarkPawns.ui.gearPane.text:find("a waterskin", 1, true), "gear pane")

-- Lower tab switching (click + dp tab) and unread chat indicator.
DarkPawns.command("tab room")
check(DarkPawns.ui.activeTab == "room" and DarkPawns.ui.chat.hidden and not DarkPawns.ui.roomPane.hidden, "dp tab room did not switch")
gmcp.Room = {Entities = {num = 8004, players = {}, mobs = {{name = "a cityguard", target = "cityguard", fighting = true}}, items = {{name = "a fountain", target = "fountain"}}}}
fire("gmcp.Room.Entities")
check(DarkPawns.ui.roomPane.text:find("a cityguard", 1, true) and DarkPawns.ui.roomPane.text:find("a fountain", 1, true), "room entities pane")
gmcp.Comm = {Channel = {Text = {channel = "gossip", talker = "Ally", text = "Ally gossips, 'ping'"}}}
fire("gmcp.Comm.Channel.Text")
check(DarkPawns.ui.chatUnread and DarkPawns.ui.tabs.chat.text:find("&bull;", 1, true), "unread chat dot not shown")
DarkPawns.ui.tabs.chat.onClick()
check(DarkPawns.ui.activeTab == "chat" and not DarkPawns.ui.chatUnread and not DarkPawns.ui.chat.hidden, "clicking chat tab did not clear unread")
DarkPawns.ui.chat:clear()

-- The lockup: the picture the package wrote, unscaled, in a row its height.
local header = DarkPawns.ui.header.css
check(header:find('background-image: url("' .. mudletHome .. '/darkpawns-lockup.png")', 1, true)
  and header:find("no-repeat", 1, true) and not header:find("border-image", 1, true), "lockup not shown unscaled")

local function enter(num, name, area, exits)
  gmcp.Room = {Info = {num = num, name = name, area = area, environment = "Inside", exits = exits}}
  fire("gmcp.Room.Info")
end
enter(8004, "The Gate Hall", "The Test Keep", {n = 8005, w = 8006})
check(rooms[8004].xyz[1] == 0 and rooms[8004].xyz[2] == 0, "first room not at origin")
check(rooms[8004].stubs.n and rooms[8004].stubs.w, "unexplored exits not stubbed")
enter(8005, "A Narrow Stair", "The Test Keep", {s = 8004})
check(rooms[8005].xyz[2] == 1 and rooms[8005].xyz[1] == 0, "stair not placed one step north")
check(rooms[8004].exits.n == 8005 and rooms[8005].exits.s == 8004, "exits not linked both ways")
check(not rooms[8004].stubs.n, "stub not cleared once its room was mapped")
enter(8004, "The Gate Hall", "The Test Keep", {n = 8005, w = 8006})
check(centred == 8004, "map did not recentre on a known room")
enter(9001, "Elsewhere", "Another Zone", {})
check(rooms[9001].area ~= rooms[8004].area and rooms[9001].xyz[1] == 0, "new area not started at its own origin")

gmcp.Comm = {Channel = {Text = {channel = "gossip", talker = "Someone", text = "Someone gossips, 'hi'"}}}
fire("gmcp.Comm.Channel.Text")
local log = DarkPawns.ui.chat.log
check(#log == 2 and log[2] == "Someone gossips, 'hi'\n", "chat line not captured")

-- The world map. This profile already has rooms mapped by hand and no
-- downloaded map, so the offer is only announced.
local mapURL = "https://darkpawns.org/darkpawns-map.xml"
gmcp.Client = {Map = {url = mapURL, version = "aaa111"}}
fire("gmcp.Client.Map")
check(not sent("downloadFile", mudletHome .. "/darkpawns-map.xml"), "replaced a hand-built map without asking")
check(sent("cecho", "\n<ansi_white>[ Dark Pawns ] A map of the whole world is available. Type <yellow>dp map<ansi_white> to load it; it replaces this profile's map.<reset>\n"), "map offer not announced")

-- dp map downloads it; the download loads and records its version.
DarkPawns.command("map")
check(sent("downloadFile", mudletHome .. "/darkpawns-map.xml"), "dp map did not download")

-- dp clear empties the main window, as the game's clear can't in Mudlet;
-- dp clear chat empties only the chat.
local chatLines = #DarkPawns.ui.chat.log
DarkPawns.command("clear")
check(sent("clearWindow", "main"), "dp clear did not clear the main window")
check(#DarkPawns.ui.chat.log > 0 and #DarkPawns.ui.chat.log == chatLines, "dp clear touched the chat")
DarkPawns.command("clear   Chat")
check(#DarkPawns.ui.chat.log == 0, "dp clear chat did not clear the chat")
fire("sysDownloadDone", mudletHome .. "/darkpawns-map.xml")
check(sent("loadMap", mudletHome .. "/darkpawns-map.xml") and mapUserData["darkpawns.mapVersion"] == "aaa111", "downloaded map not loaded")

-- The same version again changes nothing; a new one is taken automatically,
-- because this profile is now using the downloaded map.
local downloads = function()
  local n = 0
  for _, c in ipairs(calls) do if c.name == "downloadFile" then n = n + 1 end end
  return n
end
local before = downloads()
fire("gmcp.Client.Map")
check(downloads() == before, "re-downloaded an unchanged map")
gmcp.Client.Map.version = "bbb222"
fire("gmcp.Client.Map")
check(downloads() == before + 1, "a new map version was not taken")

-- As Mudlet 5.0.1 does in its default mode: it finds the path, sets
-- speedWalkDir and speedWalkPath, and calls doSpeedWalk. speedWalkFrom and
-- speedWalkTo stay unset (they belong to custom pathfinding mode).
speedWalkDir, speedWalkPath = {"n", "up"}, {8005, 8006}
doSpeedWalk()
check(sent("send", "n") and sent("send", "up"), "speedwalk did not send the path")

-- Reloading the package replaces its handlers instead of stacking them.
local before = handlerCount("gmcp.Room.Info")
local beforeMC = handlerCount("gmcp.MUDcast.Status")
reload()
check(handlerCount("gmcp.Room.Info") == before, "reload stacked a second Room.Info handler")
check(handlerCount("gmcp.MUDcast.Status") == beforeMC and beforeMC == 1, "reload stacked a second MUDcast.Status handler")

fire("sysUninstallPackage", "darkpawns")
check(DarkPawns.ui.dock.hidden and handlerCount("gmcp.Room.Info") == 0 and handlerCount("gmcp.MUDcast.Status") == 0, "uninstall left the dock or handlers behind")

-- An upgrade: the new version loads into the same Lua state, where the old
-- version's hidden dock is still held. It builds its own dock rather than
-- showing the old one again. (Clearing the version stamp stands in for an
-- older version; 1.1.2 and earlier left none.)
local old = DarkPawns.ui.dock
DarkPawns.ui.version = nil
reload()
check(DarkPawns.ui.dock ~= old and not DarkPawns.ui.dock.hidden and old.hidden, "an upgrade showed the old version's dock")
check(DarkPawns.ui.header.css:find("darkpawns-lockup.png", 1, true), "the upgraded dock has no lockup")
check(DarkPawns.ui.map.z > DarkPawns.ui.dock.z, "the upgraded dock covers the map")
`

// TestPackageLoadsAndDrives loads every script into a Lua 5.1 state with the
// Mudlet stub, then replays a session: this is the closest thing to "no
// console errors on load" that runs without Mudlet itself.
func TestPackageLoadsAndDrives(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	L := lua.NewState()
	defer L.Close()
	home := t.TempDir()
	L.SetGlobal("mudletHome", lua.LString(home))
	if err := L.DoString(mudletStub); err != nil {
		t.Fatalf("stub: %v", err)
	}
	load := func() {
		for _, script := range scripts {
			fn, err := L.LoadString(script.Source)
			if err != nil {
				t.Fatalf("%s does not compile: %v", script.Name, err)
			}
			L.Push(fn)
			if err := L.PCall(0, lua.MultRet, nil); err != nil {
				t.Fatalf("%s fails on load: %v", script.Name, err)
			}
		}
	}
	load()
	L.SetGlobal("reload", L.NewFunction(func(*lua.LState) int { load(); return 0 }))
	if err := L.DoString(scenario); err != nil {
		t.Fatal(err)
	}

	// The PNGs the Lua decoded and wrote are byte-for-byte the committed
	// renders.
	for _, name := range []string{"lockup.png", "lockup@2x.png"} {
		written, err := os.ReadFile(filepath.Join(home, "darkpawns-"+name))
		if err != nil {
			t.Fatalf("%s not written: %v", name, err)
		}
		want, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(written, want) {
			t.Fatalf("%s changed in the round-trip through the Lua base64 decoder (%d bytes, want %d)", name, len(written), len(want))
		}
	}
}

// TestLockupPawnIsCanonical: the pawn in the committed lockup pictures is
// the site header's five shapes, where the header's CSS puts them.
// check_wordmark.py holds the header to the canonical coordinates; this
// holds the pictures to the header, so a changed mark fails here until
// scripts/render_mudlet_lockup.py is rerun.
func TestLockupPawnIsCanonical(t *testing.T) {
	drawing, err := readPawn(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []pawnShape{
		{"circle", []float64{50, 23, 12}},
		{"rect", []float64{37, 38, 26, 5}},
		{"polygon", []float64{43, 46, 57, 46, 62, 75, 38, 75}},
		{"rect", []float64{31, 77, 38, 6}},
		{"rect", []float64{26, 85, 48, 7}},
	}
	if !reflect.DeepEqual(drawing.shapes, want) || drawing.viewBox != [4]float64{24, 8, 52, 88} {
		t.Fatalf("pawn drawing = %+v viewBox %v", drawing.shapes, drawing.viewBox)
	}
	for _, pic := range []struct {
		name  string
		scale float64
	}{{"lockup.png", 1}, {"lockup@2x.png", 2}} {
		raw, err := os.ReadFile(filepath.Join(root, pic.name))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if bounds := img.Bounds(); bounds.Dx() != int(142*pic.scale) || bounds.Dy() != int(55*pic.scale) {
			t.Fatalf("%s is %v, want 142x55 CSS pixels at %vx (ui.lockupHeight is 55)", pic.name, bounds, pic.scale)
		}
		// The render script's layout, in CSS pixels: a 1px margin, the pawn
		// 51.2px tall and centred against the 52.48px wordmark.
		const pad, pawnHeight, pawnTop = 1.0, 51.2, (52.48 - 51.2) / 2
		scale := pawnHeight / 88 * pic.scale
		originX, originY := pad*pic.scale, (pad+pawnTop)*pic.scale
		// Edge pixels differ with antialiasing; a moved or redrawn shape
		// leaves pixels that are ink in one and paper in the other.
		wrong := 0
		for py := 0; py < img.Bounds().Dy(); py++ {
			for px := 0; px < int((pad+32)*pic.scale); px++ {
				covered := 0
				for sy := range 4 {
					for sx := range 4 {
						x := 24 + (float64(px)+(float64(sx)+0.5)/4-originX)/scale
						y := 8 + (float64(py)+(float64(sy)+0.5)/4-originY)/scale
						for _, shape := range drawing.shapes {
							if shape.contains(x, y) {
								covered++
								break
							}
						}
					}
				}
				_, _, _, a := img.At(px, py).RGBA()
				if diff := int(a>>8) - covered*255/16; diff > 128 || diff < -128 {
					wrong++
				}
			}
		}
		if wrong > 0 {
			t.Errorf("%s: %d pawn pixels disagree with Header.astro; rerun scripts/render_mudlet_lockup.py", pic.name, wrong)
		}
	}
}

// TestMapOfferBeforePackageLoads reproduces the acceptance-run upgrade: the
// server offers the package and the map together, so the Client.Map offer
// is already in the gmcp table when the package finishes loading, and its
// event has been missed.
func TestMapOfferBeforePackageLoads(t *testing.T) {
	for _, tc := range []struct {
		name     string
		handMap  string // Lua run before load to give the profile a map
		scenario string
	}{
		{
			name: "empty profile loads the map by itself",
			scenario: `
check(sent("downloadFile", mudletHome .. "/darkpawns-map.xml"), "an offer waiting at load was not acted on")`,
		},
		{
			name:    "hand-mapped profile is asked, and dp map uses the waiting offer",
			handMap: `rooms[8004] = {exits = {}, stubs = {}, area = 1, xyz = {0, 0, 0}, name = "The Gate Hall"}`,
			scenario: `
check(not sent("downloadFile", mudletHome .. "/darkpawns-map.xml"), "replaced a hand-built map without asking")
check(sent("cecho", "\n<ansi_white>[ Dark Pawns ] A map of the whole world is available. Type <yellow>dp map<ansi_white> to load it; it replaces this profile's map.<reset>\n"), "waiting offer not announced")
-- The same offer's event arriving afterwards must not announce it again.
local before = 0
for _, c in ipairs(calls) do if c.name == "cecho" and c.args[1]:find("whole world is available", 1, true) then before = before + 1 end end
fire("gmcp.Client.Map")
local after = 0
for _, c in ipairs(calls) do if c.name == "cecho" and c.args[1]:find("whole world is available", 1, true) then after = after + 1 end end
check(before == 1 and after == 1, "the offer was announced " .. after .. " times")
DarkPawns.command("map")
check(sent("downloadFile", mudletHome .. "/darkpawns-map.xml"), "dp map ignored the waiting offer")`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, scripts, err := Scripts(root)
			if err != nil {
				t.Fatal(err)
			}
			L := lua.NewState()
			defer L.Close()
			L.SetGlobal("mudletHome", lua.LString(t.TempDir()))
			if err := L.DoString(mudletStub); err != nil {
				t.Fatal(err)
			}
			setup := `gmcp.Client = {Map = {url = "https://darkpawns.org/darkpawns-map.xml", version = "aaa111"}}
` + tc.handMap
			if err := L.DoString(setup); err != nil {
				t.Fatal(err)
			}
			for _, script := range scripts {
				if err := L.DoString(script.Source); err != nil {
					t.Fatalf("%s fails on load: %v", script.Name, err)
				}
			}
			check := `
local function check(ok, msg) if not ok then error(msg, 2) end end
local function sent(name, value)
  for _, c in ipairs(calls) do
    if c.name == name and c.args[1] == value then return true end
  end
  return false
end
`
			if err := L.DoString(check + tc.scenario); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestMUDcastControls checks that DarkPawns negotiates "MUDcast 1", going
// live needs the explicit reviewed two-step consent ("dp live" /
// "dp live clips" / "dp live discord" send nothing and preview the typed
// scope plus exact title/clips/Discord-announce options; "dp live confirm"
// sends ONLY those reviewed options including explicit allow_clips and
// announce_discord booleans, rejects changed titles and confirms without a
// pending review, and pending state clears on disconnect/reconnect), every
// dp MUDcast subcommand emits the exact
// out-of-band GMCP payload without sending any game command, dp clip
// promises nothing before the hub ack, pair codes/links are validated
// before display, and incoming MUDcast.* events update state and print
// the expected notices.
func TestMUDcastControls(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	L := lua.NewState()
	defer L.Close()
	L.SetGlobal("mudletHome", lua.LString(t.TempDir()))
	if err := L.DoString(mudletStub); err != nil {
		t.Fatalf("stub: %v", err)
	}
	for _, script := range scripts {
		if err := L.DoString(script.Source); err != nil {
			t.Fatalf("%s fails on load: %v", script.Name, err)
		}
	}
	const mudcastScenario = `
local function check(ok, msg) if not ok then error(msg, 2) end end
-- Every Pair in this scenario is made with the default sharing preferences,
-- so the expected payloads get exactly that object added before "title".
local defaultSharing = '"sharing":{"autoloot":false,"channels":false,"combat":true,"consume":false,"equipment":true,"inventory":false,"movement":false,"prompt":true,"say":"mine","score":"standard","socials":true,"trade":false},'
local function sent(name, value)
  if value:sub(1, 13) == "MUDcast.Pair " then
    value = value:gsub('"title"', function() return defaultSharing .. '"title"' end, 1)
  end
  for _, c in ipairs(calls) do
    if c.name == name and c.args[1] == value then return true end
  end
  return false
end
local function echoed(needle)
  for _, c in ipairs(calls) do
    if c.name == "cecho" and c.args[1]:find(needle, 1, true) then return true end
  end
  return false
end
local function countCalls(name)
  local n = 0
  for _, c in ipairs(calls) do
    if c.name == name then n = n + 1 end
  end
  return n
end

-- Module negotiation includes MUDcast 1.
local foundModule = false
for _, m in ipairs(DarkPawns.modules) do
  if m == "MUDcast 1" then foundModule = true end
end
check(foundModule, "DarkPawns.modules missing MUDcast 1")
check(DarkPawns.mudcast.state == "stopped" and DarkPawns.mudcast.mask == "none" and DarkPawns.mudcast.url == "" and DarkPawns.mudcast.effectiveDelay == 0, "unexpected initial mudcast state")
check(not DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pending and not DarkPawns.mudcast.pendingAllowClips and not DarkPawns.mudcast.allowClips, "unexpected initial pairing/pending state")
check(not DarkPawns.mudcast.pendingAnnounceDiscord and not DarkPawns.mudcast.announceDiscord, "Discord announce does not start off")

-- Consent step: "dp live [title]" explains the strictly typed stream and
-- sends nothing. The exact-payload checks below also prove no
-- delay/party-chat override is ever requested: the Pair payload is exactly
-- the reviewed title + explicit allow_clips and announce_discord booleans.
calls = {}
DarkPawns.command("live Boss Raid")
check(countCalls("sendGMCP") == 0, "dp live sent GMCP before confirm")
check(echoed("[MUDcast] Go live? Nothing has been sent yet."), "consent notice missing opening line")
check(echoed("health, mana and movement") and echoed("your name, level, race and class") and echoed("your combat condition, and room information"), "consent notice missing plain included scope")
-- The room view is styled: the preview must state that only the server's
-- fixed colours reach viewers and must not keep retired colour copy.
check(echoed("Room colours are the server's fixed colours only. No game") and echoed("text colours or codes are streamed"), "consent notice missing the fixed colour claim")
check(not echoed("without colour codes") and not echoed("cyan room name"), "consent notice still uses retired colour copy")
check(echoed("Never included: anyone else's speech, public channels, tells,") and echoed("replies, whispers, asks") and echoed("party, clan or quest chat") and echoed("snoop feeds") and echoed("typed commands") and echoed("switched-body output"), "consent notice missing never-included scope")
check(echoed("Combat ON") and echoed("Prompt ON") and echoed("Equipment ON") and echoed("Socials ON") and echoed("Score STANDARD") and echoed("Own speech MINE"), "consent notice missing default grouped sharing")
-- Inventory and the everyday choices start off, grouped with the rest.
check(echoed("Inventory OFF") and echoed("Food and drink OFF") and echoed("Movement OFF") and echoed("Trade OFF") and echoed("Auto-loot OFF"), "consent notice missing a gameplay choice, or showing it on")
-- Material privacy meanings are stated in the review itself: full score
-- would add wealth/clan details, and own speech is what the character says.
check(echoed("Score STANDARD: viewers see class, level, combat stats, XP and") and echoed("FULL would also show wealth and clan details"), "consent notice does not state the score privacy meaning")
check(echoed("Own speech MINE: viewers see what your character says aloud"), "consent notice does not state the own-speech privacy meaning")
check(echoed("Equipment may show a glow tag you can see on a named item"), "consent notice missing the equipment glow implication")
-- Full bounds live in details; the concise review points there instead
-- of dumping change commands or qualifier lines.
check(echoed("dp share details") and not echoed("(blue glow)") and not echoed("never their contents") and not echoed("dp share inventory"), "consent notice dumps details instead of pointing to them")
check(echoed("show what it actually granted") and echoed("not assume your choices were applied"), "consent notice missing the server report claim")
check(echoed("does not remove the room view or basics above"), "consent notice missing the turning-off claim")
check(not echoed("does not tell this package"), "consent notice still says the server reports nothing")
check(not echoed("everyone") and not echoed("dp share channels"), "consent notice advertises unsupported sharing")
check(echoed("No passwords or hub credentials are asked for"), "consent notice missing no-credentials line")
check(not echoed("public combat") and not echoed("any other non-private"), "consent notice still claims retired line tee")
-- Plain language only: no wire names or option syntax in the review.
for _, wire in ipairs({"allow_clips", "announce_discord", "Char.Vitals", "Char.Status", "Char.Combat", "Room.Info", "Comm.Channel", "Group.Info", "Char.Items", "Room.Entities", "MUDcast.Pair", "on|off"}) do
  check(not echoed(wire), "consent notice contains wire syntax: " .. wire)
end
check(echoed("dp live confirm") and echoed("enforced"), "consent notice missing confirm or delay pointer")
check(echoed("Title: Boss Raid"), "consent notice missing armed title")
check(echoed("Clips: OFF -- viewers cannot save clips"), "consent notice missing clips-off preview")
check(echoed("Discord announcement: OFF") and not echoed("announce_discord"), "consent notice missing Discord-announce-off preview")
check(DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingTitle == "Boss Raid" and DarkPawns.mudcast.pendingAllowClips == false, "dp live did not arm reviewed title + clips off")
check(DarkPawns.mudcast.pendingAnnounceDiscord == false, "dp live did not arm Discord announce off")

-- Confirm sends the armed title, case preserved, clips and Discord
-- announce explicit false, and nothing else.
DarkPawns.command("live confirm")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"title":"Boss Raid"}'), "dp live confirm payload mismatch")
check(echoed("[MUDcast] Requesting pairing code..."), "dp live confirm did not print pairing request notice")
check(DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pending, "confirm did not enter pairing state")

-- While pairing, another dp live does not spam a second Pair request.
calls = {}
DarkPawns.command("live Other Title")
check(countCalls("sendGMCP") == 0, "dp live while pairing sent GMCP")
check(echoed("Pairing already in progress"), "dp live while pairing gave no notice")

-- An error clears pairing/pending, so consent can be armed again.
gmcp.MUDcast = { Error = { code = "pair_failed", message = "pairing cancelled" } }
fire("gmcp.MUDcast.Error")
calls = {}
DarkPawns.command("live")
check(countCalls("sendGMCP") == 0 and DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingTitle == "", "dp live after error did not re-arm empty title")
DarkPawns.command("live confirm")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"title":""}'), "dp live confirm empty title payload mismatch")

-- A confirm naming a changed title is rejected and re-previewed (nothing
-- sent); confirming the re-reviewed title then sends it. A confirm naming
-- exactly the reviewed title sends the reviewed options.
gmcp.MUDcast = { Error = { code = "expired_token", message = "code expired" } }
fire("gmcp.MUDcast.Error")
calls = {}
DarkPawns.command("live Boss Raid")
calls = {}
DarkPawns.command("live confirm Other Title")
check(countCalls("sendGMCP") == 0, "confirm with changed title sent GMCP")
check(echoed("Title changed since review -- nothing was sent"), "changed-title confirm gave no rejection notice")
check(DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingTitle == "Other Title", "changed-title confirm did not re-preview new title")
DarkPawns.command("live confirm")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"title":"Other Title"}'), "confirm after re-review payload mismatch")
gmcp.MUDcast = { Error = { code = "expired_token", message = "code expired" } }
fire("gmcp.MUDcast.Error")
DarkPawns.command("live Exact Raid")
calls = {}
DarkPawns.command("live confirm Exact Raid")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"title":"Exact Raid"}'), "exact-match confirm-with-title did not send reviewed options")

-- A bare confirm with nothing pending is rejected outright: nothing sent,
-- nothing armed, and a second bare confirm still sends nothing.
gmcp.MUDcast = { Error = { code = "expired_token", message = "code expired" } }
fire("gmcp.MUDcast.Error")
calls = {}
DarkPawns.command("live confirm")
check(countCalls("sendGMCP") == 0 and echoed("Nothing to confirm: no reviewed stream is pending"), "bare dp live confirm without pending sent GMCP or gave no rejection")
check(not DarkPawns.mudcast.pending, "bare dp live confirm without pending armed a review")
DarkPawns.command("live confirm")
check(countCalls("sendGMCP") == 0 and not DarkPawns.mudcast.pending, "second bare confirm without pending sent or armed")

-- Clips opt-in: bare "clips" previews and sends allow_clips:true; the
-- explicit off spelling previews and sends false.
calls = {}
DarkPawns.command("live clips Dragon Run")
check(countCalls("sendGMCP") == 0 and echoed("Clips: ON") and echoed("Title: Dragon Run"), "clips-on preview missing")
check(DarkPawns.mudcast.pendingAllowClips == true, "clips-on preview did not arm allowClips")
DarkPawns.command("live confirm")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":true,"announce_discord":false,"title":"Dragon Run"}'), "clips-on confirm payload mismatch")
gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
fire("gmcp.MUDcast.Error")
calls = {}
DarkPawns.command("live clips off Solo Raid")
check(echoed("Clips: OFF") and DarkPawns.mudcast.pendingAllowClips == false, "clips-off preview mismatch")
DarkPawns.command("live confirm")
check(sent("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"title":"Solo Raid"}'), "clips-off confirm payload mismatch")
gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
fire("gmcp.MUDcast.Error")

DarkPawns.command("mask")
check(sent("sendGMCP", 'MUDcast.Mask {"mode":"map"}'), "dp mask payload mismatch")

DarkPawns.command("blackout")
check(sent("sendGMCP", 'MUDcast.Mask {"mode":"blackout"}'), "dp blackout payload mismatch")

DarkPawns.command("unmask")
check(sent("sendGMCP", 'MUDcast.Mask {"mode":"none"}'), "dp unmask payload mismatch")

DarkPawns.command("panic")
check(sent("sendGMCP", "MUDcast.Panic {}"), "dp panic payload mismatch")
check(echoed("[ MUDcast ] PANIC sent -- purging unpublished delay buffer and blacking out stream."), "dp panic notice missing")

-- dp clip only requests: no saved promise before the hub acknowledgement.
calls = {}
DarkPawns.command("clip Big Kill")
check(sent("sendGMCP", 'MUDcast.Clip {"title":"Big Kill"}'), "dp clip Big Kill payload mismatch")
check(echoed("Clip requested"), "dp clip gave no requested notice")
check(not echoed("Clip saved"), "dp clip promised saved before hub ack")

DarkPawns.command("clip")
check(sent("sendGMCP", 'MUDcast.Clip {"title":""}'), "dp clip empty title payload mismatch")

DarkPawns.command("stop")
check(sent("sendGMCP", "MUDcast.Stop {}"), "dp stop payload mismatch")

check(countCalls("send") == 0, "MUDcast dp commands must never send game commands")

-- Incoming PairCode event, with the field names the server actually sends
-- (code, verify_url, expires_in in pkg/session/mudcast.go).
calls = {}
gmcp.MUDcast = {
  PairCode = {
    code = "K7P-9X2",
    verify_url = "https://mudcast.darkpawns.org/pair",
    verify_url_complete = "https://mudcast.darkpawns.org/pair?code=K7P-9X2",
    expires_in = 300,
  },
}
fire("gmcp.MUDcast.PairCode")
check(echoed("K7P-9X2") and echoed("Visit https://mudcast.darkpawns.org/pair and enter K7P-9X2 -- expires in 300s"), "PairCode notice missing expected text")
check(not echoed("pair?code="), "PairCode showed verify_url_complete duplicate")
check(DarkPawns.mudcast.pairing, "valid PairCode did not keep pairing state")

-- The expires_in_sec spelling still displays (older hub fixture shape).
calls = {}
gmcp.MUDcast.PairCode = { code = "K7P-9X2", verify_url = "https://mudcast.darkpawns.org/pair", expires_in_sec = 120 }
fire("gmcp.MUDcast.PairCode")
check(echoed("expires in 120s"), "expires_in_sec spelling not displayed")

-- A non-https (non-local) link is withheld: the code shows, the bad URL
-- and the complete-URL duplicate never do.
calls = {}
gmcp.MUDcast.PairCode = {
  code = "GOOD-123",
  verify_url = "http://evil.example/pair",
  verify_url_complete = "https://evil.example/complete?code=LEAKME",
  expires_in = 60,
}
fire("gmcp.MUDcast.PairCode")
check(echoed("GOOD-123") and echoed("Pairing link withheld"), "invalid pair link was not withheld")
check(not echoed("evil.example") and not echoed("LEAKME"), "invalid pair link or complete URL was shown")

-- A userinfo-disguised https link is likewise withheld.
calls = {}
gmcp.MUDcast.PairCode = { code = "GOOD-456", verify_url = "https://darkpawns.org@evil.example/pair" }
fire("gmcp.MUDcast.PairCode")
check(echoed("Pairing link withheld") and not echoed("evil.example"), "userinfo pair link was shown")

-- A malformed code (cecho tags) is rejected whole: nothing echoed, and
-- pairing state clears so the player can retry consent from scratch.
calls = {}
gmcp.MUDcast.PairCode = { code = "<yellow>EVIL</yellow>", verify_url = "https://mudcast.darkpawns.org/pair" }
fire("gmcp.MUDcast.PairCode")
check(echoed("Pairing code rejected") and not echoed("EVIL"), "malformed pair code was shown")
check(not DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pending, "rejected PairCode left pairing state set")

-- Incoming Status: live -> mask change -> stopped.
calls = {}
gmcp.MUDcast.Status = {
  state = "live",
  mask = "none",
  url = "https://mudcast.darkpawns.org/s/abc",
  effective_delay_sec = 90,
}
fire("gmcp.MUDcast.Status")
check(DarkPawns.mudcast.state == "live" and DarkPawns.mudcast.mask == "none" and DarkPawns.mudcast.url == "https://mudcast.darkpawns.org/s/abc" and DarkPawns.mudcast.effectiveDelay == 90, "Status live did not update state")
check(not DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pending, "Status live left pairing/pending set")
check(echoed("[ MUDcast ] ● LIVE (90s delay) — https://mudcast.darkpawns.org/s/abc"), "Status live notice missing")

calls = {}
gmcp.MUDcast.Status = {
  state = "live",
  mask = "blackout",
  url = "https://mudcast.darkpawns.org/s/abc",
  effective_delay_sec = 90,
}
fire("gmcp.MUDcast.Status")
check(DarkPawns.mudcast.mask == "blackout", "Status mask did not update state")
check(echoed("[ MUDcast ] Mask: blackout"), "Status mask notice missing")

-- Sending a mask command after Status updated mudcast.mask must still work.
calls = {}
DarkPawns.command("unmask")
check(sent("sendGMCP", 'MUDcast.Mask {"mode":"none"}'), "dp unmask failed after Status updated mudcast.mask")

calls = {}
gmcp.MUDcast.Status = {
  state = "stopped",
  mask = "none",
  url = "",
  effective_delay_sec = 0,
}
fire("gmcp.MUDcast.Status")
check(DarkPawns.mudcast.state == "stopped" and DarkPawns.mudcast.mask == "none" and DarkPawns.mudcast.url == "" and DarkPawns.mudcast.effectiveDelay == 0, "Status stopped did not reset state")
check(not DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pending, "Status stopped left pairing/pending set")
check(echoed("[ MUDcast ] Stream stopped."), "Status stopped notice missing")

-- Incoming ClipCreated event.
calls = {}
gmcp.MUDcast.ClipCreated = { url = "https://mudcast.darkpawns.org/clips/123" }
fire("gmcp.MUDcast.ClipCreated")
check(echoed("[ MUDcast ] Clip saved: https://mudcast.darkpawns.org/clips/123"), "ClipCreated notice missing")

-- Incoming Error event.
calls = {}
gmcp.MUDcast.Error = { message = "stream limit reached" }
fire("gmcp.MUDcast.Error")
check(echoed("[ MUDcast ] Error: stream limit reached"), "Error notice missing")

-- Disconnect/reconnect forgets a pending review, pairing and live state,
-- so stale reviewed options can never be confirmed on a new connection.
calls = {}
DarkPawns.command("live clips Pending Raid")
check(DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingAllowClips == true, "reconnect setup did not arm clips-on review")
fire("sysDisconnectionEvent")
check(not DarkPawns.mudcast.pending and not DarkPawns.mudcast.pairing and not DarkPawns.mudcast.pendingAllowClips and DarkPawns.mudcast.pendingTitle == nil, "disconnect did not clear pending review")
gmcp.MUDcast.Status = { state = "live", mask = "none", url = "https://mudcast.darkpawns.org/s/abc", effective_delay_sec = 90 }
fire("gmcp.MUDcast.Status")
check(DarkPawns.mudcast.state == "live", "reconnect setup did not go live")
fire("sysDisconnectionEvent")
check(DarkPawns.mudcast.state == "stopped" and DarkPawns.mudcast.url == "" and DarkPawns.mudcast.effectiveDelay == 0, "disconnect did not reset stream state")
DarkPawns.command("live Another Raid")
check(DarkPawns.mudcast.pending, "reconnect setup did not arm review")
fire("sysConnectionEvent")
check(not DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingTitle == nil, "reconnect did not clear pending review")

-- Help output documents all MUDcast commands.
calls = {}
DarkPawns.command("")
for _, cmd in ipairs({"dp tab <chat|room|gear>", "dp share", "dp share details", "dp share gameplay [on|off]", "dp share reset", "dp share food on|off", "dp live [title]", "dp live clips [on|off] [title]", "dp live discord [on|off] [title]", "dp live confirm", "dp mask", "dp blackout", "dp unmask", "dp panic", "dp clip [title]", "dp stop"}) do
  check(echoed(cmd), "help output missing " .. cmd)
end
-- Every help line fits 80 visible columns and every command row puts its
-- dash in the same column. Only the known cecho tags are stripped, so the
-- literal <chat|room|gear> argument counts exactly as printed.
local dashColumn
for _, c in ipairs(calls) do
  if c.name == "cecho" then
    local visible = c.args[1]:gsub("<ansi_white>", ""):gsub("<yellow>", ""):gsub("<reset>", "")
    for line in (visible .. "\n"):gmatch("(.-)\n") do
      check(#line <= 80, "help line exceeds 80 columns (" .. #line .. "): " .. line)
      local dash = line:find(" - ", 1, true)
      if dash then
        dashColumn = dashColumn or dash
        check(dash == dashColumn, "help dash column moved: " .. line)
      end
    end
  end
end

-- Unhandled nil payloads do not error.
gmcp.MUDcast = {}
fire("gmcp.MUDcast.PairCode")
fire("gmcp.MUDcast.Status")
fire("gmcp.MUDcast.ClipCreated")
fire("gmcp.MUDcast.Error")
`
	if err := L.DoString(mudcastScenario); err != nil {
		t.Fatal(err)
	}
}

// TestMUDcastGrantedSharing: a new LIVE shows the scope the server reports,
// or says none was confirmed. The stub table is mutated field by field, as
// Mudlet's GMCP merge does, so a report left cached would be seen again.
func TestMUDcastGrantedSharing(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	L := lua.NewState()
	defer L.Close()
	L.SetGlobal("mudletHome", lua.LString(t.TempDir()))
	if err := L.DoString(mudletStub); err != nil {
		t.Fatal(err)
	}
	for _, script := range scripts {
		if err := L.DoString(script.Source); err != nil {
			t.Fatalf("%s fails on load: %v", script.Name, err)
		}
	}
	const scenario = `
local function check(ok, msg) if not ok then error(msg, 2) end end
local function echoed(needle)
  for _, c in ipairs(calls) do
    if c.name == "cecho" and c.args[1]:find(needle, 1, true) then return true end
  end
  return false
end
gmcp.MUDcast = { Status = {} }
local function status(fields)
  for k, v in pairs(fields) do gmcp.MUDcast.Status[k] = v end
  calls = {}
  fire("gmcp.MUDcast.Status")
end
local unconfirmed = "did NOT confirm a sharing scope"

status({ state = "live", mask = "none", effective_delay_sec = 30, sharing = {
  combat = true, prompt = false, equipment = "<red>", score = "full", say = "off", channels = false, inventory = true,
  consume = true, movement = false } })
check(echoed("● LIVE") and echoed("Sharing granted by the server"), "granted scope not shown")
check(echoed("granted inventory: on"), "granted inventory not shown")
check(echoed("granted consume: on") and echoed("granted movement: off"), "granted everyday values wrong")
check(echoed("granted combat: on") and echoed("granted prompt: off") and echoed("granted score: full") and echoed("granted say: off") and echoed("granted public channels: off"), "granted values wrong")
check(echoed("granted equipment: not reported") and echoed("granted socials: not reported") and not echoed("<red>"), "bad or missing value shown as granted")
-- A server that reports two of the everyday categories says nothing of the
-- other two: each is read from the report, never assumed from the request.
check(echoed("granted trade: not reported") and echoed("granted autoloot: not reported"), "an unreported everyday category was shown as a value")
check(not echoed(unconfirmed), "reported scope called unconfirmed")

status({ mask = "blackout" })
check(echoed("Mask: blackout") and not echoed("granted") and not echoed(unconfirmed), "mask update repeated or disputed sharing")

status({ state = "stopped", mask = "none" })
status({ state = "live" })
check(echoed("● LIVE") and echoed(unconfirmed) and not echoed("granted combat"), "previous stream's report reused")

-- A report cached before this review must not answer for the new stream.
status({ state = "stopped" })
gmcp.MUDcast.Status.sharing = { combat = true }
DarkPawns.command("live")
DarkPawns.command("live confirm")
status({ state = "live" })
check(echoed(unconfirmed) and not echoed("granted combat"), "stale report survived confirm")

status({ state = "stopped" })
gmcp.MUDcast.Status.sharing = { combat = true }
fire("sysConnectionEvent")
status({ state = "live" })
check(echoed(unconfirmed) and not echoed("granted combat"), "stale report survived reconnect")

-- A report on an already-live stream, with a mask change, shows both.
status({ mask = "map", sharing = { combat = false } })
check(echoed("granted combat: off") and echoed("Mask: map"), "new report on a live stream not shown")

-- A server that predates the inventory category reports no value for it. It
-- is "not reported", never on and never off: nothing may be assumed. The
-- same for one that predates the everyday categories: the client asked for
-- whatever was chosen, and may not show any of it as granted.
status({ state = "stopped" })
status({ state = "live", sharing = { combat = true } })
check(echoed("granted inventory: not reported"), "a missing inventory report was shown as a value")
check(echoed("granted consume: not reported") and echoed("granted movement: not reported") and echoed("granted trade: not reported") and echoed("granted autoloot: not reported"), "a missing everyday report was shown as a value")
`
	if err := L.DoString(scenario); err != nil {
		t.Fatal(err)
	}
}

// TestMUDcastSharingPreferences: "dp share" narrows per category without
// sending anything, survives a package reload, cancels an older review, and
// confirm sends exactly what was reviewed. Damaged values load as off.
func TestMUDcastSharingPreferences(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	run := func(scenario string) {
		t.Helper()
		L := lua.NewState()
		defer L.Close()
		L.SetGlobal("mudletHome", lua.LString(home))
		if err := L.DoString(mudletStub); err != nil {
			t.Fatal(err)
		}
		for _, script := range scripts {
			if err := L.DoString(script.Source); err != nil {
				t.Fatalf("%s fails on load: %v", script.Name, err)
			}
		}
		const helpers = `
local function check(ok, msg) if not ok then error(msg, 2) end end
local function find(name, needle)
  for _, c in ipairs(calls) do
    if c.name == name and c.args[1]:find(needle, 1, true) then return true end
  end
  return false
end
`
		if err := L.DoString(helpers + scenario); err != nil {
			t.Fatal(err)
		}
	}

	run(`
DarkPawns.command("live Raid")
calls = {}
DarkPawns.command("share combat off")
check(find("cecho", "earlier review is cancelled") and not DarkPawns.mudcast.pending, "change kept the old review")
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast"), "confirm after a change sent without review")
DarkPawns.command("share prompt off")
DarkPawns.command("share equipment off")
DarkPawns.command("share socials off")
DarkPawns.command("share score full")
DarkPawns.command("share SAY OFF")
calls = {}
DarkPawns.command("share say everyone")
DarkPawns.command("share channels on")
DarkPawns.command("share inventory yes")
check(find("cecho", "nothing changed") and DarkPawns.mudcast.sharing.say == "off" and DarkPawns.mudcast.sharing.channels == nil, "unsupported setting accepted")
check(DarkPawns.mudcast.sharing.inventory == "off", "an unknown inventory value was accepted, or inventory does not start off")
-- The everyday settings: an unknown value and a setting that is not one of
-- them are both refused, and every one starts off.
calls = {}
DarkPawns.command("share consume yes")
DarkPawns.command("share eat on")
check(find("cecho", "nothing changed") and DarkPawns.mudcast.sharing.consume == "off" and DarkPawns.mudcast.sharing.eat == nil, "an unknown everyday value or setting was accepted")
check(DarkPawns.mudcast.sharing.movement == "off" and DarkPawns.mudcast.sharing.trade == "off" and DarkPawns.mudcast.sharing.autoloot == "off", "an everyday category does not start off")
check(not find("sendGMCP", "MUDcast"), "dp share sent GMCP")
`)

	run(`
DarkPawns.command("live Raid")
-- The reviewed copy is frozen even if the saved table changes underneath.
DarkPawns.mudcast.sharing.combat = "on"
calls = {}
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"sharing":{"autoloot":false,"channels":false,"combat":false,"consume":false,"equipment":false,"inventory":false,"movement":false,"prompt":false,"say":"off","score":"full","socials":false,"trade":false},"title":"Raid"}'), "reloaded or frozen sharing mismatch")
calls = {}
DarkPawns.command("share score off")
check(find("cecho", "already requested is NOT changed"), "no warning that the requested stream is unchanged")
`)

	path := filepath.Join(home, "darkpawns-mudcast-share.txt")
	if err := os.WriteFile(path, []byte("say=everyone\nscore=\nchannels=on\ncombat=off\ninventory=maybe\nconsume=maybe\ntrade=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(`
local s = DarkPawns.mudcast.sharing
check(s.say == "off" and s.score == "off" and s.combat == "off" and s.prompt == "on" and s.channels == nil, "damaged preferences widened sharing")
check(s.inventory == "off", "a damaged inventory value did not load as off")
check(s.consume == "off" and s.trade == "off", "a damaged or empty everyday value did not load as off")
DarkPawns.command("share reset")
check(s.say == "mine" and s.score == "standard" and s.combat == "on", "reset did not restore defaults")
check(s.inventory == "off", "reset turned inventory on")
check(s.consume == "off" and s.movement == "off" and s.trade == "off" and s.autoloot == "off", "reset turned an everyday category on")
`)

	// Inventory is asked for only by name. The choice survives a package
	// reload, the review shows it, confirm sends exactly it, and changing it
	// cancels an older review like any other choice.
	run(`
local s = DarkPawns.mudcast.sharing
DarkPawns.command("share inventory on")
check(s.inventory == "on", "dp share inventory on did not take")
DarkPawns.command("share inventory off")
check(s.inventory == "off", "dp share inventory off did not take")
DarkPawns.command("share inventory on")
`)
	run(`
local s = DarkPawns.mudcast.sharing
check(s.inventory == "on", "the inventory choice did not survive a reload")
calls = {}
DarkPawns.command("live Raid")
check(find("cecho", "Inventory ON"), "review does not show the inventory choice as it will be sent")
calls = {}
DarkPawns.command("live confirm")
check(find("sendGMCP", '"announce_discord":false,"sharing":{"autoloot":false,"channels":false,"combat":true,"consume":false,"equipment":true,"inventory":true,"movement":false,"prompt":true,"say":"mine","score":"standard","socials":true,"trade":false}'), "confirm did not send the inventory choice")
gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
fire("gmcp.MUDcast.Error")
DarkPawns.command("live Raid")
calls = {}
DarkPawns.command("share inventory off")
check(find("cecho", "earlier review is cancelled") and not DarkPawns.mudcast.pending, "changing inventory kept the old review")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast"), "confirm after an inventory change sent without a review")
`)

	// The everyday categories are asked for only by name, each on its own.
	// All four are turned on, survive a package reload, are shown by the
	// review, and confirm sends exactly them (and inventory off, as the
	// block above left it). Changing one cancels an older review, and each
	// is saved to the profile on its own line.
	run(`
local s = DarkPawns.mudcast.sharing
DarkPawns.command("share consume on")
DarkPawns.command("share movement on")
DarkPawns.command("share trade on")
DarkPawns.command("share autoloot on")
check(s.consume == "on" and s.movement == "on" and s.trade == "on" and s.autoloot == "on", "dp share <everyday> on did not take")
`)
	run(`
local s = DarkPawns.mudcast.sharing
check(s.consume == "on" and s.movement == "on" and s.trade == "on" and s.autoloot == "on", "the everyday choices did not survive a reload")
calls = {}
DarkPawns.command("live Raid")
check(find("cecho", "Food and drink ON") and find("cecho", "Movement ON") and find("cecho", "Trade ON") and find("cecho", "Auto-loot ON"), "review does not show the everyday choices as they will be sent")
calls = {}
DarkPawns.command("live confirm")
check(find("sendGMCP", '"announce_discord":false,"sharing":{"autoloot":true,"channels":false,"combat":true,"consume":true,"equipment":true,"inventory":false,"movement":true,"prompt":true,"say":"mine","score":"standard","socials":true,"trade":true}'), "confirm did not send the everyday choices, or sent inventory too")
gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
fire("gmcp.MUDcast.Error")
DarkPawns.command("live Raid")
calls = {}
DarkPawns.command("share trade off")
check(find("cecho", "earlier review is cancelled") and not DarkPawns.mudcast.pending, "changing trade kept the old review")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast"), "confirm after a trade change sent without a review")
`)

	// Every concise and detail line fits 80 visible columns (cecho tags
	// stripped) at the defaults, at the longest value of every row at
	// once, and at the other extremes, in bare "dp share", in
	// "dp share details" and in the review inside "dp live". Bare and
	// live stay concise (grouped states, no change-command dump); only
	// details carries the exact change commands and consent qualifiers.
	run(`
local s = DarkPawns.mudcast.sharing
local function checkWidth(label)
  for _, c in ipairs(calls) do
    if c.name == "cecho" then
      local visible = c.args[1]:gsub("<[^>]*>", "")
      for line in (visible .. "\n"):gmatch("(.-)\n") do
        check(#line <= 80, label .. " exceeds 80 columns (" .. #line .. "): " .. line)
      end
    end
  end
end
local function echoed(text)
  for _, c in ipairs(calls) do
    if c.name == "cecho" and c.args[1]:find(text, 1, true) then return true end
  end
  return false
end
s.combat = "on"; s.prompt = "on"; s.equipment = "on"; s.inventory = "off"; s.consume = "off"; s.movement = "off"; s.trade = "off"; s.autoloot = "off"; s.socials = "on"; s.score = "standard"; s.say = "mine"
calls = {}
DarkPawns.command("share")
checkWidth("default dp share line")
check(echoed("Combat ON") and echoed("Inventory OFF") and echoed("Food and drink OFF") and echoed("Score STANDARD") and echoed("Own speech MINE"), "dp share does not show grouped actual states")
check(not echoed("dp share combat on|off") and not echoed("(blue glow)") and not echoed("never their contents"), "bare dp share dumps details instead of staying concise")
calls = {}
DarkPawns.command("share details")
checkWidth("dp share details line")
check(echoed("dp share combat on|off") and echoed("dp share prompt on|off") and echoed("dp share equipment on|off") and echoed("dp share inventory off|on") and echoed("dp share consume off|on") and echoed("dp share movement off|on") and echoed("dp share trade off|on") and echoed("dp share autoloot off|on") and echoed("dp share socials on|off") and echoed("dp share score standard|off|full") and echoed("dp share say mine|off"), "dp share details missing an exact change command")
check(echoed("dp share food off|on"), "dp share details missing the food alias change command")
check(echoed("dp share reset") and echoed("restore the defaults"), "dp share details missing the reset instruction")
check(echoed("never their contents, weight or anything written on them"), "dp share details does not bound the inventory choice")
check(echoed("never the input line") and echoed("full adds wealth and clan details") and echoed("excluding forced commands and server aliases") and echoed("no server aliases or freeform emotes") and echoed("(blue glow), (yellow glow), (glowing) after a named item's name"), "dp share details dropped a consent qualifier")
check(echoed("never what it held or what it did to you") and echoed("never a door's name") and echoed("never prices, your purse or the shopkeeper's words") and echoed("never coins or whose corpse"), "dp share details dropped an everyday consent qualifier")
s.combat = "off"; s.prompt = "off"; s.equipment = "off"; s.inventory = "off"; s.consume = "off"; s.movement = "off"; s.trade = "off"; s.autoloot = "off"; s.socials = "off"; s.score = "standard"; s.say = "mine"
calls = {}
DarkPawns.command("share")
checkWidth("longest-value dp share line")
calls = {}
DarkPawns.command("live Raid")
checkWidth("dp live review line")
check(echoed("Inventory OFF") and echoed("Food and drink OFF") and not echoed("allow_clips") and not echoed("dp share inventory"), "dp live review missing grouped choices, or leaking wire/detail dump")
s.combat = "on"; s.prompt = "on"; s.equipment = "on"; s.inventory = "on"; s.consume = "on"; s.movement = "on"; s.trade = "on"; s.autoloot = "on"; s.socials = "on"; s.score = "full"; s.say = "off"
calls = {}
DarkPawns.command("share")
checkWidth("alternate-value dp share line")
check(echoed("Inventory ON") and echoed("Food and drink ON") and echoed("Movement ON") and echoed("Trade ON") and echoed("Auto-loot ON") and echoed("Score FULL") and echoed("Own speech OFF"), "dp share shows wrong grouped values")
`)
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "inventory=off\n") {
		t.Errorf("saved preferences lack inventory=off: %q", saved)
	}
	// Each everyday choice is saved on its own line, as it was last set.
	for _, line := range []string{"consume=on\n", "movement=on\n", "trade=off\n", "autoloot=on\n"} {
		if !strings.Contains(string(saved), line) {
			t.Errorf("saved preferences lack %q: %q", line, saved)
		}
	}
}

// TestMUDcastDiscordAnnounce: the Discord go-live announcement choice is
// strictly off by default, is made explicitly at review time for this one
// stream only, is disclosed in the preview (conditionally, since the
// client cannot tell whether the server operator enabled announcements),
// is sent as an explicit announce_discord boolean in the single Pair
// payload, is never saved to the profile, and resets on cancel (stop,
// share change, error) and on disconnect/reconnect. Synthetic fixtures
// only: the stub records GMCP and no server or hub is contacted.
func TestMUDcastDiscordAnnounce(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	run := func(scenario string) {
		t.Helper()
		L := lua.NewState()
		defer L.Close()
		L.SetGlobal("mudletHome", lua.LString(home))
		if err := L.DoString(mudletStub); err != nil {
			t.Fatal(err)
		}
		for _, script := range scripts {
			if err := L.DoString(script.Source); err != nil {
				t.Fatalf("%s fails on load: %v", script.Name, err)
			}
		}
		const helpers = `
local function check(ok, msg) if not ok then error(msg, 2) end end
local function find(name, needle)
  for _, c in ipairs(calls) do
    if c.name == name and c.args[1]:find(needle, 1, true) then return true end
  end
  return false
end
local function echoed(text) return find("cecho", text) end
local function pairError()
  gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
  fire("gmcp.MUDcast.Error")
end
`
		if err := L.DoString(helpers + scenario); err != nil {
			t.Fatal(err)
		}
	}

	// Defaults: off in state, off in the preview, and explicit false in
	// the exact Pair payload (never a server default, never automatic).
	run(`
check(not DarkPawns.mudcast.pendingAnnounceDiscord and not DarkPawns.mudcast.announceDiscord, "Discord announce does not start off")
calls = {}
DarkPawns.command("live Raid")
check(not find("sendGMCP", "MUDcast"), "dp live sent before confirm")
check(echoed("Discord announcement: OFF") and not echoed("announce_discord"), "default preview does not show Discord announcement off in plain language")
check(DarkPawns.mudcast.pendingAnnounceDiscord == false, "plain dp live armed Discord announce")
calls = {}
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":false,"sharing":{"autoloot":false,"channels":false,"combat":true,"consume":false,"equipment":true,"inventory":false,"movement":false,"prompt":true,"say":"mine","score":"standard","socials":true,"trade":false},"title":"Raid"}'), "default confirm payload mismatch")
check(DarkPawns.mudcast.announceDiscord == false, "default confirm armed the live stream for announcement")
pairError()
`)

	// Opt-in spellings, combinations, the conditional disclosure, and
	// every cancel/reconnect reset, in one session.
	run(`
local m = DarkPawns.mudcast
calls = {}
DarkPawns.command("live discord on Raid")
check(not find("sendGMCP", "MUDcast"), "dp live discord sent before confirm")
check(echoed("Discord announcement: ON") and not echoed("announce_discord"), "discord-on preview missing")
check(echoed("server operator has enabled announcements"), "disclosure is not conditional on the operator switch")
check(echoed("may post your") and echoed("character name and watch link"), "disclosure does not say what may be posted")
check(echoed("title, a room, or anything from the stream"), "disclosure does not bound the announcement")
check(echoed("this stream only, not saved"), "disclosure does not limit the choice to this stream")
check(m.pendingAnnounceDiscord == true and m.pendingAllowClips == false, "discord-on review armed the wrong options")
calls = {}
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":true,"sharing":') and find("sendGMCP", '"title":"Raid"}'), "discord-on confirm payload mismatch")
check(m.announceDiscord == true, "confirm did not arm the live stream for announcement")
DarkPawns.command("stop")
check(m.announceDiscord == false and m.pendingAnnounceDiscord == false and not m.pending, "dp stop did not reset Discord announce")

calls = {}
DarkPawns.command("live discord Raid2")
check(m.pendingAnnounceDiscord == true, "bare discord did not opt in")
DarkPawns.command("stop")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast.Pair") and m.pendingAnnounceDiscord == false, "confirm after stop sent, or stop kept the choice")

calls = {}
DarkPawns.command("live announce on Raid3")
check(m.pendingAnnounceDiscord == true, "announce synonym did not opt in")
DarkPawns.command("live confirm")
check(find("sendGMCP", '"announce_discord":true') and find("sendGMCP", '"title":"Raid3"}'), "announce-synonym payload mismatch")
pairError()

calls = {}
DarkPawns.command("live discord off Raid4")
check(echoed("Discord announcement: OFF") and m.pendingAnnounceDiscord == false, "discord-off preview mismatch")
DarkPawns.command("live confirm")
check(find("sendGMCP", '"announce_discord":false') and find("sendGMCP", '"title":"Raid4"}'), "discord-off payload mismatch")
pairError()

calls = {}
DarkPawns.command("live clips on discord on Raid5")
check(m.pendingAllowClips == true and m.pendingAnnounceDiscord == true, "clips+discord review armed the wrong options")
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":true,"announce_discord":true,"sharing":') and find("sendGMCP", '"title":"Raid5"}'), "clips+discord payload mismatch")
pairError()

calls = {}
DarkPawns.command("live discord on clips off Raid6")
check(m.pendingAllowClips == false and m.pendingAnnounceDiscord == true, "discord+clips-off review armed the wrong options")
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":false,"announce_discord":true,"sharing":') and find("sendGMCP", '"title":"Raid6"}'), "discord+clips-off payload mismatch")
pairError()

calls = {}
DarkPawns.command("live clips discord Raid7")
check(m.pendingAllowClips == true and m.pendingAnnounceDiscord == true and m.pendingTitle == "Raid7", "bare clips+discord review mismatch")
DarkPawns.command("live confirm")
check(find("sendGMCP", 'MUDcast.Pair {"allow_clips":true,"announce_discord":true,"sharing":') and find("sendGMCP", '"title":"Raid7"}'), "bare clips+discord payload mismatch")
pairError()

calls = {}
DarkPawns.command("live discord on Raid8")
calls = {}
DarkPawns.command("live confirm Other")
check(not find("sendGMCP", "MUDcast.Pair"), "changed-title confirm sent")
check(m.pending and m.pendingTitle == "Other" and m.pendingAnnounceDiscord == true, "changed-title re-preview dropped Discord announce")
DarkPawns.command("live confirm")
check(find("sendGMCP", '"announce_discord":true') and find("sendGMCP", '"title":"Other"}'), "re-reviewed payload mismatch")
pairError()

calls = {}
DarkPawns.command("live discord on Raid9")
DarkPawns.command("share combat off")
check(not m.pending and m.pendingAnnounceDiscord == false, "share change kept the Discord choice")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast.Pair"), "confirm after a share change sent")
DarkPawns.command("share combat on")

calls = {}
DarkPawns.command("live discord on Raid10")
pairError()
check(not m.pending and m.pendingAnnounceDiscord == false, "error did not reset Discord announce")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast.Pair"), "confirm after error sent")

calls = {}
DarkPawns.command("live discord on Raid11")
fire("sysDisconnectionEvent")
check(not m.pending and m.pendingAnnounceDiscord == false and m.announceDiscord == false, "disconnect did not reset Discord announce")
calls = {}
DarkPawns.command("live confirm")
check(not find("sendGMCP", "MUDcast.Pair"), "confirm after disconnect sent")
DarkPawns.command("live discord on Raid12")
fire("sysConnectionEvent")
check(not m.pending and m.pendingAnnounceDiscord == false and m.announceDiscord == false, "reconnect did not reset Discord announce")

calls = {}
DarkPawns.command("live discord on Raid13")
DarkPawns.command("live confirm")
check(m.announceDiscord == true, "confirm did not arm announcement")
gmcp.MUDcast = { Status = { state = "live", mask = "none", effective_delay_sec = 30 } }
fire("gmcp.MUDcast.Status")
gmcp.MUDcast = { Status = { state = "stopped", mask = "none" } }
fire("gmcp.MUDcast.Status")
check(m.announceDiscord == false and m.pendingAnnounceDiscord == false, "stopped status did not reset Discord announce")

calls = {}
DarkPawns.mudcast.askLive("Direct")
check(m.pendingAnnounceDiscord == false and m.pendingAllowClips == false, "askLive without options armed Discord announce")
DarkPawns.mudcast.askLive("Direct2", false, true)
check(m.pendingAnnounceDiscord == true, "askLive with announce armed the wrong choice")
DarkPawns.command("stop")
check(m.pendingAnnounceDiscord == false, "stop after a direct review kept Discord announce")
`)

	// The choice is never saved: a reload in the same profile starts
	// off again, and the sharing file carries no announce setting.
	run(`
local m = DarkPawns.mudcast
check(not m.pendingAnnounceDiscord and not m.announceDiscord, "Discord announce choice survived a reload")
calls = {}
DarkPawns.command("live Raid")
check(echoed("Discord announcement: OFF"), "reloaded preview is not off by default")
`)
	saved, err := os.ReadFile(filepath.Join(home, "darkpawns-mudcast-share.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "announce") {
		t.Errorf("saved preferences carry a Discord announce choice: %q", saved)
	}
}

// TestMUDcastShareCompactUX: the compact accessible follow-up. A single
// change prints one specific line and no menu; bare "dp share" prints
// grouped actual states; "dp share details" keeps the full explanations;
// "dp share gameplay" sets the five extra categories together, lists
// each change and preserves every other choice (score and own speech
// included); "food" aliases consume. Viewing sends nothing and keeps a
// pending review, while saved changes still cancel it, warn that a
// requested stream is unchanged, and warn on a failed save. The
// "dp live" review is concise plain language at 80 columns with no wire
// syntax. Synthetic fixtures only: the stub records GMCP, nothing is
// broadcast.
func TestMUDcastShareCompactUX(t *testing.T) {
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	L := lua.NewState()
	defer L.Close()
	L.SetGlobal("mudletHome", lua.LString(home))
	if err := L.DoString(mudletStub); err != nil {
		t.Fatal(err)
	}
	for _, script := range scripts {
		if err := L.DoString(script.Source); err != nil {
			t.Fatalf("%s fails on load: %v", script.Name, err)
		}
	}
	const scenario = `
local function check(ok, msg) if not ok then error(msg, 2) end end
local s = DarkPawns.mudcast.sharing
local function echoed(text)
  for _, c in ipairs(calls) do
    if c.name == "cecho" and c.args[1]:find(text, 1, true) then return true end
  end
  return false
end
local function outbound()
  local n = 0
  for _, c in ipairs(calls) do
    if c.name == "sendGMCP" or c.name == "send" then n = n + 1 end
  end
  return n
end
local function visibleLines()
  local lines = {}
  for _, c in ipairs(calls) do
    if c.name == "cecho" then
      local visible = c.args[1]:gsub("<[^>]*>", "")
      for line in (visible .. "\n"):gmatch("(.-)\n") do
        if #line > 0 then table.insert(lines, line) end
      end
    end
  end
  return lines
end
local function checkWidth(label)
  for _, line in ipairs(visibleLines()) do
    check(#line <= 80, label .. " exceeds 80 columns (" .. #line .. "): " .. line)
  end
end
local function pairError()
  gmcp.MUDcast = { Error = { code = "pair_failed", message = "cancelled" } }
  fire("gmcp.MUDcast.Error")
end

-- One specific line, no menu dump, nothing outbound.
calls = {}
DarkPawns.command("share consume on")
local lines = visibleLines()
check(#lines == 1 and lines[1] == "[MUDcast] Food and drink (consume): ON for next stream.", "single change did not print exactly its one line: " .. table.concat(lines, " | "))
check(outbound() == 0 and s.consume == "on", "single change sent something, or did not take")

calls = {}
DarkPawns.command("share food off")
lines = visibleLines()
check(#lines == 1 and lines[1] == "[MUDcast] Food and drink (consume): OFF for next stream.", "food alias line wrong")
check(s.consume == "off" and s.food == nil and outbound() == 0, "food alias set a non-canonical key or sent something")
calls = {}
DarkPawns.command("share FOOD ON")
check(s.consume == "on" and echoed("Food and drink (consume): ON"), "uppercase food alias did not take")

calls = {}
DarkPawns.command("share score full")
lines = visibleLines()
check(#lines == 1 and lines[1] == "[MUDcast] Score (score): FULL for next stream.", "score change line wrong")
calls = {}
DarkPawns.command("share say off")
lines = visibleLines()
check(#lines == 1 and lines[1] == "[MUDcast] Own speech (say): OFF for next stream.", "say change line wrong")
DarkPawns.command("share prompt off")

-- Gameplay sets the five together, lists each, preserves the rest.
calls = {}
DarkPawns.command("share gameplay")
lines = visibleLines()
check(#lines == 7, "gameplay printed " .. #lines .. " lines, want heading + five + unchanged")
check(lines[2] == "[MUDcast] Inventory (inventory): ON for next stream.", "gameplay inventory line wrong")
check(lines[3] == "[MUDcast] Food and drink (consume): ON for next stream.", "gameplay consume line wrong")
check(lines[4] == "[MUDcast] Movement (movement): ON for next stream.", "gameplay movement line wrong")
check(lines[5] == "[MUDcast] Trade (trade): ON for next stream.", "gameplay trade line wrong")
check(lines[6] == "[MUDcast] Auto-loot (autoloot): ON for next stream.", "gameplay autoloot line wrong")
check(lines[7] == "[MUDcast] Other choices unchanged.", "gameplay did not state other choices unchanged")
check(s.inventory == "on" and s.consume == "on" and s.movement == "on" and s.trade == "on" and s.autoloot == "on", "gameplay did not turn the five on")
check(s.score == "full" and s.say == "off" and s.prompt == "off" and s.combat == "on", "gameplay changed a choice outside the five (score/say especially)")
check(s.gameplay == nil and outbound() == 0, "gameplay stored a group key or sent something")
calls = {}
DarkPawns.command("share gameplay off")
check(echoed("Inventory (inventory): OFF") and echoed("Auto-loot (autoloot): OFF"), "gameplay off did not list the five off")
check(s.inventory == "off" and s.consume == "off" and s.score == "full" and s.say == "off", "gameplay off changed the wrong choices")
calls = {}
DarkPawns.command("share gameplay yes")
check(echoed("nothing changed") and s.inventory == "off" and outbound() == 0, "an invalid gameplay value changed something")

-- Reset is one summary line on the happy path and restores defaults.
calls = {}
DarkPawns.command("share reset")
lines = visibleLines()
check(#lines == 1 and lines[1] == "[MUDcast] Sharing reset to defaults for next stream.", "reset did not print exactly its one line")
check(s.combat == "on" and s.score == "standard" and s.say == "mine" and s.inventory == "off" and s.consume == "off", "reset did not restore defaults")
check(outbound() == 0, "reset sent something")

-- Viewing keeps a pending review; details keeps every qualifier.
DarkPawns.command("live Raid")
check(DarkPawns.mudcast.pending, "setup did not arm a review")
calls = {}
DarkPawns.command("share")
lines = visibleLines()
check(#lines == 6, "bare dp share printed " .. #lines .. " lines, want 6 concise lines")
checkWidth("bare dp share")
check(echoed("Combat ON, Prompt ON, Equipment ON, Socials ON") and echoed("Gameplay: Inventory OFF, Food and drink OFF") and echoed("Movement OFF, Trade OFF, Auto-loot OFF") and echoed("Score STANDARD. Own speech MINE"), "bare dp share missing grouped actual states")
check(not echoed("on|off") and not echoed("(blue glow)") and not echoed("never their contents"), "bare dp share dumped details")
check(DarkPawns.mudcast.pending and outbound() == 0, "bare dp share cancelled a review or sent something")
calls = {}
DarkPawns.command("share details")
lines = visibleLines()
check(#lines >= 30, "dp share details printed only " .. #lines .. " lines, want the full explanations")
checkWidth("dp share details")
check(echoed("dp share combat on|off") and echoed("dp share say mine|off") and echoed("(blue glow), (yellow glow), (glowing) after a named item's name") and echoed("never prices, your purse or the shopkeeper's words"), "dp share details dropped full explanations")
check(echoed("dp share food off|on"), "dp share details missing the food alias change command")
check(DarkPawns.mudcast.pending and outbound() == 0, "dp share details cancelled a review or sent something")
-- The preserved review still confirms with exactly the frozen defaults.
calls = {}
DarkPawns.command("live confirm")
check(echoed("Requesting pairing code") and outbound() == 1, "confirm after viewing did not send the one pairing request")
for _, c in ipairs(calls) do
  if c.name == "sendGMCP" then
    check(c.args[1]:find('"sharing":{"autoloot":false,"channels":false,"combat":true,"consume":false,"equipment":true,"inventory":false,"movement":false,"prompt":true,"say":"mine","score":"standard","socials":true,"trade":false}', 1, true), "confirm after viewing sent wrong sharing: " .. c.args[1])
  end
end
pairError()

-- A gameplay change cancels a pending review like any other change.
DarkPawns.command("live Raid2")
calls = {}
DarkPawns.command("share gameplay on")
check(echoed("earlier review is cancelled") and not DarkPawns.mudcast.pending, "gameplay kept the old review")
calls = {}
DarkPawns.command("live confirm")
check(outbound() == 0 and not DarkPawns.mudcast.pending, "confirm after a gameplay change sent without review")

-- Confirmation refusals fit 80 columns too, and a confirm while pairing
-- or already live says so instead of asking for a review.
calls = {}
DarkPawns.command("live confirm")
checkWidth("nothing to confirm")
check(echoed("Nothing to confirm: no reviewed stream is pending") and outbound() == 0 and not DarkPawns.mudcast.pending, "nothing-to-confirm refusal wrong")
DarkPawns.command("live RaidC")
calls = {}
DarkPawns.command("live confirm Other")
checkWidth("title changed confirm")
check(echoed("Title changed since review -- nothing was sent") and outbound() == 0 and DarkPawns.mudcast.pendingTitle == "Other", "changed-title refusal wrong")
pairError()
calls = {}
DarkPawns.command("live confirm Fresh")
checkWidth("nothing reviewed confirm")
check(echoed("Nothing reviewed yet -- nothing was sent") and outbound() == 0 and DarkPawns.mudcast.pending and DarkPawns.mudcast.pendingTitle == "Fresh", "nothing-reviewed re-preview wrong")
pairError()
DarkPawns.command("live RaidP")
DarkPawns.command("live confirm")
check(DarkPawns.mudcast.pairing, "setup did not enter pairing for confirm refusal")
calls = {}
DarkPawns.command("live confirm")
checkWidth("confirm while pairing")
check(echoed("Pairing already in progress -- nothing was sent") and outbound() == 0, "confirm while pairing not refused specifically")
pairError()
gmcp.MUDcast = { Status = { state = "live", mask = "none", effective_delay_sec = 30 } }
calls = {}
fire("gmcp.MUDcast.Status")
checkWidth("live without granted report")
check(echoed("did NOT confirm a sharing scope"), "unconfirmed granted report missing")
calls = {}
DarkPawns.command("live confirm")
checkWidth("confirm while live")
check(echoed("Already live -- nothing was sent") and outbound() == 0, "confirm while live not refused specifically")
gmcp.MUDcast = { Status = { state = "stopped", mask = "none" } }
fire("gmcp.MUDcast.Status")

-- While pairing, a change warns the requested stream is unchanged.
DarkPawns.command("live Raid3")
DarkPawns.command("live confirm")
check(DarkPawns.mudcast.pairing, "setup did not enter pairing")
calls = {}
DarkPawns.command("share trade on")
check(echoed("Trade (trade): ON for next stream") and echoed("already requested is NOT changed"), "change while pairing missed the unchanged warning")
check(outbound() == 0, "dp share while pairing sent something")
pairError()

-- A failed save still warns, keeps the choice only in memory, and
-- still cancels the pending review.
DarkPawns.command("live Raid4")
local homeDir = mudletHome
local blocker = io.open(homeDir .. "/blocker", "w")
check(blocker ~= nil, "setup could not create the blocker file")
blocker:write("x")
blocker:close()
mudletHome = homeDir .. "/blocker"
calls = {}
DarkPawns.command("share movement on")
check(echoed("Movement (movement): ON for next stream"), "failed-save change line missing")
check(echoed("Could not save them to this profile") and echoed("earlier review is cancelled"), "failed save missed its warning or kept the review")
check(s.movement == "on" and not DarkPawns.mudcast.pending and outbound() == 0, "failed save did not keep the in-memory choice, review, or sent something")
mudletHome = homeDir

-- Reset also cancels a pending review.
DarkPawns.command("live Raid5")
calls = {}
DarkPawns.command("share reset")
check(echoed("Sharing reset to defaults") and echoed("earlier review is cancelled") and not DarkPawns.mudcast.pending, "reset kept the old review")

-- The live review: concise, plain, 80 columns, no wire syntax, with
-- title, grouped choices, score/speech meanings, exclusions, clips,
-- conditional Discord, delay, details and confirm all stated.
s.score = "full"; s.say = "mine"; s.inventory = "on"
calls = {}
DarkPawns.command("live clips on discord on Boss Raid")
lines = visibleLines()
checkWidth("dp live review")
check(#lines <= 38, "dp live review printed " .. #lines .. " lines, want concise (<=38)")
check(outbound() == 0, "dp live review sent something")
check(echoed("Title: Boss Raid"), "review missing exact title")
check(echoed("Score FULL also lets viewers see wealth and clan details"), "review missing full-score meaning")
check(echoed("Own speech MINE: viewers see what your character says aloud"), "review missing own-speech meaning")
check(echoed("Never included: anyone else's speech, public channels, tells,") and echoed("snoop feeds") and echoed("switched-body output"), "review missing exclusions")
check(echoed("Clips: ON -- viewers may save clips"), "review missing clips-on meaning")
check(echoed("Discord announcement: ON") and echoed("server operator has enabled announcements") and echoed("character name and watch link"), "review missing conditional Discord meaning")
check(echoed("after the enforced") and echoed("delay (shown once live)"), "review missing the delay")
check(echoed("dp share details") and echoed("Type dp live confirm"), "review missing details/confirm pointers")
for _, wire in ipairs({"allow_clips", "announce_discord", "Char.Vitals", "Char.Status", "Char.Combat", "Room.Info", "Comm.Channel", "Group.Info", "Char.Items", "Room.Entities", "MUDcast.Pair", "on|off", "GMCP"}) do
  check(not echoed(wire), "review contains wire syntax: " .. wire)
end
check(DarkPawns.mudcast.pendingAllowClips == true and DarkPawns.mudcast.pendingAnnounceDiscord == true, "review did not arm clips+Discord")

calls = {}
s.score = "off"; s.say = "off"
DarkPawns.command("live")
checkWidth("dp live review (score/say off)")
check(echoed("Title: (none)") and echoed("Score OFF: viewers cannot see your score") and echoed("Own speech OFF: viewers cannot see your room speech"), "review with score/say off states the wrong meanings")
check(not echoed("says aloud"), "review with say off still promises own speech")

-- A very long title wraps inside 80 columns and stays exact in state.
local longTitle = string.rep("word", 30)
calls = {}
DarkPawns.mudcast.askLive(longTitle, false, false)
checkWidth("dp live review (long title)")
check(echoed("Title: wordwordword") and DarkPawns.mudcast.pendingTitle == longTitle, "long title not stated exactly or not wrapped")
pairError()

-- An uppercase argument, as captured from "DP ...", still routes in Lua
-- (the alias regex itself is covered in TestPackageXMLRoundTrips).
calls = {}
DarkPawns.command("LIVE CLIPS ON Upper Raid")
check(DarkPawns.mudcast.pendingTitle == "Upper Raid" and DarkPawns.mudcast.pendingAllowClips == true and outbound() == 0, "uppercase LIVE argument did not arm the reviewed title and clips")
pairError()

-- A title containing <>: cecho would act on those characters, so the
-- preview strips them. The stripped title is the one armed and sent, so
-- exactly the approved (previewed) title is sent -- never the raw one.
calls = {}
DarkPawns.command("live a<b>c Raid")
checkWidth("dp live review (angle title)")
check(echoed("Title: abc Raid") and DarkPawns.mudcast.pendingTitle == "abc Raid" and outbound() == 0, "angle title preview and armed title differ")
calls = {}
DarkPawns.command("live confirm a<b>c Raid")
check(outbound() == 0 and echoed("Title changed since review") and DarkPawns.mudcast.pendingTitle == "abc Raid", "confirm naming the raw angle title sent a title other than the previewed one")
calls = {}
DarkPawns.command("live confirm abc Raid")
check(outbound() == 1 and echoed("Requesting pairing code"), "confirm naming the previewed title did not send")
for _, c in ipairs(calls) do
  if c.name == "sendGMCP" then
    check(c.args[1]:find('"title":"abc Raid"', 1, true), "sent title differs from the previewed title: " .. c.args[1])
    check(not c.args[1]:find('"title":"a<b>c Raid"', 1, true), "sent the raw angle title instead of the previewed one")
  end
end
pairError()
calls = {}
DarkPawns.command("live <>")
check(DarkPawns.mudcast.pendingTitle == "" and echoed("Title: (none)") and outbound() == 0, "angle-only title did not become the previewed none title")
calls = {}
DarkPawns.command("live confirm")
check(outbound() == 1, "confirm of the angle-only (none) title did not send")
for _, c in ipairs(calls) do
  if c.name == "sendGMCP" then
    check(c.args[1]:find('"title":""', 1, true), "angle-only title sent a non-empty title: " .. c.args[1])
  end
end
pairError()
`
	if err := L.DoString(scenario); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(home, "darkpawns-mudcast-share.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"score=standard\n", "say=mine\n", "movement=off\n", "inventory=off\n"} {
		if !strings.Contains(string(saved), line) {
			t.Errorf("saved preferences lack %q after final reset: %q", line, saved)
		}
	}
	for _, bad := range []string{"food=", "gameplay=", "announce"} {
		if strings.Contains(string(saved), bad) {
			t.Errorf("saved preferences carry non-canonical key %q: %q", bad, saved)
		}
	}
}
