package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// Stream stat surfaces (mudcast_stats.go): the stream's score, prompt and
// equipment are built from the same typed fields the game prints, never from
// the player's output, and the body gate keeps another body out.

// scoreFixture is TestCmdScoreFixedFixtureGolden's character, with the
// optional lines switched on and wealth that must stay in score_full.
func scoreFixture(t *testing.T, m *Manager) *Session {
	t.Helper()
	s := makeTestSession(t, m, "Scoretest", 1001, true)
	p := s.player
	p.Class = game.ClassWarrior
	p.Race = game.RaceHuman
	p.Title = "the Warrior"
	p.Hometown = 1
	p.Level = 1
	p.Exp = 1
	p.Health = 22
	p.MaxHealth = 22
	p.Mana = 100
	p.MaxMana = 100
	p.Move = 85
	p.MaxMove = 85
	p.Alignment = 0
	p.AC = 100
	p.Gold = 123
	p.BankGold = 456
	p.Position = game.PosStanding
	p.Hunger = 36
	p.Thirst = 36
	p.Drunk = 20
	p.Birth = time.Now().Unix()
	p.ConnectedAt = time.Now()
	p.PlayedDuration = 0
	p.SetPLRFlag(game.PlrChosen)
	p.Flags |= 1 << uint(game.PrfSummonable)
	return s
}

// normalizeScoreLines is the player's score as the stream's line set: the
// game's bare "\n\r" and its unterminated odd spell column become CRLF, and
// the fixed-width column padding is trimmed. The rank line is dropped: the
// stream leaves out the player-authored title.
func normalizeScoreLines(text string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\n\r", "\r\n"), "\r\n") {
		if line = strings.TrimRight(line, " "); line != "" && !strings.HasPrefix(line, "This ranks you as ") {
			out = append(out, line)
		}
	}
	return out
}

// TestMUDcastStatsScoreMatchesPlayerScore: with every category on, the
// stream's score is the player's score, line for line, except the title.
func TestMUDcastStatsScoreMatchesPlayerScore(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	if err := cmdScore(s); err != nil {
		t.Fatal(err)
	}
	player := normalizeScoreLines(readSessionText(t, s))

	var stream []string
	for _, ev := range mudcastStatsScoreEvents(s, s.player) {
		stream = append(stream, normalizeScoreLines(ev.text)...)
	}
	if strings.Join(stream, "\n") != strings.Join(player, "\n") {
		t.Fatalf("stream score differs from the player's\n--- stream ---\n%s\n--- player ---\n%s",
			strings.Join(stream, "\n"), strings.Join(player, "\n"))
	}
	if len(stream) == 0 || stream[0] != "Scoretest                           Age: 17 years (It's your birthday today.)" {
		t.Fatalf("fixture did not reach the score lines: %q", stream)
	}
}

// TestMUDcastStatsScoreSplit: wealth sits in score_full alone and in the
// game's position; the standard score never carries it. Reverting the split
// (one category) or moving the coins line fails this.
func TestMUDcastStatsScoreSplit(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	events := mudcastStatsScoreEvents(s, s.player)

	var std, full []string
	for _, ev := range events {
		if ev.category == MUDcastEventScoreFull {
			full = append(full, ev.text)
			continue
		}
		if ev.category != MUDcastEventScore {
			t.Fatalf("category %q is not a score category", ev.category)
		}
		std = append(std, ev.text)
	}
	if got, want := strings.Join(full, ""), "Coins carried: 123 gold coins    Coins in bank: 456 gold coins\r\n"; got != want {
		t.Fatalf("score_full = %q, want %q", got, want)
	}
	for _, secret := range []string{"123", "456", "Coins"} {
		if strings.Contains(strings.Join(std, ""), secret) {
			t.Fatalf("standard score carries %q:\n%s", secret, strings.Join(std, ""))
		}
	}
	// Game order: the wealth block follows Experience and precedes Kills.
	var order []string
	for _, ev := range events {
		order = append(order, strings.SplitN(ev.text, ":", 2)[0])
	}
	joined := strings.Join(order, "|")
	if !strings.Contains(joined, "Experience|Coins carried|Kills") {
		t.Fatalf("blocks are not in game order: %s", joined)
	}
	// Nothing free-form: the title is not streamed.
	if strings.Contains(strings.Join(std, ""), "the Warrior") {
		t.Fatalf("player-authored title reached the stream")
	}
}

// TestMUDcastStatsCategoryNames: the stat surfaces name the policy lane's
// exact categories, so a renamed constant on either side fails here.
func TestMUDcastStatsCategoryNames(t *testing.T) {
	for got, want := range map[string]string{
		mudcastStatsCatScore:     MUDcastEventScore,
		mudcastStatsCatScoreFull: MUDcastEventScoreFull,
		mudcastStatsCatPrompt:    MUDcastEventPrompt,
		mudcastStatsCatEquipment: MUDcastEventEquipment,
	} {
		if got != want {
			t.Fatalf("category %q != policy lane's %q", got, want)
		}
	}
}

// TestMUDcastStatsPromptText: vitals and combat condition in the game's
// own prompt shapes, and never make_prompt's wizinvis, AFK or INACTIVE
// markers. Removing the wizinvis exclusion from the player's prompt text
// cannot change this line, because the line is not built from that text.
func TestMUDcastStatsPromptText(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	p := s.player
	const want = "22H 100M 85V >\r\n"

	p.SetInvisLevel(32)
	if player := s.promptText(); !strings.Contains(player, "i32 ") {
		t.Fatalf("fixture did not reach the wizinvis marker it excludes: %q", player)
	}
	if got := mudcastStatsPromptText(p); got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	p.Flags |= 1<<uint(game.PrfAFK) | 1<<uint(game.PrfInactive)
	if player := s.promptText(); !strings.Contains(player, "INACTIVE") {
		t.Fatalf("fixture did not reach the INACTIVE marker it excludes: %q", player)
	}
	if got := mudcastStatsPromptText(p); got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	for _, marker := range []string{"i32", "AFK", "INACTIVE", "\x1b"} {
		if strings.Contains(want, marker) {
			t.Fatalf("stream prompt carries %q", marker)
		}
	}
}

