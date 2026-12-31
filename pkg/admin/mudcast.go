package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/zax0rz/darkpawns/pkg/audit"
	"github.com/zax0rz/darkpawns/pkg/db"
)

// MUDcastPolicy is what a player's own broadcast may include: one decision
// per category, and nothing but flags, integers and enums. There is no
// free-text field to accept, store, return or audit.
//
// It is the admin wire twin of the session package's policy struct (same Go
// field names, same snake_case JSON). pkg/session imports this package
// (wiz_system.go reads ProcessStartTime), so the dependency never runs the
// other way; see cmd/server/mudcast_admin.go for the seam.
type MUDcastPolicy struct {
	Enabled   bool   `json:"enabled"`
	DelaySec  int    `json:"delay_sec" minimum:"0" maximum:"3600"`
	Combat    bool   `json:"combat"`
	Prompt    bool   `json:"prompt"`
	Equipment bool   `json:"equipment"`
	Socials   bool   `json:"socials"`
	Score     string `json:"score" enum:"off,standard,full"`
	Say       string `json:"say" enum:"off,mine,everyone"`
	Channels  bool   `json:"channels"`
	// Inventory is the broadcaster's carried items by name, when they check
	// (pkg/session/mudcast_inventory.go). Required like every field: a
	// console built before it existed sends a body without the key, and that
	// is refused rather than read as a change.
	Inventory bool `json:"inventory"`
	// The everyday categories (pkg/session/mudcast_everyday.go), off in the
	// server's first-run settings and required here for the same reason.
	Consume  bool `json:"consume"`
	Movement bool `json:"movement"`
	Trade    bool `json:"trade"`
	Autoloot bool `json:"autoloot"`

	// The blank field is Huma's struct-level tag: a body carrying any other
	// key is refused. It states what this registry also defaults to, so the
	// PUT cannot be used to push arbitrary text even if that default moves.
	_ struct{} `json:"-" additionalProperties:"false"`
}

// MUDcastView is the body of both /admin/mudcast operations.
type MUDcastView struct {
	Policy  MUDcastPolicy `json:"policy"`
	Live    int           `json:"live"`
	Pairing int           `json:"pairing"`
	// Configured reports whether the server has a MUDcast hub. Until it
	// does, nobody can broadcast whatever the policy says.
	Configured bool `json:"configured"`
}

// MUDcastPolicyStore is the narrow seam between the console and the session
// package's broadcast policy: the current policy, the store's own save (the
// authority on the environment's delay floor and on refusing a change while
// a stream is pending or live, races included), and the two status reads.
type MUDcastPolicyStore interface {
	CurrentMUDcastPolicy() (MUDcastPolicy, error)
	SaveMUDcastPolicy(MUDcastPolicy) error
	MUDcastCounts() (live int, pairing int)
	MUDcastConfigured() bool
}

// Sentinel errors a store wraps so the operation can answer with the right
// status. An unclassified error is a 500 with a fixed message.
var (
	ErrMUDcastPolicyBusy        = errors.New("MUDcast policy is locked while a stream is pending or live")
	ErrMUDcastPolicyInvalid     = errors.New("MUDcast policy rejected")
	ErrMUDcastPolicyUnavailable = errors.New("MUDcast policy storage unavailable")
)

// WithMUDcastPolicy supplies the broadcast policy store behind /admin/mudcast.
// Without it both operations answer 503.
func WithMUDcastPolicy(store MUDcastPolicyStore) RouterOption {
	return func(c *routerConfig) { c.mudcast = store }
}

