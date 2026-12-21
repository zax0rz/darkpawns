// Package mudclient implements an ordinary mortal Dark Pawns client speaking
// plain telnet (with optional TLS), EOR prompt marking, and v1.0.1 GMCP.
//
// It is designed as a shared client library for cmd/dp-play-mcp, Pawn, and
// evaluation harnesses: zero privileged access to server internals, explicit
// state freshness and staleness invalidation, monotonic event sequencing,
// multiplay session management, and opt-in JSONL trajectory recording.
package mudclient

import (
	"encoding/json"
	"reflect"
	"time"
)

// Mode distinguishes unrestricted mortal play from benchmark evaluation runs
// in recorded trajectories.
type Mode string

const (
	ModeNative    Mode = "native"
	ModeBenchmark Mode = "benchmark"
)

// Tracked wraps a GMCP state bucket with explicit freshness metadata so agents
// can distinguish unknown information (Known == false) from empty information
// (Known == true with an empty slice/map) and detect stale room caches.
type Tracked[T any] struct {
	Known bool   `json:"known"`
	Fresh bool   `json:"fresh"`
	Seq   uint64 `json:"seq,omitempty"`
	Value T      `json:"value,omitempty"`
}

// GMCP payload shapes matching docs/gmcp.md (v1.0.1).
type (
	Vitals struct {
		HP    int `json:"hp"`
		MaxHP int `json:"maxhp"`
		MP    int `json:"mp"`
		MaxMP int `json:"maxmp"`
		MV    int `json:"mv"`
		MaxMV int `json:"maxmv"`
	}
	Status struct {
		Name  string `json:"name"`
		Level int    `json:"level"`
		Race  string `json:"race"`
		Class string `json:"class"`
		Gold  int    `json:"gold"`
	}
	Progression struct {
		Exp       int    `json:"exp"`
		TNL       int    `json:"tnl"`
		BankGold  int    `json:"bank_gold"`
		Alignment int    `json:"alignment"`
		Position  string `json:"position"`
		Fighting  bool   `json:"fighting"`
	}
	Affects struct {
		Affects []string `json:"affects"`
	}
	Combat struct {
		Fighting     bool   `json:"fighting"`
		Target       string `json:"target,omitempty"`
		Condition    string `json:"condition,omitempty"`
		HealthBucket int    `json:"health_bucket,omitempty"`
	}
	ItemEntry struct {
		Name string `json:"name"`
		VNum int    `json:"vnum"`
	}
	RoomInfo struct {
		Num         int            `json:"num"`
		Name        string         `json:"name"`
		Area        string         `json:"area"`
		Environment string         `json:"environment"`
		Exits       map[string]int `json:"exits"`
	}
	RoomPlayer struct {
		Name     string `json:"name"`
		Position string `json:"position"`
		Fighting bool   `json:"fighting"`
	}
	RoomMob struct {
		Name     string `json:"name"`
		Target   string `json:"target"`
		Fighting bool   `json:"fighting"`
	}
	RoomItem struct {
		Name   string `json:"name"`
		Target string `json:"target"`
	}
	RoomEntities struct {
		Num     int          `json:"num"`
		Players []RoomPlayer `json:"players"`
		Mobs    []RoomMob    `json:"mobs"`
		Items   []RoomItem   `json:"items"`
	}
	// SkillEntry is one Char.Skills line: the words the practice list used,
	// never the numeric proficiency behind them.
	SkillEntry struct {
		Name        string `json:"name"`
		Proficiency string `json:"proficiency"`
		Cost        int    `json:"cost,omitempty"`
		CostUnit    string `json:"cost_unit,omitempty"`
	}
	Skills struct {
		Practices int          `json:"practices"`
		Kind      string       `json:"kind"`
		Skills    []SkillEntry `json:"skills"`
	}
	// RoomDoor is the last state a Room.Door event reported for one exit of
	// the tracked room. Name is empty when the game's text named no door.
	RoomDoor struct {
		Name  string `json:"name,omitempty"`
		State string `json:"state"`
	}
	// RoomDoors are the doors reported for room Num, keyed by direction.
	RoomDoors struct {
		Num   int                 `json:"num"`
		Doors map[string]RoomDoor `json:"doors"`
	}
	// RoomDoorEvent is the Room.Door event payload.
	RoomDoorEvent struct {
		Num   int    `json:"num"`
		Dir   string `json:"dir,omitempty"`
		Name  string `json:"name,omitempty"`
		State string `json:"state"`
	}
	GroupMember struct {
		Name     string `json:"name"`
		Level    int    `json:"level"`
		Class    string `json:"class"`
		HP       int    `json:"hp"`
		MaxHP    int    `json:"maxhp"`
		MP       int    `json:"mp"`
		MaxMP    int    `json:"maxmp"`
		MV       int    `json:"mv"`
		MaxMV    int    `json:"maxmv"`
		Leader   bool   `json:"leader"`
		SameRoom bool   `json:"same_room"`
	}
	GroupInfo struct {
		Grouped bool          `json:"grouped"`
		Leader  string        `json:"leader,omitempty"`
		Members []GroupMember `json:"members"`
	}
	WorldTime struct {
		Hour     int    `json:"hour"`
		Day      int    `json:"day"`
		Month    int    `json:"month"`
		Year     int    `json:"year"`
		Sunlight string `json:"sunlight"`
		Sky      string `json:"sky,omitempty"`
	}
	ChannelText struct {
		Channel string `json:"channel"`
		Talker  string `json:"talker"`
		Text    string `json:"text"`
	}
)