// TestMUDcastStatsEquipmentText: C's order and labels, the item the player
// can see by its short description, and the game's empty listing.
func TestMUDcastStatsEquipmentText(t *testing.T) {
	if got, want := mudcastStatsEquipmentText(nil), "You are using:\r\n Nothing.\r\n"; got != want {
		t.Fatalf("nil player equipment = %q, want %q", got, want)
	}
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	if got, want := mudcastStatsEquipmentText(s.player), "You are using:\r\n Nothing.\r\n"; got != want {
		t.Fatalf("empty equipment = %q, want %q", got, want)
	}
	// The label is do_equipment's for WEAR_WIELD (src/constants.c, the
	// game layer's cWearWhere[16]); the item is named by its short description.
	sword := &game.ObjectInstance{}
	sword.Runtime.ShortDesc = "a crude sword"
	if err := s.player.Equipment.SetSlot(game.SlotWield, sword); err != nil {
		t.Fatalf("equip: %v", err)
	}
	if got, want := mudcastStatsEquipmentText(s.player),
		"You are using:\r\n<wielded>            a crude sword\r\n"; got != want {
		t.Fatalf("equipment = %q, want %q", got, want)
	}
}

// TestMUDcastStatsOwnBodyGate: no stream, or a switched session, describes
// nothing, whatever the caller passes.
func TestMUDcastStatsOwnBodyGate(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	if s.mudcastStatsOwnBody(s.player) || s.mudcastStatsOwnBody(nil) {
		t.Fatal("a session without a live stream passed the gate")
	}
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	live := startLiveMUDcastPrivacySession(t, hub)
	if !live.mudcastStatsOwnBody(live.player) {
		t.Fatal("own playing character failed the gate")
	}
	// Another body: a mobile the session is switched into, and a foreign player.
	if live.mudcastStatsOwnBody(s.player) {
		t.Fatal("a foreign player passed the gate")
	}
	live.manager.mu.Lock()
	live.isSwitched = true
	live.switchedOriginal = live.player
	live.manager.mu.Unlock()
	if live.mudcastStatsOwnBody(live.player) || live.mudcastStatsOwnBody(nil) {
		t.Fatal("a switched session passed the gate")
	}
	live.manager.mu.Lock()
	live.isSwitched = false
	live.switchedOriginal = nil
	live.manager.mu.Unlock()
	// Gate passed, the lane still decides: a stream started without a
	// sharing object has the zero scope and sends no stat event.
	live.captureMUDcastStatsScore(live.player)
	live.captureMUDcastStatsEquipment(live.player)
	live.captureMUDcastStatsPrompt(live.player)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}

// TestMUDcastStatsLaneEndToEnd: a stream that opted into every stat
// category receives the score blocks and one prompt per flushing prompt
// pass, in game order, and no prompt for a pass that printed nothing.
func TestMUDcastStatsLaneEndToEnd(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	//
	// The scope is the one a pairing freezes from the request narrowed by
	// policy (mudcast_policy.go, tested there). It is set on the live
	// session directly so this test leaves the process-wide policy store
	// alone.
	s := startLiveMUDcastPair(t, hub, 0, `{}`)
	drainQueued(t, s)
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{Combat: true, Prompt: true, Equipment: true, Socials: true, Score: MUDcastScoreFull, Say: MUDcastSayMine}
	s.mudcast.mu.Unlock()

	s.player.Gold = 777
	if err := cmdScore(s); err != nil {
		t.Fatal(err)
	}
	drainQueued(t, s)

	outputs := func(n int) (text string) {
		t.Helper()
		for range n {
			var one string
			if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &one); err != nil {
				t.Fatalf("decode output frame: %v", err)
			}
			text += one
		}
		return text
	}
	// One text per score event; only the full category opted in for wealth.
	got := outputs(len(mudcastStatsScoreEvents(s, s.player)))
	for _, want := range []string{"Hit points: ", "Coins carried: 777 gold coins", "You are standing."} {
		if !strings.Contains(got, want) {
			t.Fatalf("stream score lacks %q:\n%s", want, got)
		}
	}
	// The stream's own score blocks, as the lane paints them.
	// mudcastSanitize removes exactly the lane's colour sequences.
	plain := mudcastSanitize(got)
	for _, ev := range mudcastStatsScoreEvents(s, s.player) {
		for line := range strings.SplitSeq(ev.text, "\r\n") {
			if line != "" && !strings.Contains(plain, line+"\r\n") {
				t.Fatalf("stream lacks score line %q:\n%s", line, plain)
			}
		}
	}

	// A prompt pass that flushed output: exactly one prompt line, the
	// vitals of the same moment, with no wizinvis marker.
	s.notePlayerOutput()
	s.sendPromptNow()
	drainQueued(t, s)
	prompt := outputs(1)
	// The prompt category is not painted (the game shows it unpainted),
	// so the frame is the projection's own bytes, vitals first.
	if want := mudcastStatsPromptText(s.player); prompt != want || !strings.HasPrefix(prompt, "100H ") || !strings.HasSuffix(prompt, " >\r\n") {
		t.Fatalf("prompt frame = %q, want %q", prompt, want)
	}
	// A pass that printed nothing sends no second prompt.
	s.sendPromptNow()
	drainQueued(t, s)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}
