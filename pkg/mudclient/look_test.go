package mudclient

import "testing"

// Only a bare look redraws the room (do_look, src/act.informative.c:1124).
// Looking at something sends no Room.Info, so marking the room stale for it
// would leave the client without a current room although nobody moved.
func TestOnlyABareLookMayRedrawTheRoom(t *testing.T) {
	for cmd, want := range map[string]bool{
		"look": true, " LOOK ": true, "l": true, "north": true, "n": true, "flee": true,
		"look north": false, "l n": false, "look at guard": false, "look in pack": false, "practice": false, "": false,
	} {
		if got := mayChangeRoomView(cmd); got != want {
			t.Errorf("mayChangeRoomView(%q) = %v, want %v", cmd, got, want)
		}
	}
}
