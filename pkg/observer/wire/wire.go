// Package wire defines Observer v1. Coordinates are relative to one server run.
// Optional data is absent rather than reconstructed from later frames.
package wire

const Version = 1

type Hello struct {
	Version    int
	Run, Build string
}

type (
	Rights  struct{ Roster, Live, History, Export bool }
	Session struct {
		ID, Name             string
		First, Last, Updated int64
		Ended, Linkless      bool
		Rights               Rights
	}
)

type (
	Roster struct {
		Hello    Hello
		Sessions []Session
	}
	Page struct {
		Session Session
		Events  []Event
	}
	Vitals struct{ HP, MaxHP, Mana, MaxMana, Move, MaxMove int }
	Sheet  struct {
		Vitals                                   *Vitals
		Level, XP, Gold, Wimpy                   int
		Race, Class, Position, Target            string
		Room                                     string
		Exits                                    []string
		Inventory, Equipment, Abilities, Effects []string
		Practice                                 string
		// Party is an opaque join key, never the identity of an unseen character.
		Party string
	}
)

type Decision struct {
	Goal, Policy, Choice, Model string
	Options                     []string
	Confidence                  *float64
	Escalate                    *bool
}
type Event struct {
	ID                 int64
	At                 int64 // UTC Unix milliseconds, 0 when there is no wall-clock sample
	Tick               int64 // microseconds since run start; not comparable between runs
	Pulse              int64
	Kind, Source, Text string
	// SheetID is the original full sheet when a live snapshot also contains a later vital sample.
	SheetID  int64     `json:",omitempty"`
	State    *Sheet    `json:",omitempty"`
	Vitals   *Vitals   `json:",omitempty"`
	Decision *Decision `json:",omitempty"`
	// Ref retains the upstream ordinal on imports.
	Ref string `json:",omitempty"`
}
