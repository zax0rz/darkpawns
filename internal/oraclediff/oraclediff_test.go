package oraclediff

import (
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// PF-063 Step 3: prompt-only lines survive as <PROMPT> tokens (blank-run
// framing is the compared surface; one-sided edge frames are reconciled in
// the harness, see ReconcilePromptFrames).
func TestNormalizeTier1Rules(t *testing.T) {
	raw := "\x1b[31mRoom\x1b[0m\r\n" +
		"  Str: excellent     Dex: poor          Int: average      \r\n" +
		"  Wis: decent        Con: good          Cha: bad          \r\n" +
		"22H 100M 83V >   \r\nCurrent machine time: Thu Nov  5 09:07:03 2026\r\n" +
		"As of 10-17-2008 there has been a pwipe.\r\n**** Dark Pawns 3.0 beta\r\nDescription  \r\n"
	want := "Room\n<ROLLED_STATS>\n<PROMPT>\nCurrent machine time: <WALL_CLOCK>\n" +
		"As of 10-17-2008 there has been a pwipe.\n**** Dark Pawns 3.0 beta\nDescription  \n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeMasksCtimeWallClock(t *testing.T) {
	raw := "[    2] [ 1 Wa] Lastpeer     : 127.000.000.001    : Sun Sep  6 11:44:17 2026\r\n"
	want := "[    2] [ 1 Wa] Lastpeer     : 127.000.000.001    : <WALL_CLOCK>\n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeCanonicalizesCRLFAndLFCRAsSingleNewlines(t *testing.T) {
	raw := "crlf\r\nlfcr\n\rlone-cr\rlone-lf\n"
	want := "crlf\nlfcr\nlone-cr\nlone-lf\n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

// PF-063 Step 3: prompt-only lines survive as <PROMPT> tokens; the "> "
// prefix is still stripped from lines that carry text.
func TestNormalizeKeepsPromptTokensButPreservesTextGreaterThan(t *testing.T) {
	raw := ">\r\n> Huh?!?\r\n>    Indented room text\r\nDoor > north\r\n22H 100M 83V >\r\n"
	// The leading bare ">" loses its prefix to the "> " strip and lands as a
	// leading blank, which the transcript trim removes; the vitals prompt
	// survives as the token.
	want := "Huh?!?\n   Indented room text\nDoor > north\n<PROMPT>\n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeMasksNegativeHitPointsInVitalsPrompt(t *testing.T) {
	if got, want := Normalize("-2H 100M 85V > "), "<PROMPT>\n"; got != want {
		t.Fatalf("Normalize(negative vitals prompt) = %q, want %q", got, want)
	}
}

func TestNormalizePreservesAutoExitIndentation(t *testing.T) {
	raw := "Temple Infirmary\r\n [ Exits: north ]\r\n"
	want := "Temple Infirmary\n [ Exits: north ]\n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizePreservesMidLineDoubleSpaceInIdentifyCasts(t *testing.T) {
	twoSpaces := Normalize("This WAND casts:  create water\r\n")
	oneSpace := Normalize("This WAND casts: create water\r\n")
	if twoSpaces != "This WAND casts:  create water\n" {
		t.Fatalf("Normalize(twoSpaces) = %q, want %q", twoSpaces, "This WAND casts:  create water\n")
	}
	if twoSpaces == oneSpace {
		t.Fatalf("Normalize collapsed mid-line double space: %q == %q", twoSpaces, oneSpace)
	}
}

func TestUnifiedDiff(t *testing.T) {
	diff := UnifiedDiff("c", "go", "same\nold\ntail\n", "same\nnew\ntail\n")
	for _, want := range []string{"--- c", "+++ go", "@@ -1,3 +1,3 @@", "-old", "+new"} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff missing %q:\n%s", want, diff)
		}
	}
}

func TestParseScenarioSections(t *testing.T) {
	input := `
# header comment
[setup:oracle]
name
Y
pass

[setup:port]
name
y
pass
pass
Y

[probe]
look
look sign
quit
`
	sc, err := ParseScenario("test", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.SetupOracle) != 3 || sc.SetupOracle[2] != "pass" {
		t.Fatalf("SetupOracle = %#v", sc.SetupOracle)
	}
	if len(sc.SetupPort) != 5 || sc.SetupPort[0] != "name" || sc.SetupPort[4] != "Y" {
		t.Fatalf("SetupPort = %#v", sc.SetupPort)
	}
	if len(sc.Probe) != 3 || sc.Probe[1] != "look sign" {
		t.Fatalf("Probe = %#v", sc.Probe)
	}
}

