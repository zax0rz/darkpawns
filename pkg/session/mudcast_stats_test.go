package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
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
		mudcastStatsCatInventory: MUDcastEventInventory,
	} {
		if got != want {
			t.Fatalf("category %q != policy lane's %q", got, want)
		}
	}
}

// TestMUDcastStyledPromptOmitsStaffAndStatusMarkers: vitals and combat
// condition in the game's own prompt shapes, and never make_prompt's
// wizinvis, AFK or INACTIVE markers. Removing the wizinvis exclusion from
// the player's prompt text cannot change this line, because the line is not
// built from that text.
func TestMUDcastStyledPromptOmitsStaffAndStatusMarkers(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	p := s.player
	const want = "\r\n22H 100M 85V > \r\n"

	p.SetInvisLevel(32)
	if player := s.promptText(); !strings.Contains(player, "i32 ") {
		t.Fatalf("fixture did not reach the wizinvis marker it excludes: %q", player)
	}
	styled := mudcastStatsPromptStyled(p, true).text
	if got := mudcastSanitize(styled); got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	p.Flags |= 1<<uint(game.PrfAFK) | 1<<uint(game.PrfInactive)
	if player := s.promptText(); !strings.Contains(player, "INACTIVE") {
		t.Fatalf("fixture did not reach the INACTIVE marker it excludes: %q", player)
	}
	if got := mudcastSanitize(mudcastStatsPromptStyled(p, true).text); got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	// The styled line keeps its colour and loses every marker.
	for _, marker := range []string{"i32", "AFK", "INACTIVE"} {
		if strings.Contains(styled, marker) {
			t.Fatalf("stream prompt carries %q: %q", marker, styled)
		}
	}
	// 22 of 22 is green by make_prompt's thresholds (comm.c:1088-1090).
	if !strings.Contains(styled, "\x1b[32m22\x1b[0mH \x1b[32m100\x1b[0mM \x1b[32m85\x1b[0mV > \r\n") || !mudcastTrustedStreamText(styled) {
		t.Fatalf("stream prompt is not the game's own colour on the vitals: %q", styled)
	}
}

// withoutGlowInk is withoutInk for an equipment frame, whose glow words may
// also be blue or white.
func withoutGlowInk(s string) string {
	return withoutInk(strings.NewReplacer(screen.KBLU, "", screen.KWHT, "").Replace(s))
}

// equipmentFrame is the stream's equipment frame for the plain listing: the
// same bytes, with the glow words alone in show_obj_to_char's colours and reset
// before the closing paren (mudcastStatsEquipmentStyled).
func equipmentFrame(text string) string {
	return strings.NewReplacer(
		"(blue glow)", "("+screen.KBLU+"blue glow"+screen.KNRM+")",
		"(yellow glow)", "("+screen.KYEL+"yellow glow"+screen.KNRM+")",
		"(glowing)", "("+screen.KWHT+"glowing"+screen.KNRM+")",
	).Replace(text)
}