// StateSnapshot is the client's complete freshness-annotated GMCP state.
type StateSnapshot struct {
	Connected   bool                          `json:"connected"`
	GMCP        bool                          `json:"gmcp_enabled"`
	EOR         bool                          `json:"eor_enabled"`
	Vitals      Tracked[Vitals]               `json:"vitals"`
	Status      Tracked[Status]               `json:"status"`
	Progression Tracked[Progression]          `json:"progression"`
	Affects     Tracked[Affects]              `json:"affects"`
	Combat      Tracked[Combat]               `json:"combat"`
	Skills      Tracked[Skills]               `json:"skills"`
	Inventory   Tracked[[]ItemEntry]          `json:"inventory"`
	Equipment   Tracked[map[string]ItemEntry] `json:"equipment"`
	Room        Tracked[RoomInfo]             `json:"room"`
	Doors       Tracked[RoomDoors]            `json:"doors"`
	Entities    Tracked[RoomEntities]         `json:"entities"`
	Group       Tracked[GroupInfo]            `json:"group"`
	WorldTime   Tracked[WorldTime]            `json:"world_time"`
}

// EventKind categorizes entries in the monotonic session event buffer.
type EventKind string

const (
	EventText       EventKind = "text"
	EventPrompt     EventKind = "prompt"
	EventGMCP       EventKind = "gmcp"
	EventChannel    EventKind = "channel"
	EventDisconnect EventKind = "disconnect"
)

// Event is one timestamped, monotonically sequenced observation from the game.
type Event struct {
	Seq       uint64     `json:"seq"`
	Timestamp time.Time  `json:"ts"`
	Kind      EventKind  `json:"kind"`
	Text      string     `json:"text,omitempty"`
	Package   string     `json:"package,omitempty"`
	Channel   string     `json:"channel,omitempty"`
	Talker    string     `json:"talker,omitempty"`
	Help      *HelpReply `json:"help,omitempty"`
}

// HelpReply mirrors the displayed portion of one successful help lookup.
type HelpReply struct {
	Topic string `json:"topic"`
	Text  string `json:"text"`
	More  bool   `json:"more"`
}

// ObserveResult is returned by Observe and Wait.
type ObserveResult struct {
	SessionID      string        `json:"session_id"`
	Seq            uint64        `json:"seq"`
	Text           string        `json:"text"`
	State          StateSnapshot `json:"state"`
	Events         []Event       `json:"events"`
	PromptReceived bool          `json:"prompt_received"`
}