func TestParseScenarioEnter(t *testing.T) {
	sc, err := ParseScenario("test", strings.NewReader("[setup:oracle]\nname\n<ENTER>\n[probe]\nlook\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.SetupOracle) != 2 || sc.SetupOracle[1] != "" {
		t.Fatalf("SetupOracle = %#v", sc.SetupOracle)
	}
	if len(sc.Probe) != 1 || sc.Probe[0] != "look" {
		t.Fatalf("Probe = %#v", sc.Probe)
	}
}

func TestParseScenarioPeersAndFixtures(t *testing.T) {
	input := `
[setup:oracle]
actor
[setup:port]
actor
[setup:oracle:victim]
victim
[setup:port:victim]
victim
[fixture]
inert-scroll 8038
empty-players
quiet-mobs
spawn-mob 18306 1 8162 80
zone-command 80 X 0 1 2
strip-mob-script 18306
replace-room-exits 8162 west 8161 1 secret
replace-room-exits 8161 none
set-room-flag 8161 1 on
set-room-sector 8161 7
room-script 8162 oracle/item_transfer.lua 24
set-mob-flag 69 SENTINEL
[probe:victim]
recite scroll
`
	sc, err := ParseScenario("act", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	peer := sc.Peers["victim"]
	if peer == nil || len(peer.SetupOracle) != 1 || peer.SetupOracle[0] != "victim" || len(peer.SetupPort) != 1 {
		t.Fatalf("victim peer = %#v", peer)
	}
	if len(sc.Fixtures) != 1 || sc.Fixtures[0] != (ObjectFixture{ObjectVNum: 8038}) {
		t.Fatalf("Fixtures = %#v", sc.Fixtures)
	}
	if len(sc.MobFixtures) != 1 || sc.MobFixtures[0] != (MobFixture{MobVNum: 18306, MaxExisting: 1, RoomVNum: 8162, ZoneNumber: 80}) {
		t.Fatalf("MobFixtures = %#v", sc.MobFixtures)
	}
	if len(sc.ZoneCommandFixtures) != 1 || sc.ZoneCommandFixtures[0] != (ZoneCommandFixture{ZoneNumber: 80, Command: "X", IfFlag: 0, Arg1: 1, Arg2: 2}) {
		t.Fatalf("ZoneCommandFixtures = %#v", sc.ZoneCommandFixtures)
	}
	if !sc.QuietAllMobs {
		t.Fatal("QuietAllMobs = false, want true")
	}
	if !sc.EmptyPlayers {
		t.Fatal("EmptyPlayers = false, want true")
	}
	if len(sc.MobFlagFixtures) != 1 || sc.MobFlagFixtures[0] != (MobFlagFixture{MobVNum: 69, Flag: "SENTINEL", Enabled: true}) {
		t.Fatalf("MobFlagFixtures = %#v", sc.MobFlagFixtures)
	}
	if sc.ProbeActor != "victim" {
		t.Fatalf("ProbeActor = %q, want victim", sc.ProbeActor)
	}
	if len(sc.ScriptlessMobIDs) != 1 || sc.ScriptlessMobIDs[0] != 18306 {
		t.Fatalf("ScriptlessMobIDs = %#v", sc.ScriptlessMobIDs)
	}
	if len(sc.RoomExitFixtures) != 2 || sc.RoomExitFixtures[0] != (RoomExitFixture{RoomVNum: 8162, Direction: "west", ToRoom: 8161, DoorState: 1, Keyword: "secret"}) || sc.RoomExitFixtures[1] != (RoomExitFixture{RoomVNum: 8161}) {
		t.Fatalf("RoomExitFixtures = %#v", sc.RoomExitFixtures)
	}
	if len(sc.RoomFlagFixtures) != 1 || sc.RoomFlagFixtures[0] != (RoomFlagFixture{RoomVNum: 8161, Bit: 1, Enabled: true}) {
		t.Fatalf("RoomFlagFixtures = %#v", sc.RoomFlagFixtures)
	}
	if len(sc.RoomSectors) != 1 || sc.RoomSectors[0] != (RoomSectorFixture{RoomVNum: 8161, Sector: 7}) {
		t.Fatalf("RoomSectors = %#v", sc.RoomSectors)
	}
	if len(sc.RoomScripts) != 1 || sc.RoomScripts[0] != (RoomScriptFixture{RoomVNum: 8162, Path: "oracle/item_transfer.lua", Flags: 24}) {
		t.Fatalf("RoomScripts = %#v", sc.RoomScripts)
	}
}

func TestParseScenarioHouseControlGuestIDs(t *testing.T) {
	input := "[fixture]\nhouse-control 8162 8161 north 1 19604 guests=1001,1002\n[probe]\nhouse\n"
	sc, err := ParseScenario("house-guests", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.HouseControls) != 1 {
		t.Fatalf("HouseControls = %#v, want one fixture", sc.HouseControls)
	}
	fixture := sc.HouseControls[0]
	if fixture.VNum != 8162 || fixture.Atrium != 8161 || fixture.Owner != 1 || fixture.PortOwner != 1 || fixture.Key != 19604 {
		t.Fatalf("house fixture fields = %#v", fixture)
	}
	if len(fixture.Guests) != 2 || fixture.Guests[0] != 1001 || fixture.Guests[1] != 1002 {
		t.Fatalf("house fixture guests = %v, want [1001 1002]", fixture.Guests)
	}

	withPortOwner, err := ParseScenario("house-guests-port-owner", strings.NewReader(
		"[fixture]\nhouse-control 8162 8161 north 1 2 19604 guests=1003\n[probe]\nhouse\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	if got := withPortOwner.HouseControls[0].PortOwner; got != 2 {
		t.Fatalf("PortOwner = %d, want 2", got)
	}

	for _, guests := range []string{"", "0", "1,1", "not-an-id"} {
		t.Run("invalid-"+strings.ReplaceAll(guests, ",", "_"), func(t *testing.T) {
			body := "[fixture]\nhouse-control 8162 8161 north 1 19604 guests=" + guests + "\n[probe]\nhouse\n"
			if _, err := ParseScenario("bad-house-guests", strings.NewReader(body)); err == nil {
				t.Fatalf("ParseScenario accepted guest IDs %q", guests)
			}
		})
	}
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = strconv.Itoa(i + 1)
	}
	body := "[fixture]\nhouse-control 8162 8161 north 1 19604 guests=" + strings.Join(tooMany, ",") + "\n[probe]\nhouse\n"
	if _, err := ParseScenario("too-many-house-guests", strings.NewReader(body)); err == nil {
		t.Fatal("ParseScenario accepted more than 50 guest IDs")
	}
}

func TestParseScenarioClanRecord(t *testing.T) {
	input := "[fixture]\nclan-record 17 Wolves 42 0 -5 0 0\n[probe]\nclan info Wolves\n"
	sc, err := ParseScenario("clan-record", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	want := ClanRecordFixture{ID: 17, Name: "Wolves", Spells: [5]int32{42, 0, -5, 0, 0}}
	if len(sc.ClanRecords) != 1 || sc.ClanRecords[0] != want {
		t.Fatalf("ClanRecords = %#v, want %#v", sc.ClanRecords, []ClanRecordFixture{want})
	}

	for _, record := range []string{
		"clan-record 0 Wolves 42 0 0 0 0",
		"clan-record 17  42 0 0 0 0",
		"clan-record 17 ThisClanNameIsDefinitelyTooLongToFit 42 0 0 0 0",
		"clan-record 17 Wolves nope 0 0 0 0",
	} {
		t.Run(record, func(t *testing.T) {
			body := "[fixture]\n" + record + "\n[probe]\nclan info Wolves\n"
			if _, err := ParseScenario("bad-clan-record", strings.NewReader(body)); err == nil {
				t.Fatalf("ParseScenario accepted %q", record)
			}
		})
	}
}

func TestParseScenarioPeerDrop(t *testing.T) {
	input := `[setup:oracle:peer]
peer
[setup:port:peer]
peer
[peer-drop]
peer
[probe]
tell peer hello
`
	sc, err := ParseScenario("peer-drop", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if sc.PeerDrop != "peer" {
		t.Fatalf("PeerDrop = %q, want peer", sc.PeerDrop)
	}
}

func TestParseScenarioRejectsUnknownPeerDrop(t *testing.T) {
	_, err := ParseScenario("bad-peer-drop", strings.NewReader("[peer-drop]\nmissing\n[probe]\nlook\n"))
	if err == nil || !strings.Contains(err.Error(), `peer-drop target "missing" is not a configured peer`) {
		t.Fatalf("expected unknown peer-drop error, got %v", err)
	}
}

func TestParseScenarioRejectsInvalidFixture(t *testing.T) {
	_, err := ParseScenario("bad", strings.NewReader("[fixture]\ninert-scroll nope\n[probe]\nlook\n"))
	if err == nil || !strings.Contains(err.Error(), "invalid fixture") {
		t.Fatalf("expected invalid fixture error, got %v", err)
	}
}

func TestParseScenarioRejectsUnknownProbeActor(t *testing.T) {
	_, err := ParseScenario("bad-actor", strings.NewReader("[probe:missing]\nlook\n"))
	if err == nil || !strings.Contains(err.Error(), `probe actor "missing" is not a configured peer`) {
		t.Fatalf("expected unknown probe actor error, got %v", err)
	}
}

func TestRunAudienceProbeCapturesEachRecipientInStableOrder(t *testing.T) {
	actor := &scriptedConn{outputs: []string{"actor-one", "actor-two"}}
	observer := &scriptedConn{outputs: []string{"observer-one", "observer-two"}}
	victim := &scriptedConn{outputs: []string{"victim-one", "victim-two"}}

	blocks, err := RunAudienceProbe(actor, map[string]Conn{
		"victim":   victim,
		"observer": observer,
	}, []string{"one", "two"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	want := []AudienceProbeBlock{
		{Command: "one", Audience: "actor", Output: "actor-one"},
		{Command: "one", Audience: "observer", Output: "observer-one"},
		{Command: "one", Audience: "victim", Output: "victim-one"},
		{Command: "two", Audience: "actor", Output: "actor-two"},
		{Command: "two", Audience: "observer", Output: "observer-two"},
		{Command: "two", Audience: "victim", Output: "victim-two"},
	}
	if len(blocks) != len(want) {
		t.Fatalf("len(blocks) = %d, want %d: %#v", len(blocks), len(want), blocks)
	}
	for i := range want {
		if blocks[i] != want[i] {
			t.Errorf("blocks[%d] = %#v, want %#v", i, blocks[i], want[i])
		}
	}
	if got := strings.Join(actor.sent, ","); got != "one,two" {
		t.Errorf("actor commands = %q, want one,two", got)
	}
}

func TestRunAudienceProbeSupportsDirectedPeerSteps(t *testing.T) {
	primary := &scriptedConn{outputs: []string{"primary-audience"}}
	victim := &scriptedConn{outputs: []string{"victim-target"}}
	observer := &scriptedConn{outputs: []string{"observer-audience"}}

	blocks, err := RunAudienceProbe(primary, map[string]Conn{
		"observer": observer,
		"victim":   victim,
	}, []string{"send:victim tedit news"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	want := []AudienceProbeBlock{
		{Command: "send:victim tedit news", Audience: "victim", Output: "victim-target"},
		{Command: "send:victim tedit news", Audience: "observer", Output: "observer-audience"},
		{Command: "send:victim tedit news", Audience: "primary", Output: "primary-audience"},
	}
	if len(blocks) != len(want) {
		t.Fatalf("len(blocks) = %d, want %d: %#v", len(blocks), len(want), blocks)
	}
	for i := range want {
		if blocks[i] != want[i] {
			t.Errorf("blocks[%d] = %#v, want %#v", i, blocks[i], want[i])
		}
	}
	if got := strings.Join(victim.sent, ","); got != "tedit news" {
		t.Errorf("victim commands = %q, want tedit news", got)
	}
	if len(primary.sent) != 0 || len(observer.sent) != 0 {
		t.Errorf("passive clients sent commands: primary=%v observer=%v", primary.sent, observer.sent)
	}
}

func TestRunAudienceProbeAllowsFinalAudienceEOF(t *testing.T) {
	actor := &scriptedConn{outputs: []string{"actor"}}
	closedPeer := &scriptedConn{readErr: io.EOF}

	blocks, err := RunAudienceProbe(actor, map[string]Conn{
		"closed": closedPeer,
	}, []string{"dc 2"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 || blocks[1].Audience != "closed" {
		t.Fatalf("blocks = %#v, want final closed audience block", blocks)
	}
}

// TestRunAudienceProbeAllowsAudienceEOFBeforeRelogin: a server that ends an
// audience's transport on the step before a relogin (the C idle force-rent
// closes the actor's socket, and the probe then relogs) is compared by its
// bytes instead of failing the run. The target read has always accepted that
// position; the audience reads must too, or a closed actor on a driver-sent
// step can never be probed.
func TestRunAudienceProbeAllowsAudienceEOFBeforeRelogin(t *testing.T) {
	primary := &reloginScriptedConn{
		outputs: []string{"weather line"}, readErr: io.EOF,
		transcript: "welcome back",
	}
	driver := &scriptedConn{outputs: []string{"driver"}}
	other := &scriptedConn{outputs: []string{"other"}}

	blocks, err := RunAudienceProbe(primary, map[string]Conn{
		"driver": driver,
		"other":  other,
	}, []string{"send:driver ~dpclock pulse 630", ReloginStep}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// Step 1's blocks are the target (driver) then its audience in name order
	// (other, primary); the relogin step's are the primary then both peers.
	if len(blocks) != 6 {
		t.Fatalf("blocks = %#v, want six", blocks)
	}
	if blocks[2].Audience != "primary" || blocks[2].Output != "weather line" {
		t.Fatalf("closed audience block = %#v, want its final bytes preserved", blocks[2])
	}
	if blocks[3].Audience != "actor" || blocks[3].Output != "welcome back" {
		t.Fatalf("relogin block = %#v, want the transcript", blocks[3])
	}
}

// TestRunAudienceProbeRejectsAudienceEOFMidProbe keeps the loosened position
// honest: a close that no relogin or restart follows is still a failure.
func TestRunAudienceProbeRejectsAudienceEOFMidProbe(t *testing.T) {
	driver := &scriptedConn{outputs: []string{"driver"}}
	other := &scriptedConn{readErr: io.EOF}

	_, err := RunAudienceProbe(&scriptedConn{outputs: []string{"actor"}}, map[string]Conn{
		"driver": driver,
		"other":  other,
	}, []string{"send:driver ~dpclock pulse 630", "look"}, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "read other after") {
		t.Fatalf("expected the mid-probe audience close to fail, got %v", err)
	}
}

// TestRunAudienceProbeReportsObservedClose: the block whose read saw the
// server close that transport carries Closed, so a compare-close scenario can
// render the disconnect instead of an invisible end-of-data.
func TestRunAudienceProbeReportsObservedClose(t *testing.T) {
	primary := &closeReportingConn{outputs: []string{"actor"}}
	closed := &closeReportingConn{readErr: io.EOF, closed: true}
	open := &closeReportingConn{outputs: []string{"peer"}}

	blocks, err := RunAudienceProbe(primary, map[string]Conn{
		"closed": closed,
		"open":   open,
	}, []string{"look"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 {
		t.Fatalf("blocks = %#v, want three", blocks)
	}
	if blocks[0].Closed || blocks[2].Closed {
		t.Errorf("only the closed transport may report Closed: %#v", blocks)
	}
	if !blocks[1].Closed {
		t.Errorf("closed audience block = %#v, want Closed", blocks[1])
	}
}

func TestTCPConnObservedCloseTracksServerEOF(t *testing.T) {
	// A real socket, like the harness uses: a queued write followed by a close
	// always delivers the bytes and then EOF. net.Pipe can surface the close as
	// ErrClosedPipe instead, which would make this test racy.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		accepted <- c
	}()
	dialed, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	defer func() { _ = server.Close() }()
	conn := NewTCPConn(dialed)
	if conn.ObservedClose() {
		t.Fatal("a fresh transport must not report a close")
	}
	if _, err := conn.ReadUntilQuiescent(20 * time.Millisecond); err != nil {
		t.Fatalf("quiet read: %v", err)
	}
	if conn.ObservedClose() {
		t.Fatal("a quiet transport must not report a close")
	}
	if _, err := server.Write([]byte("parting words\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := conn.ReadUntilQuiescent(time.Second)
	if err != nil {
		t.Fatalf("read before EOF: %v", err)
	}
	if got != "parting words\r\n" {
		t.Fatalf("read %q, want the bytes before EOF", got)
	}
	if !conn.ObservedClose() {
		t.Fatal("server EOF must be reported as an observed close")
	}
}

func TestReloginConnForwardsObservedClose(t *testing.T) {
	first := &closeReportingConn{readErr: io.EOF, closed: true}
	conn := NewReloginConn(first, nil, nil, nil)
	if !conn.ObservedClose() {
		t.Fatal("ReloginConn must forward the current transport's close")
	}
}

// TestParseScenarioCompareCloseFixture pins the opt-in that turns an observed
// server close into a compared CloseMarker line.
func TestParseScenarioCompareCloseFixture(t *testing.T) {
	sc, err := ParseScenario("closer", strings.NewReader("[fixture]\ncompare-close\n[probe]\nlook\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !sc.CompareClose {
		t.Fatal("compare-close fixture did not set CompareClose")
	}
	plain, err := ParseScenario("plain", strings.NewReader("[fixture]\nquiet-mobs\n[probe]\nlook\n"))
	if err != nil {
		t.Fatal(err)
	}
	if plain.CompareClose {
		t.Fatal("CompareClose must stay off unless the scenario asks for it")
	}
}

type scriptedConn struct {
	outputs []string
	sent    []string
	readErr error
}

// closeReportingConn is a scriptedConn that can also report an observed
// server-side close, like TCPConn does.
type closeReportingConn struct {
	scriptedConn
	closed bool
}

func (c *closeReportingConn) ObservedClose() bool { return c.closed }

// reloginScriptedConn can replace its transport, like the actor connection of a
// scenario that uses <RELOGIN>.
type reloginScriptedConn struct {
	scriptedConn
	transcript string
}

func (c *reloginScriptedConn) Relogin(time.Duration) (string, error) {
	return c.transcript, nil
}

func (c *scriptedConn) Send(line string) error {
	c.sent = append(c.sent, line)
	return nil
}

func (c *scriptedConn) ReadUntilQuiescent(time.Duration) (string, error) {
	if len(c.outputs) == 0 {
		return "", c.readErr
	}
	out := c.outputs[0]
	c.outputs = c.outputs[1:]
	return out, nil
}

func (c *scriptedConn) Close() error { return nil }

func TestPumpPulsesSendsReservedControlAndReturnsOutput(t *testing.T) {
	conn := &scriptedConn{outputs: []string{"birth dream\r\n"}}
	got, err := PumpPulses(conn, 40, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if got != "birth dream\r\n" {
		t.Fatalf("output = %q", got)
	}
	if len(conn.sent) != 1 || conn.sent[0] != "~dpclock pulse 40" {
		t.Fatalf("sent = %v", conn.sent)
	}
}

func TestRunSetupAndSettlePumpsImmediatelyAfterEnteringGame(t *testing.T) {
	conn := &scriptedConn{outputs: []string{
		"greeting",
		"name prompt",
		"menu",
		"staging room",
		"birth dream",
		"recalled room",
	}}
	got, err := RunSetupAndSettle(conn, []string{"name", "", "1", "recall"}, 40, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if got != "greetingname promptmenustaging roombirth dreamrecalled room" {
		t.Fatalf("transcript = %q", got)
	}
	if sent := strings.Join(conn.sent, ","); sent != "name,,1,~dpclock pulse 40,recall" {
		t.Fatalf("sent = %q", sent)
	}
}

func TestRunSetupAndSettleRejectsAmbiguousEnterGameChoice(t *testing.T) {
	conn := &scriptedConn{}
	_, err := RunSetupAndSettle(conn, []string{"1", "other", "1"}, 40, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous setup error = %v", err)
	}
}

func TestParseScenarioUnknownSection(t *testing.T) {
	_, err := ParseScenario("test", strings.NewReader("[setup:unknown]\nlook\n"))
	if err == nil || !strings.Contains(err.Error(), "unknown section") {
		t.Fatalf("expected unknown section error, got %v", err)
	}
}

func TestParseScenarioNoProbe(t *testing.T) {
	_, err := ParseScenario("test", strings.NewReader("[setup:oracle]\nname\n"))
	if err == nil || !strings.Contains(err.Error(), "no [probe] steps") {
		t.Fatalf("expected no probe error, got %v", err)
	}
}

func TestParseScenarioCreationSection(t *testing.T) {
	// [creation:*] feeds the ordinary setup streams but flips DiffSetup, and a
	// creation-only scenario needs no [probe].
	sc, err := ParseScenario("test", strings.NewReader(
		"[creation:oracle]\nname\nY\n[creation:port]\nname\ny\n",
	))
	if err != nil {
		t.Fatalf("creation-only scenario should parse without a probe, got %v", err)
	}
	if !sc.DiffSetup {
		t.Fatal("DiffSetup should be set by a [creation:*] section")
	}
	if len(sc.SetupOracle) != 2 || sc.SetupOracle[1] != "Y" {
		t.Fatalf("creation keystrokes should populate SetupOracle, got %v", sc.SetupOracle)
	}
	if len(sc.SetupPort) != 2 || sc.SetupPort[1] != "y" {
		t.Fatalf("creation keystrokes should populate SetupPort, got %v", sc.SetupPort)
	}
}

func TestReportNoDivergence(t *testing.T) {
	diffs := []BlockDiff{
		{Command: "look", Oracle: "same\n", Go: "same\n"},
		{Command: "quit", Oracle: "bye\n", Go: "bye\n"},
	}
	r := Report(ReportMeta{Scenario: "s", OracleAddr: "a", GoAddr: "b", Seed: "1"}, diffs)
	if !strings.Contains(r, "no normalized divergence") {
		t.Fatalf("expected no divergence report, got:\n%s", r)
	}
	if strings.Count(r, "DP_SEED=1") != 2 {
		t.Fatalf("expected shared seed for both processes, got:\n%s", r)
	}
}

func TestReadUntilQuiescentEscapedIAC(t *testing.T) {
	server, client := net.Pipe()
	t.Cleanup(func() { server.Close() })
	t.Cleanup(func() { client.Close() })

	tcpConn := NewTCPConn(client)

	// Write synchronously: net.Pipe writes rendezvous with reads, so this
	// returns once the reader has consumed all five bytes. Do NOT close the
	// server here — net.Pipe reads after a peer close return ErrClosedPipe
	// (not EOF, unlike real TCP), which races the quiescence deadline and
	// flaked under -race (PR #438 CI). The deadline ends the read instead;
	// t.Cleanup closes both ends afterward.
	go func() {
		server.Write([]byte{255, 255, 65, 66, 67})
	}()

	out, err := tcpConn.ReadUntilQuiescent(250 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// The IAC IAC sequence should produce a literal 0xFF byte before ABC.
	want := "\xffABC"
	if out != want {
		t.Fatalf("ReadUntilQuiescent() = %q, want %q", out, want)
	}
}

func TestReportBlockDivergence(t *testing.T) {
	diffs := []BlockDiff{
		{Command: "look", Oracle: "room\n", Go: "room\n"},
		{Command: "look sign", Oracle: "old\n", Go: "new\n", Diff: UnifiedDiff("c-oracle", "go-port", "old\n", "new\n")},
	}
	r := Report(ReportMeta{Scenario: "s", OracleAddr: "a", GoAddr: "b", Seed: "1"}, diffs)
	if !strings.Contains(r, "normalized divergence detected") {
		t.Fatalf("expected divergence report, got:\n%s", r)
	}
	if !strings.Contains(r, "[look sign]") {
		t.Fatalf("expected command label, got:\n%s", r)
	}
}

func TestNormalizeKeepANSIPreservesEscapeBytes(t *testing.T) {
	raw := "\r\n\x1b[32m1\x1b[0m) Name        : \x1b[33mAt the Temple Altar\r\nEnter choice : "
	want := "\x1b[32m1\x1b[0m) Name        : \x1b[33mAt the Temple Altar\nEnter choice : \n"
	if got := NormalizeKeepANSI(raw); got != want {
		t.Fatalf("NormalizeKeepANSI() = %q, want %q", got, want)
	}
	if got := Normalize(raw); strings.Contains(got, "\x1b") {
		t.Fatalf("Normalize() kept ANSI bytes: %q", got)
	}
}

func TestNormalizePreservesTrailingSpaces(t *testing.T) {
	raw := "Your current ability scores: \r\n[ Exits: north ] \r\n"
	want := "Your current ability scores: \n[ Exits: north ] \n"
	if got := Normalize(raw); got != want {
		t.Fatalf("Normalize() = %q, want %q", got, want)
	}
}

func TestParseScenarioKeepANSIFixture(t *testing.T) {
	sc, err := ParseScenario("keep-ansi", strings.NewReader("[fixture]\nquiet-mobs\nkeep-ansi\n[setup:oracle]\nname\n[probe]\nlook\n"))
	if err != nil {
		t.Fatalf("ParseScenario: %v", err)
	}
	if !sc.KeepANSI {
		t.Fatal("keep-ansi fixture did not set sc.KeepANSI")
	}
	if !sc.QuietAllMobs {
		t.Fatal("quiet-mobs fixture dropped alongside keep-ansi")
	}
}

func TestKeepPromptsRetainsFraming(t *testing.T) {
	raw := "page\r\n\r[ Return to continue ]\x1b[0m> \r\n"
	if got := NormalizeKeepPrompts(raw); got != raw {
		t.Fatalf("prompt proof changed captured bytes: %q", got)
	}
	sc, err := ParseScenario("keep-prompts", strings.NewReader("[fixture]\nkeep-prompts\n[setup:oracle]\nname\n[probe]\nlook\n"))
	if err != nil || !sc.KeepPrompts {
		t.Fatalf("keep-prompts fixture = %+v, %v", sc, err)
	}
}

func TestTrailingSimplePromptFrame(t *testing.T) {
	if got := TrailingSimplePromptFrame("room line\r\n\r\n> "); got != "\r\n\r\n> " {
		t.Fatalf("entry frame = %q", got)
	}
	if got := TrailingSimplePromptFrame("room line\r\n"); got != "\r\n" {
		t.Fatalf("missing entry prompt frame = %q", got)
	}
	if _, err := ParseScenario("invalid-entry-prompt", strings.NewReader("[fixture]\nentry-prompt\n[probe]\nlook\n")); err == nil {
		t.Fatal("entry-prompt accepted without a no-settle creation comparison")
	}
}

// TestRunAudienceProbeRelogin: a quit that closes the connection is accepted
// when the next step relogs, the relogin transcript is its own block, and the
// steps after it run on the new connection.
func TestRunAudienceProbeRelogin(t *testing.T) {
	first := &scriptedConn{outputs: []string{"Goodbye, friend.. Come back soon!\r\n"}, readErr: io.EOF}
	second := &scriptedConn{outputs: []string{"greeting\r\n", "Password: ", "PRESS RETURN", "menu", "Welcome\r\n", "You have 12 gold.\r\n"}}
	dials := 0
	actor := NewReloginConn(first,
		func() (Conn, error) { dials++; return second, nil },
		func(c Conn) (string, error) {
			return RunSetup(c, []string{"Tester", "pass", "", "1"}, time.Millisecond)
		},
		nil)

	blocks, err := RunAudienceProbe(actor, nil, []string{"quit", ReloginStep, "gold"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if dials != 1 || len(blocks) != 3 {
		t.Fatalf("dials = %d, blocks = %#v", dials, blocks)
	}
	if blocks[1].Command != ReloginStep || blocks[1].Output != "greeting\r\nPassword: PRESS RETURNmenuWelcome\r\n" {
		t.Fatalf("relogin block = %#v", blocks[1])
	}
	if blocks[2].Output != "You have 12 gold.\r\n" || len(second.sent) != 5 || second.sent[4] != "gold" {
		t.Fatalf("after relogin: block %#v, sent %v", blocks[2], second.sent)
	}
}

// TestRunAudienceProbeCloseMidProbeStillFails: a connection closing anywhere
// else is still a harness failure, not a silently short scenario.
func TestRunAudienceProbeCloseMidProbeStillFails(t *testing.T) {
	actor := &scriptedConn{readErr: io.EOF}
	if _, err := RunAudienceProbe(actor, nil, []string{"quit", "look"}, time.Millisecond); err == nil {
		t.Fatal("EOF before a non-relogin step was accepted")
	}
}

// TestRunAudienceProbeRestart: the engine is stopped and started exactly once,
// the restart's login transcript is its own block, and the steps after it run
// on the connection dialled after the restart.
func TestRunAudienceProbeRestart(t *testing.T) {
	first := &scriptedConn{outputs: []string{"Goodbye, friend.. Come back soon!\r\n"}, readErr: io.EOF}
	second := &scriptedConn{outputs: []string{
		"greeting\r\n", "Password: ", "PRESS RETURN", "menu", "Temple Square\r\n", "You have 12 gold.\r\n",
	}}
	dials, restarts := 0, 0
	actor := NewRestartConn(first,
		func() (Conn, error) { dials++; return second, nil },
		func(c Conn) (string, error) {
			return RunSetup(c, []string{"Tester", "pass", "", "1"}, time.Millisecond)
		},
		nil,
		func() error { restarts++; return nil })

	blocks, err := RunAudienceProbe(actor, nil, []string{"quit", RestartStep, "gold"}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if restarts != 1 || dials != 1 {
		t.Fatalf("restarts = %d, dials = %d, want one of each", restarts, dials)
	}
	if len(blocks) != 3 {
		t.Fatalf("blocks = %#v, want three", blocks)
	}
	if blocks[1].Command != RestartStep || blocks[1].Output != "greeting\r\nPassword: PRESS RETURNmenuTemple Square\r\n" {
		t.Fatalf("restart block = %#v", blocks[1])
	}
	if blocks[2].Output != "You have 12 gold.\r\n" || len(second.sent) != 5 || second.sent[4] != "gold" {
		t.Fatalf("after restart: block %#v, sent %v", blocks[2], second.sent)
	}
}

// TestRunAudienceProbeRestartPropagatesEngineFailure: a restart that cannot
// bring the engine back is a harness failure, never a short scenario.
func TestRunAudienceProbeRestartPropagatesEngineFailure(t *testing.T) {
	first := &scriptedConn{outputs: []string{""}, readErr: io.EOF}
	actor := NewRestartConn(first,
		func() (Conn, error) { return &scriptedConn{}, nil },
		func(c Conn) (string, error) { return "", nil },
		nil,
		func() error { return errRestartFailed })
	if _, err := RunAudienceProbe(actor, nil, []string{RestartStep}, time.Millisecond); !errors.Is(err, errRestartFailed) {
		t.Fatalf("restart failure error = %v, want %v", err, errRestartFailed)
	}
}

// TestRunAudienceProbeRestartNeedsRestarter: the step on a connection that
// cannot restart its engine is a clear error, as <RELOGIN> is.
func TestRunAudienceProbeRestartNeedsRestarter(t *testing.T) {
	actor := &scriptedConn{outputs: []string{""}}
	if _, err := RunAudienceProbe(actor, nil, []string{RestartStep}, time.Millisecond); !errors.Is(err, errNoRestart) {
		t.Fatalf("error = %v, want %v", err, errNoRestart)
	}
}

var errRestartFailed = errors.New("engine would not come back")

// TestParseScenarioRestartGuards pins the structural guards: a restart needs
// both login line sets, may appear once, and cannot be combined with passive
// peers (which a bounce would disconnect).
func TestParseScenarioRestartGuards(t *testing.T) {
	login := "[relogin:oracle]\nA\n[relogin:port]\nA\n"
	valid := "[setup:oracle]\nA\n[setup:port]\nA\n" + login + "[probe]\nquit\n<RESTART>\nlook\n"
	sc, err := ParseScenario("valid", strings.NewReader(valid))
	if err != nil {
		t.Fatalf("a well-formed restart scenario was rejected: %v", err)
	}
	if len(sc.Probe) != 3 || sc.Probe[1] != RestartStep {
		t.Fatalf("probe = %v, want the step in place", sc.Probe)
	}

	cases := map[string]string{
		"no relogin sections": "[setup:oracle]\nA\n[setup:port]\nA\n[probe]\nquit\n<RESTART>\n",
		"two restarts":        "[setup:oracle]\nA\n[setup:port]\nA\n" + login + "[probe]\nquit\n<RESTART>\nlook\n<RESTART>\n",
		"with a peer":         "[setup:oracle]\nA\n[setup:port]\nA\n[setup:oracle:peer]\nA\n[setup:port:peer]\nA\n" + login + "[probe]\nquit\n<RESTART>\n",
		"with a probe actor":  "[setup:oracle]\nA\n[setup:port]\nA\n[setup:oracle:peer]\nA\n[setup:port:peer]\n" + login + "[probe:peer]\nquit\n<RESTART>\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseScenario(name, strings.NewReader(src)); err == nil {
				t.Fatalf("%s: scenario parsed", name)
			}
		})
	}
}

// TestParseScenarioReloginNeedsBothServers verifies a relogin requires both
// servers' login lines.
func TestParseScenarioReloginNeedsBothServers(t *testing.T) {
	src := "[setup:oracle]\nA\n[setup:port]\nA\n[relogin:oracle]\nA\n[probe]\nquit\n<RELOGIN>\n"
	if _, err := ParseScenario("half", strings.NewReader(src)); err == nil {
		t.Fatal("a relogin with no [relogin:port] parsed")
	}
	sc, err := ParseScenario("both", strings.NewReader(src+"[relogin:port]\nA\n"))
	if err != nil || len(sc.ReloginOracle) != 1 || len(sc.ReloginPort) != 1 {
		t.Fatalf("scenario = %+v, err %v", sc, err)
	}
}

func TestSetupPasswordRefusal(t *testing.T) {
	for _, tc := range []struct {
		transcript string
		want       string
	}{
		{"Give me a password for X: \r\nPlease retype password: ", ""},
		{"Give me a password for X: \r\nIllegal password.\r\nPassword: ", "Illegal password."},
		{"Please retype password: \r\nPasswords don't match... start over.\r\n", "Passwords don't match"},
	} {
		if got := setupPasswordRefusal(tc.transcript); got != tc.want {
			t.Errorf("setupPasswordRefusal(%q) = %q, want %q", tc.transcript, got, tc.want)
		}
	}
}

func TestRunSetupWithoutSettleRejectsPasswordRefusal(t *testing.T) {
	conn := &scriptedConn{outputs: []string{
		"greeting",
		"Give me a password for Peer: ",
		"Illegal password.\r\nPassword: ",
	}}
	_, err := RunSetup(conn, []string{"Peer", "overlongpassword"}, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "Illegal password.") {
		t.Fatalf("RunSetup accepted a refused password: %v", err)
	}
}

func TestHasEnterGameStep(t *testing.T) {
	if !HasEnterGameStep([]string{"Name", "pass", "<ENTER>", "1"}) {
		t.Fatal("menu relogin not recognised")
	}
	if HasEnterGameStep([]string{"Name", "pass"}) {
		t.Fatal("reconnect relogin reported a menu choice")
	}
}

func TestParseMobileEquipmentFixture(t *testing.T) {
	for _, slot := range []string{"0", "16", "21"} {
		sc, err := ParseScenario("mobile-equipment", strings.NewReader("[fixture]\nequip-object 18301 12120 1 "+slot+" 80\n[probe]\nlook\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(sc.MobObjectFixtures) != 1 || sc.MobObjectFixtures[0].WearPosition == nil {
			t.Fatal("equipment fixture lost its E position")
		}
	}
	for _, slot := range []string{"-1", "22", "bad"} {
		if _, err := ParseScenario("mobile-equipment", strings.NewReader("[fixture]\nequip-object 18301 12120 1 "+slot+" 80\n[probe]\nlook\n")); err == nil {
			t.Fatalf("accepted invalid C equipment slot %q", slot)
		}
	}
}