func registerMUDcast(api huma.API, database *db.DB, logger *audit.AuditLogger, store MUDcastPolicyStore) {
	gate := staffAdminGate(database, "Broadcast settings require HIGOD")
	type mudcastOutput struct{ Body MUDcastView }
	unavailable := func() error {
		return huma.Error503ServiceUnavailable("MUDcast unavailable on this server")
	}
	locked := func() error {
		return huma.Error409Conflict("Stop pending and live MUDcast streams before changing broadcast settings")
	}
	snapshot := func() (*mudcastOutput, error) {
		policy, err := store.CurrentMUDcastPolicy()
		if err != nil {
			return nil, mudcastError(err)
		}
		live, pairing := store.MUDcastCounts()
		return &mudcastOutput{Body: MUDcastView{Policy: policy, Live: live, Pairing: pairing, Configured: store.MUDcastConfigured()}}, nil
	}
	huma.Register(api, huma.Operation{OperationID: "get-mudcast-policy", Method: http.MethodGet, Path: "/admin/mudcast", Summary: "Read the MUDcast broadcast policy and stream counts (HIGOD)", Middlewares: huma.Middlewares{gate}}, func(_ context.Context, _ *struct{}) (*mudcastOutput, error) {
		if store == nil {
			return nil, unavailable()
		}
		return snapshot()
	})
	// The body is the policy object itself. Huma refuses a missing field, an
	// unknown key, a value outside its enum and a delay outside 0..3600
	// before this runs, so the store and the audit trail only ever see the
	// fourteen contract fields. A refusal shows the submitting admin their own
	// rejected value, as every typed operation here does; nothing is stored.
	huma.Register(api, huma.Operation{OperationID: "save-mudcast-policy", Method: http.MethodPut, Path: "/admin/mudcast", Summary: "Set what a player's broadcast may include (HIGOD)", MaxBodyBytes: 1024, Middlewares: huma.Middlewares{gate}}, func(ctx context.Context, in *struct{ Body MUDcastPolicy }) (*mudcastOutput, error) {
		if store == nil {
			return nil, unavailable()
		}
		refuseLocked := func() error {
			auditAdmin(ctx, logger, "mudcast.policy.save", "refused: a stream is pending or live", false)
			return locked()
		}
		if live, pairing := store.MUDcastCounts(); live > 0 || pairing > 0 {
			return nil, refuseLocked()
		}
		// The store is the authority on the lock: Save repeats the check under
		// its own lock, so a stream that starts between the count above and
		// here is still refused there. Such a stream is visible now too, so
		// the answer stays the actionable one even when the store's error is
		// not one of ours.
		if err := store.SaveMUDcastPolicy(in.Body); err != nil {
			if live, pairing := store.MUDcastCounts(); live > 0 || pairing > 0 {
				return nil, refuseLocked()
			}
			auditAdmin(ctx, logger, "mudcast.policy.save", "refused: the policy store rejected the change", false)
			return nil, mudcastError(err)
		}
		auditAdmin(ctx, logger, "mudcast.policy.save", mudcastPolicySummary(in.Body), true)
		// Answer from the store, not from the request: what was saved is
		// what the next stream gets.
		return snapshot()
	})
}

// mudcastPolicySummary is the audit detail: the fourteen validated fields,
// none of which can carry text.
func mudcastPolicySummary(p MUDcastPolicy) string {
	return fmt.Sprintf("enabled=%t delay_sec=%d combat=%t prompt=%t equipment=%t socials=%t score=%s say=%s channels=%t inventory=%t consume=%t movement=%t trade=%t autoloot=%t",
		p.Enabled, p.DelaySec, p.Combat, p.Prompt, p.Equipment, p.Socials, p.Score, p.Say, p.Channels, p.Inventory, p.Consume, p.Movement, p.Trade, p.Autoloot)
}

func mudcastError(err error) error {
	switch {
	case errors.Is(err, ErrMUDcastPolicyBusy):
		return huma.Error409Conflict("Stop pending and live MUDcast streams before changing broadcast settings")
	case errors.Is(err, ErrMUDcastPolicyInvalid):
		return huma.Error422UnprocessableEntity("Broadcast settings rejected: a value is outside its allowed range")
	case errors.Is(err, ErrMUDcastPolicyUnavailable):
		return huma.Error503ServiceUnavailable("Broadcast settings are unavailable on this server")
	default:
		// The store's own text (a path, a driver error) stays in the log.
		slog.Error("MUDcast policy store failed", "error", err)
		return huma.Error500InternalServerError("Could not read or save broadcast settings")
	}
}
