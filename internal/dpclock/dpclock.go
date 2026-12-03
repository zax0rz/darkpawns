// Package dpclock exposes the deterministic-clock feature gate shared by the
// server's real-time game-state drivers.
package dpclock

import "os"

const (
	// PulseStateMenu and PulseStateOther describe the descriptor state after a
	// DP_CLOCK pulse batch. PulseStateAck closes the boundary marker.
	PulseStateMenu  = "DP_CLOCK_STATE=CON_MENU"
	PulseStateOther = "DP_CLOCK_STATE=NOT_CON_MENU"
	PulseStateAck   = "DP_CLOCK_STATE_ACK"
)

// Frozen reports whether wall-clock-driven game pulses must remain stopped.
// Presence, rather than value, mirrors C's getenv("DP_CLOCK") seam.
func Frozen() bool {
	_, ok := os.LookupEnv("DP_CLOCK")
	return ok
}
