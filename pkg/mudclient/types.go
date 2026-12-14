// Package mudclient implements an ordinary mortal Dark Pawns client speaking
// plain telnet (with optional TLS), EOR prompt marking, and v1.0.1 GMCP.
//
// It is designed as a shared client library for cmd/dp-play-mcp, Pawn, and
// evaluation harnesses: zero privileged access to server internals, explicit
// state freshness and staleness invalidation, monotonic event sequencing,
// multiplay session management, and opt-in JSONL trajectory recording.
package mudclient

import "time"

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
	Inventory   Tracked[[]ItemEntry]          `json:"inventory"`
	Equipment   Tracked[map[string]ItemEntry] `json:"equipment"`
	Room        Tracked[RoomInfo]             `json:"room"`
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
	Seq       uint64    `json:"seq"`
	Timestamp time.Time `json:"ts"`
	Kind      EventKind `json:"kind"`
	Text      string    `json:"text,omitempty"`
	Package   string    `json:"package,omitempty"`
	Channel   string    `json:"channel,omitempty"`
	Talker    string    `json:"talker,omitempty"`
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