// TestMUDcastStatsEquipmentText: C's order, labels and spacing, the item the
// player can see named by its prototype's short description, and the game's
// empty listing with its leading space. The styled frame keeps every byte
// but the colour. A name written into the instance at run time is not the
// stream's name (mudcast_equipment_name_test.go).
func TestMUDcastStatsEquipmentText(t *testing.T) {
	const empty = "You are using:\r\n Nothing.\r\n"
	if got, want := mudcastStatsEquipmentText(nil), empty; got != want {
		t.Fatalf("nil player equipment = %q, want %q", got, want)
	}
	if got, want := mudcastStatsEquipmentStyled(nil).text, equipmentFrame(empty); got != want {
		t.Fatalf("nil player equipment frame = %q, want %q", got, want)
	}
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	if got, want := mudcastStatsEquipmentText(s.player), empty; got != want {
		t.Fatalf("empty equipment = %q, want %q", got, want)
	}
	if got, want := mudcastStatsEquipmentStyled(s.player).text, equipmentFrame(empty); got != want {
		t.Fatalf("empty equipment frame = %q, want %q", got, want)
	}

	// The label is do_equipment's for WEAR_WIELD (src/constants.c, the
	// game layer's cWearWhere[16]); the item is named by its prototype's
	// short description.
	sword := game.NewObjectInstance(&parser.Obj{VNum: 99001, Keywords: "sword", ShortDesc: "a crude sword"}, -1)
	if err := s.player.Equipment.SetSlot(game.SlotWield, sword); err != nil {
		t.Fatalf("equip: %v", err)
	}
	const worn = "You are using:\r\n<wielded>            a crude sword\r\n"
	if got, want := mudcastStatsEquipmentText(s.player), worn; got != want {
		t.Fatalf("equipment = %q, want %q", got, want)
	}
	if got, want := mudcastStatsEquipmentStyled(s.player).text, equipmentFrame(worn); got != want {
		t.Fatalf("equipment frame = %q, want %q", got, want)
	}

	// An item the player cannot see is the game's "Something.".
	veiled := game.NewObjectInstance(&parser.Obj{VNum: 99002, Keywords: "veil", ShortDesc: "a veiled cap", ExtraFlags: [4]int{inventoryFixtureInvisible}}, -1)
	if err := s.player.Equipment.SetSlot(game.SlotHead, veiled); err != nil {
		t.Fatalf("equip: %v", err)
	}
	if game.ChCanSeeObj(s.player, veiled) {
		t.Fatal("fixture: the player can see the item meant to be invisible")
	}
	if got, want := mudcastStatsEquipmentText(s.player),
		"You are using:\r\n<worn on head>       Something.\r\n<wielded>            a crude sword\r\n"; got != want {
		t.Fatalf("equipment with an unseen item = %q, want %q", got, want)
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
	live.captureMUDcastStatsPrompt(live.player, true)
	live.captureMUDcastStatsInventory(live.player)
	// The everyday lanes sit on the same gate (mudcastEverydayOffered), so
	// the same bodies offer nothing: not a foreign player's act, not a
	// switched session's, not nobody's, and with the zero scope not the
	// own character's either, whichever lane it comes through.
	bread := game.NewObjectInstance(&parser.Obj{VNum: 3001, Keywords: "bread", ShortDesc: "a loaf of bread"}, -1)
	o := gmcpObserver{m: live.manager}
	for _, body := range []*game.Player{s.player, nil, live.player} {
		o.ItemConsumed(body, game.ConsumeEat, bread)
		o.MoveBlocked(body, "n", game.MoveBlockedNoWay)
		o.DoorMet(body, 1001, "e", game.DoorStateClosed)
		o.ItemAutoLooted(body, bread)
		live.captureMUDcastConsume(body, game.ConsumeEat, bread)
		live.captureMUDcastMoveBlocked(body, "n", game.MoveBlockedNoWay)
		live.captureMUDcastDoor(body, 1001, "e", game.DoorStateClosed)
		live.captureMUDcastPurchase(body, 1, bread)
		live.captureMUDcastShopList(body, []*game.ObjectInstance{bread})
		live.captureMUDcastAutoLoot(body, bread)
	}
	// A switched session is not playing its own character.
	live.manager.mu.Lock()
	live.isSwitched = true
	live.switchedOriginal = live.player
	live.manager.mu.Unlock()
	o.ItemConsumed(live.player, game.ConsumeEat, bread)
	live.captureMUDcastConsume(live.player, game.ConsumeEat, bread)
	live.captureMUDcastPurchase(live.player, 1, bread)
	live.manager.mu.Lock()
	live.isSwitched = false
	live.switchedOriginal = nil
	live.manager.mu.Unlock()
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// Gate passed and the prompt category granted: the stat surface is
	// published, so the silence above was the scope and not a broken lane.
	live.mudcast.mu.Lock()
	live.mudcast.sharing.Prompt = true
	live.mudcast.mu.Unlock()
	live.captureMUDcastStatsPrompt(live.player, true)
	if got, want := waitMUDcastOutput(t, hub), mudcastStatsPromptStyled(live.player, true).text; got != want {
		t.Fatalf("granted prompt frame = %q, want %q", got, want)
	}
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
	s.mudcast.sharing = MUDcastSharing{Combat: true, Prompt: true, Equipment: true, Inventory: true, Socials: true, Score: MUDcastScoreFull, Say: MUDcastSayMine}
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

	// A prompt pass that flushed output: exactly one frame, the styled
	// projection's own bytes — the game's blank line, then the vitals in
	// the game's colours — with no wizinvis marker.
	s.notePlayerOutput()
	s.sendPromptNow()
	drainQueued(t, s)
	prompt := outputs(1)
	if want := mudcastStatsPromptStyled(s.player, true).text; prompt != want ||
		!strings.HasPrefix(mudcastSanitize(prompt), "\r\n100H ") || !strings.HasSuffix(prompt, " > \r\n") {
		t.Fatalf("prompt frame = %q, want %q", prompt, want)
	}
	// The equipment surface: one frame, do_equipment's listing,
	// uncoloured as the game sends it, the game's leading space included.
	s.captureMUDcastStatsEquipment(s.player)
	if got, want := outputs(1), equipmentFrame("You are using:\r\n Nothing.\r\n"); got != want {
		t.Fatalf("equipment frame = %q, want %q", got, want)
	}
	// A pass that printed nothing sends no second prompt.
	s.sendPromptNow()
	drainQueued(t, s)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// The inventory surface, granted on this stream: the capture is one
	// uncoloured frame: for a character carrying nothing, its own two
	// lines.
	s.captureMUDcastStatsInventory(s.player)
	if got, want := outputs(1), "You are carrying:\r\nNothing.\r\n"; got != want {
		t.Fatalf("inventory frame = %q, want %q", got, want)
	}
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}
