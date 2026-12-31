package main

import (
	"errors"
	"fmt"

	"github.com/zax0rz/darkpawns/pkg/admin"
	"github.com/zax0rz/darkpawns/pkg/session"
)

// mudcastAdminStore is /admin/mudcast's view of the session package's broadcast
// policy. It lives here because pkg/session imports pkg/admin, so neither can
// name the other's policy type the other way round.
type mudcastAdminStore struct{}

var _ admin.MUDcastPolicyStore = mudcastAdminStore{}

// The two policy structs are copied field by field: admin.MUDcastPolicy carries
// a blank schema-tag field, so Go refuses a struct conversion between them.

func (mudcastAdminStore) CurrentMUDcastPolicy() (admin.MUDcastPolicy, error) {
	p := session.CurrentMUDcastPolicy()
	return admin.MUDcastPolicy{
		Enabled:   p.Enabled,
		DelaySec:  p.DelaySec,
		Combat:    p.Combat,
		Prompt:    p.Prompt,
		Equipment: p.Equipment,
		Socials:   p.Socials,
		Score:     p.Score,
		Say:       p.Say,
		Channels:  p.Channels,
		Inventory: p.Inventory,
		Consume:   p.Consume,
		Movement:  p.Movement,
		Trade:     p.Trade,
		Autoloot:  p.Autoloot,
	}, nil
}

// SaveMUDcastPolicy wraps the session sentinels in admin's, which is how the
// handler picks a status. Any other error stays unclassified (a 500).
func (mudcastAdminStore) SaveMUDcastPolicy(p admin.MUDcastPolicy) error {
	err := session.SaveMUDcastPolicy(session.MUDcastPolicy{
		Enabled:   p.Enabled,
		DelaySec:  p.DelaySec,
		Combat:    p.Combat,
		Prompt:    p.Prompt,
		Equipment: p.Equipment,
		Socials:   p.Socials,
		Score:     p.Score,
		Say:       p.Say,
		Channels:  p.Channels,
		Inventory: p.Inventory,
		Consume:   p.Consume,
		Movement:  p.Movement,
		Trade:     p.Trade,
		Autoloot:  p.Autoloot,
	})
	switch {
	case errors.Is(err, session.ErrMUDcastPolicyBusy):
		return fmt.Errorf("%w: %w", admin.ErrMUDcastPolicyBusy, err)
	case errors.Is(err, session.ErrMUDcastPolicyInvalid):
		return fmt.Errorf("%w: %w", admin.ErrMUDcastPolicyInvalid, err)
	case errors.Is(err, session.ErrMUDcastPolicyUnconfigured):
		return fmt.Errorf("%w: %w", admin.ErrMUDcastPolicyUnavailable, err)
	}
	return err
}

func (mudcastAdminStore) MUDcastCounts() (live int, pairing int) { return session.MUDcastCounts() }

func (mudcastAdminStore) MUDcastConfigured() bool { return session.MUDcastConfigured() }
