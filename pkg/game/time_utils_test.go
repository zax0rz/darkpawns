package game

import "testing"

func TestAgeUsesConfiguredFixedTime(t *testing.T) {
	previousNow := nowFunc
	t.Cleanup(func() { nowFunc = previousNow })

	birth := int64(1_700_000_000)
	nowFunc = func() int64 { return birth + SECS_PER_MUD_DAY }

	got := Age(birth)
	if got.Year != 17 || got.Month != 0 || got.Day != 1 || got.Hours != 0 {
		t.Fatalf("Age at configured fixed time = %+v, want 17 years, day 1", got)
	}
}

func TestNewPlayerBirthUsesConfiguredFixedTime(t *testing.T) {
	previousNow := nowFunc
	t.Cleanup(func() { nowFunc = previousNow })

	const fixed = int64(1_700_000_000)
	nowFunc = func() int64 { return fixed }

	player := NewPlayer(1, "Fixed", 1001)
	if player.Birth != fixed {
		t.Fatalf("new player birth = %d, want DP_FIXED_TIME %d", player.Birth, fixed)
	}
	if years, months, days, hours := player.GetAgeParts(); years != 17 || months != 0 || days != 0 || hours != 0 {
		t.Fatalf("new player age parts = %d/%d/%d/%d, want 17/0/0/0", years, months, days, hours)
	}
}