// CommandResult is returned by SendCommand.
type CommandResult struct {
	SessionID      string        `json:"session_id"`
	Command        string        `json:"command"`
	Seq            uint64        `json:"seq"`
	Text           string        `json:"text"`
	State          StateSnapshot `json:"state"`
	Events         []Event       `json:"events"`
	PromptReceived bool          `json:"prompt_received"`
}

// MarshalJSON preserves observed-empty slices and maps (such as known empty
// inventory [] and worn equipment {}) while omitting value when the bucket is
// unknown (Known == false) or holds a nil collection/pointer (R4/R5c).
// Keeping omitempty on Tracked.Value's struct tag ensures MCP JSON Schema
// inference continues to mark value optional so omitted unknown/nil values
// validate cleanly.
func (t Tracked[T]) MarshalJSON() ([]byte, error) {
	if !t.Known || isNilTrackedValue(t.Value) {
		return json.Marshal(struct {
			Known bool   `json:"known"`
			Fresh bool   `json:"fresh"`
			Seq   uint64 `json:"seq,omitempty"`
		}{
			Known: t.Known,
			Fresh: t.Fresh,
			Seq:   t.Seq,
		})
	}
	return json.Marshal(struct {
		Known bool   `json:"known"`
		Fresh bool   `json:"fresh"`
		Seq   uint64 `json:"seq,omitempty"`
		Value T      `json:"value"`
	}{
		Known: t.Known,
		Fresh: t.Fresh,
		Seq:   t.Seq,
		Value: t.Value,
	})
}

func isNilTrackedValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface, reflect.Chan, reflect.Func:
		return rv.IsNil()
	default:
		return false
	}
}

// MarshalJSON methods below guarantee that zero-value slices and maps inside
// known struct payloads serialize as JSON arrays ([]) and objects ({}) rather
// than null, so MCP structured output always satisfies the generated JSON Schema.

// MarshalJSON ensures Affects always serializes as a JSON array.
func (a Affects) MarshalJSON() ([]byte, error) {
	type alias Affects
	out := alias(a)
	if out.Affects == nil {
		out.Affects = []string{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Exits always serializes as a JSON object.
func (r RoomInfo) MarshalJSON() ([]byte, error) {
	type alias RoomInfo
	out := alias(r)
	if out.Exits == nil {
		out.Exits = map[string]int{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Skills always serializes as a JSON array.
func (s Skills) MarshalJSON() ([]byte, error) {
	type alias Skills
	out := alias(s)
	if out.Skills == nil {
		out.Skills = []SkillEntry{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Doors always serializes as a JSON object.
func (r RoomDoors) MarshalJSON() ([]byte, error) {
	type alias RoomDoors
	out := alias(r)
	if out.Doors == nil {
		out.Doors = map[string]RoomDoor{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Players, Mobs, and Items always serialize as JSON arrays.
func (e RoomEntities) MarshalJSON() ([]byte, error) {
	type alias RoomEntities
	out := alias(e)
	if out.Players == nil {
		out.Players = []RoomPlayer{}
	}
	if out.Mobs == nil {
		out.Mobs = []RoomMob{}
	}
	if out.Items == nil {
		out.Items = []RoomItem{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Members always serializes as a JSON array.
func (g GroupInfo) MarshalJSON() ([]byte, error) {
	type alias GroupInfo
	out := alias(g)
	if out.Members == nil {
		out.Members = []GroupMember{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Events always serializes as a JSON array.
func (o ObserveResult) MarshalJSON() ([]byte, error) {
	type alias ObserveResult
	out := alias(o)
	if out.Events == nil {
		out.Events = []Event{}
	}
	return json.Marshal(out)
}

// MarshalJSON ensures Events always serializes as a JSON array.
func (c CommandResult) MarshalJSON() ([]byte, error) {
	type alias CommandResult
	out := alias(c)
	if out.Events == nil {
		out.Events = []Event{}
	}
	return json.Marshal(out)
}
