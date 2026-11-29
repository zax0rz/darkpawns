package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
)

func TestCmdReturnMatchesCSwitchedBodyMessage(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "Switched", 1001, true)
	original := makeTestSession(t, m, "Wizard", 1001, true)
	s.isSwitched = true
	s.switchedOriginal = original.player

	if err := cmdReturn(s, nil); err != nil {
		t.Fatal(err)
	}
	if got := readMsgText(t, s); got != "You return to your original body.\r\n" {
		t.Fatalf("return output = %q", got)
	}
}

func TestCmdReturnMatchesCSwitchedBodyState(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "Switched", 1001, true)
	original := game.NewPlayer(2, "Wizard", 1001)
	s.isSwitched = true
	s.switchedOriginal = original

	if err := cmdReturn(s, nil); err != nil {
		t.Fatal(err)
	}
	if s.player != original {
		t.Fatal("return did not restore the original player")
	}
	if s.isSwitched || s.switchedOriginal != nil {
		t.Fatalf("switched state not cleared: switched=%v original=%p", s.isSwitched, s.switchedOriginal)
	}
}

func TestGetEffectiveLevelReadsLiveSwitchedOriginalLevel(t *testing.T) {
	m := makeTestManagerWithMobs(t)
	s := makeCommandTestSession(t, m, "Wizard", LVL_IMMORT, 1001)
	registerInWorld(t, s)
	mob := registerMob(t, m, 2001, 1001)
	keyword := strings.Fields(mob.Proto().Keywords)[0]
	if err := cmdSwitch(s, []string{keyword}); err != nil {
		t.Fatalf("cmdSwitch returned error: %v", err)
	}
	if !s.isSwitched || s.switchedOriginal == nil {
		t.Fatalf("cmdSwitch did not switch into mob %q: %q", keyword, readMsgText(t, s))
	}
	if got := getEffectiveLevel(s); got != LVL_IMMORT {
		t.Fatalf("initial effective level = %d, want %d", got, LVL_IMMORT)
	}

	// Advancing the original body while switched must update effective level live
	// (C reads GET_LEVEL(d->original) dynamically, not a cached switch-time snapshot).
	s.switchedOriginal.SetLevel(LVL_IMPL)
	if got := getEffectiveLevel(s); got != LVL_IMPL {
		t.Fatalf("effective level after advancing original = %d, want %d", got, LVL_IMPL)
	}
}

func TestCmdReturnWithoutOriginalBodyIsSilent(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "Mortal", 1001, true)

	if err := cmdReturn(s, []string{"ignored"}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-s.send:
		t.Fatalf("return without switched body emitted %q", string(msg))
	default:
	}
}
