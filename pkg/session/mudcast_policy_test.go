package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
)

// installMUDcastPolicyStore points the policy store at a scratch directory
// and restores the process-wide store when the test ends. Tests that pair a
// stream need it: the policy's delay floor and its event scope only apply
// once a store is installed.
func installMUDcastPolicyStore(t *testing.T, dir string) string {
	t.Helper()
	mudcastPolicies.mu.RLock()
	prevPath, prevPolicy := mudcastPolicies.path, mudcastPolicies.policy
	mudcastPolicies.mu.RUnlock()
	t.Cleanup(func() {
		mudcastPolicies.mu.Lock()
		mudcastPolicies.path, mudcastPolicies.policy = prevPath, prevPolicy
		mudcastPolicies.mu.Unlock()
	})
	path := filepath.Join(dir, "mudcast-policy.json")
	if err := LoadMUDcastPolicy(path); err != nil {
		t.Fatalf("LoadMUDcastPolicy: %v", err)
	}
	return path
}

// pairMUDcastLive is startLiveMUDcastPair (mudcast_test.go) that also hands
// back the JSON of the status that announced the stream live.
func pairMUDcastLive(t *testing.T, hub *mockMUDcastHub, minDelay int, payload string) (*Session, string) {
	t.Helper()
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: minDelay})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", payload)
	waitForGMCP(t, s, "MUDcast.PairCode")
	return s, waitForGMCP(t, s, "MUDcast.Status")
}

// waitMUDcastOutput returns the next output frame's text.
func waitMUDcastOutput(t *testing.T, hub *mockMUDcastHub) string {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case f := <-hub.frameCh:
			if f.Code != mudcast.CodeOutput {
				continue
			}
			var text string
			if err := json.Unmarshal(f.Data, &text); err != nil {
				t.Fatalf("decode output frame: %v", err)
			}
			return text
		case <-deadline:
			t.Fatal("timed out waiting for stream output")
			return ""
		}
	}
}

// assertNoMUDcastOutput gives the emit loop far longer than the positive
// cases need, then fails if any output frame reached the hub.
func assertNoMUDcastOutput(t *testing.T, hub *mockMUDcastHub, what string) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	for {
		select {
		case f := <-hub.frameCh:
			if f.Code == mudcast.CodeOutput {
				var text string
				_ = json.Unmarshal(f.Data, &text)
				t.Errorf("%s: stream received %q, want nothing", what, text)
			}
		default:
			return
		}
	}
}

func hubDelaySec(t *testing.T, hub *mockMUDcastHub) int {
	t.Helper()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.deviceCodeReq == nil {
		t.Fatal("no device-code request reached the hub")
	}
	return hub.deviceCodeReq.DelaySec
}

func frozenSharing(s *Session) MUDcastSharing {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.sharing
}

const policyTestSharing = `{"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false}}`

func TestMUDcastPolicyDefaultsAndWireShape(t *testing.T) {
	want := MUDcastPolicy{Enabled: true, DelaySec: 30, Combat: true, Prompt: true, Equipment: true, Socials: true, Score: "standard", Say: "mine", Channels: false}
	if got := DefaultMUDcastPolicy(); got != want {
		t.Errorf("DefaultMUDcastPolicy() = %+v, want %+v", got, want)
	}
	if DefaultMUDcastPolicy().Inventory {
		t.Error("the first-run policy has inventory on; a category added after the fact starts off")
	}
	for name, on := range everydayPolicyFields(DefaultMUDcastPolicy()) {
		if on {
			t.Errorf("the first-run policy has %s on; a category added after the fact starts off", name)
		}
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	// The order is encoding/json's: it is also the exact key set, and a new
	// field fails here until this string says so.
	const wire = `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false}`
	if string(raw) != wire {
		t.Errorf("policy JSON = %s, want %s", raw, wire)
	}
	// A policy file saved before the inventory category existed has no key
	// for it, and must load with the category off.
	var preInventory MUDcastPolicy
	if err := json.Unmarshal([]byte(`{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false}`), &preInventory); err != nil || preInventory.Inventory {
		t.Errorf("a policy file without an inventory key loaded as %+v, %v; want inventory off", preInventory, err)
	}
	// The same for a file saved after the inventory category but before the
	// everyday ones: no key for them, and every one of them loads off.
	var preEveryday MUDcastPolicy
	if err := json.Unmarshal([]byte(`{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":true}`), &preEveryday); err != nil {
		t.Fatalf("a policy file without the everyday keys did not decode: %v", err)
	}
	for name, on := range everydayPolicyFields(preEveryday) {
		if on {
			t.Errorf("a policy file without a %s key loaded it on", name)
		}
	}
	// A non-integer delay_sec is refused by the decoder rather than read as 0.
	var fromZero MUDcastPolicy
	if err := json.Unmarshal([]byte(`{"delay_sec":"x"}`), &fromZero); err == nil {
		t.Error("policy with a non-integer delay_sec decoded, want error")
	}
	var zero MUDcastSharing
	if raw, err := json.Marshal(zero); err != nil || string(raw) != `{"combat":false,"prompt":false,"equipment":false,"socials":false,"score":"","say":"","channels":false,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false}` {
		t.Errorf("sharing JSON = %s, %v", raw, err)
	}
	if zero.allows(MUDcastEventCombat) {
		t.Error("the zero sharing must allow nothing")
	}
	// The request of a client that predates the inventory category has no key
	// for it. It decodes as handleMUDcastPair decodes it, and the scope it
	// narrows to does not allow the category.
	var oldClient mudcastPairRequest
	if err := json.Unmarshal([]byte(policyTestSharing), &oldClient); err != nil || oldClient.Sharing == nil {
		t.Fatalf("the old client's request did not decode: %+v, %v", oldClient, err)
	}
	if oldClient.Sharing.Inventory {
		t.Errorf("an old client's request asks for inventory: %+v", oldClient.Sharing)
	}
	// Nor for any everyday category, whether the client predates inventory
	// (the request above) or only the everyday ones.
	var inventoryEraClient mudcastPairRequest
	if err := json.Unmarshal([]byte(inventoryTestSharing), &inventoryEraClient); err != nil || inventoryEraClient.Sharing == nil {
		t.Fatalf("the inventory-era client's request did not decode: %+v, %v", inventoryEraClient, err)
	}
	for _, old := range []*MUDcastSharing{oldClient.Sharing, inventoryEraClient.Sharing} {
		if name, on := everydaySharingFieldsOn(old); on {
			t.Errorf("a client that predates the everyday categories asks for %s: %+v", name, old)
		}
	}
	var newEverydayClient mudcastPairRequest
	if err := json.Unmarshal([]byte(everydayTestSharing), &newEverydayClient); err != nil || newEverydayClient.Sharing == nil {
		t.Fatalf("the new client's request did not decode: %+v, %v", newEverydayClient, err)
	}
	if missing := everydaySharingFieldsOff(newEverydayClient.Sharing); missing != "" {
		t.Errorf("the new client's request does not ask for %s: %+v", missing, newEverydayClient.Sharing)
	}
	// Even an operator who allows the category grants none of it to that
	// request.
	open := DefaultMUDcastPolicy()
	open.Inventory = true
	if open.Narrow(*oldClient.Sharing).Inventory {
		t.Error("an operator allowing inventory granted it to a client that did not ask")
	}
	// Even an operator who allows all of them grants none to a client that
	// did not ask.
	openEveryday := DefaultMUDcastPolicy()
	openEveryday.Inventory = true
	setEverydayPolicyFields(&openEveryday, true)
	for _, old := range []*MUDcastSharing{oldClient.Sharing, inventoryEraClient.Sharing} {
		for name, on := range everydaySharingFields(openEveryday.Narrow(*old)) {
			if on {
				t.Errorf("an operator allowing %s granted it to a client that did not ask (%+v)", name, *old)
			}
		}
	}
	var newClient mudcastPairRequest
	if err := json.Unmarshal([]byte(everydayTestSharing), &newClient); err != nil || !newClient.Sharing.Inventory {
		t.Fatalf("the new client's request does not ask for inventory: %+v, %v", newClient.Sharing, err)
	}
}

func TestMUDcastPolicyNarrowOnlyNarrows(t *testing.T) {
	pol := DefaultMUDcastPolicy()
	pol.Prompt, pol.Score, pol.Say = false, "standard", "mine"
	got := pol.Narrow(MUDcastSharing{Combat: true, Prompt: true, Score: "full", Say: "everyone", Channels: true, Socials: true})
	want := MUDcastSharing{Combat: true, Socials: true, Score: "standard", Say: "mine"}
	if got != want {
		t.Errorf("Narrow = %+v, want %+v", got, want)
	}
	// The policy's own level is the ceiling, and it is offered even when
	// the request asks for less.
	got = pol.Narrow(MUDcastSharing{Score: "off", Say: "off", Combat: true})
	if got.Combat != true || got.Score != "off" || got.Say != "off" {
		t.Errorf("Narrow of a smaller request = %+v, want combat on, score and say off", got)
	}
	// Unrecognized values rank as off rather than passing as something else.
	got = pol.Narrow(MUDcastSharing{Score: "FULL", Say: "all"})
	if got.Score != "off" || got.Say != "off" {
		t.Errorf("Narrow of unrecognized values = %+v, want score and say off", got)
	}
	// Even a policy of everyone-and-channels grants no more than the
	// caster's own say: there is no speaker permission to honor an opt-out
	// with, so the scope never promises those lanes.
	open := pol
	open.Say, open.Channels = "everyone", true
	got = open.Narrow(MUDcastSharing{Say: "everyone", Channels: true})
	if got.Say != "mine" || got.Channels {
		t.Errorf("Narrow under an open policy = %+v, want say mine and no channels", got)
	}
	// A category is shared only when the scope says so, and the two speech
	// lanes about other people are refused whatever it says.
	everything := MUDcastSharing{Combat: true, Prompt: true, Equipment: true, Socials: true, Score: "full", Say: "everyone", Channels: true}
	for cat, wantOK := range map[string]bool{
		MUDcastEventCombat: true, MUDcastEventPrompt: true, MUDcastEventEquipment: true,
		MUDcastEventSocials: true, MUDcastEventScore: true, MUDcastEventScoreFull: true, MUDcastEventSaySelf: true,
		MUDcastEventSayOther: false, MUDcastEventChannels: false, MUDcastEventInventory: false, "say": false, "": false, "Score": false,
		MUDcastEventConsume: false, MUDcastEventMovement: false, MUDcastEventTrade: false, MUDcastEventAutoloot: false,
	} {
		if got := everything.allows(cat); got != wantOK {
			t.Errorf("everything.allows(%q) = %v, want %v", cat, got, wantOK)
		}
	}
	// Inventory, which the request above does not ask for, is granted only
	// when the policy and the request both say so, and then allowed. So is
	// each everyday category.
	for name, category := range everydayEventCategoriesByName() {
		withCategory := DefaultMUDcastPolicy()
		for _, tc := range []struct{ policy, request, want bool }{
			{false, true, false}, {true, false, false}, {true, true, true},
		} {
			setEverydayPolicyField(&withCategory, name, tc.policy)
			request := MUDcastSharing{}
			setEverydaySharingField(&request, name, tc.request)
			got := withCategory.Narrow(request)
			if on := everydaySharingFields(got)[name]; on != tc.want || got.allows(category) != tc.want {
				t.Errorf("Narrow %s with policy=%v request=%v = %v (allows %v), want %v", name, tc.policy, tc.request, on, got.allows(category), tc.want)
			}
		}
	}
	withInventory := DefaultMUDcastPolicy()
	for _, tc := range []struct{ policy, request, want bool }{
		{false, true, false}, {true, false, false}, {true, true, true},
	} {
		withInventory.Inventory = tc.policy
		got := withInventory.Narrow(MUDcastSharing{Inventory: tc.request})
		if got.Inventory != tc.want || got.allows(MUDcastEventInventory) != tc.want {
			t.Errorf("Narrow with policy=%v request=%v = inventory %v (allows %v), want %v", tc.policy, tc.request, got.Inventory, got.allows(MUDcastEventInventory), tc.want)
		}
	}
	standard := everything
	standard.Score = "standard"
	if standard.allows(MUDcastEventScoreFull) || !standard.allows(MUDcastEventScore) {
		t.Error("standard score must carry score and not score_full")
	}
}

func TestSaveMUDcastPolicyValidatesAndChangesNothing(t *testing.T) {
	path := installMUDcastPolicyStore(t, t.TempDir())
	before := CurrentMUDcastPolicy()
	for name, p := range map[string]MUDcastPolicy{
		"score":  {Enabled: true, Score: "fulll", Say: "mine"},
		"say":    {Enabled: true, Score: "off", Say: "everyone!"},
		"empty":  {},
		"low":    {Score: "off", Say: "off", DelaySec: -1},
		"high":   {Score: "off", Say: "off", DelaySec: MUDcastMaxDelaySec + 1},
		"opaque": {Score: "off", Say: "off", Enabled: true, DelaySec: 1 << 40},
	} {
		if err := SaveMUDcastPolicy(p); !errors.Is(err, ErrMUDcastPolicyInvalid) {
			t.Errorf("SaveMUDcastPolicy(%s) = %v, want ErrMUDcastPolicyInvalid", name, err)
		}
	}
	if CurrentMUDcastPolicy() != before {
		t.Errorf("a rejected save changed the policy to %+v", CurrentMUDcastPolicy())
	}

	// Canonical form: trimmed and lower-cased, and persisted as given.
	p := DefaultMUDcastPolicy()
	p.DelaySec, p.Score, p.Say = 45, " FULL ", "Mine"
	if err := SaveMUDcastPolicy(p); err != nil {
		t.Fatalf("SaveMUDcastPolicy: %v", err)
	}
	p.Score, p.Say = "full", "mine"
	if got := CurrentMUDcastPolicy(); got != p {
		t.Errorf("after save CurrentMUDcastPolicy() = %+v, want %+v", got, p)
	}
	if err := LoadMUDcastPolicy(path); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := CurrentMUDcastPolicy(); got != p {
		t.Errorf("after reload CurrentMUDcastPolicy() = %+v, want %+v", got, p)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	wantPerm := os.FileMode(0o600)
	if runtime.GOOS == "windows" {
		// Windows reports writable files as 0666. Mode bits do not expose ACLs.
		wantPerm = 0o666
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != wantPerm {
		t.Errorf("policy file mode = %v, want regular file with permissions %04o", info.Mode(), wantPerm)
	}
}

func TestMUDcastPolicyStoreLoadFailsClosed(t *testing.T) {
	dir := t.TempDir()
	path := installMUDcastPolicyStore(t, dir)

	// Absent: the first-run defaults.
	if got := CurrentMUDcastPolicy(); got != DefaultMUDcastPolicy() {
		t.Errorf("absent file loaded %+v, want defaults", got)
	}
	for name, body := range map[string]string{
		"truncated":     `{"enabled":false,"delay_sec":30`,
		"not an object": `[]`,
		"unknown key":   `{"enabled":false,"combet":true,"score":"off","say":"off"}`,
		"bad enum":      `{"enabled":false,"score":"everyone","say":"off"}`,
		"oversized":     strings.Repeat(" ", mudcastPolicyMaxBytes+1),
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := LoadMUDcastPolicy(path); err == nil {
			t.Errorf("%s: LoadMUDcastPolicy succeeded, want error", name)
		}
		if got := CurrentMUDcastPolicy(); got.Enabled || got.Combat || got.Score != "off" || got.Say != "off" {
			t.Errorf("%s: policy after a damaged file = %+v, want streaming disabled and every category off", name, got)
		}
	}
	// A missing directory is not "no file": it is reported, and disabled.
	if err := LoadMUDcastPolicy(filepath.Join(dir, "no-such-dir", "mudcast-policy.json")); err == nil {
		t.Error("LoadMUDcastPolicy into a missing directory succeeded, want error")
	}
	if CurrentMUDcastPolicy().Enabled {
		t.Error("policy after an unloadable store is enabled, want disabled")
	}
}

func TestSaveMUDcastPolicyNeedsAStore(t *testing.T) {
	mudcastPolicies.mu.Lock()
	savedPath, savedPolicy := mudcastPolicies.path, mudcastPolicies.policy
	mudcastPolicies.path = ""
	mudcastPolicies.policy = DefaultMUDcastPolicy()
	mudcastPolicies.mu.Unlock()
	t.Cleanup(func() {
		mudcastPolicies.mu.Lock()
		mudcastPolicies.path, mudcastPolicies.policy = savedPath, savedPolicy
		mudcastPolicies.mu.Unlock()
	})
	if err := SaveMUDcastPolicy(DefaultMUDcastPolicy()); !errors.Is(err, ErrMUDcastPolicyUnconfigured) {
		t.Errorf("SaveMUDcastPolicy without a store = %v, want ErrMUDcastPolicyUnconfigured", err)
	}
}

func TestSaveMUDcastPolicyRejectedWhilePendingOrLive(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 1)
	baseLive, basePairing := MUDcastCounts()
	next := DefaultMUDcastPolicy()
	next.DelaySec = 31

	// Pending: the hub parks the device-code request, so the pairing stays
	// reserved for as long as the test needs.
	hub.gateDeviceCode()
	t.Cleanup(hub.releaseDeviceCode)
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", "{}")
	hub.waitDeviceCodeEntered(t)
	if live, pairing := MUDcastCounts(); live != baseLive || pairing != basePairing+1 {
		t.Fatalf("while pending MUDcastCounts() = (%d, %d), want (%d, %d)", live, pairing, baseLive, basePairing+1)
	}
	if err := SaveMUDcastPolicy(next); !errors.Is(err, ErrMUDcastPolicyBusy) {
		t.Fatalf("save while pending = %v, want ErrMUDcastPolicyBusy", err)
	}

	// Live: approval goes through, and the reservation moves with it.
	hub.releaseDeviceCode()
	if st := waitForGMCP(t, s, "MUDcast.PairCode"); st == "" {
		t.Fatal("no pair code")
	}
	waitForGMCP(t, s, "MUDcast.Status")
	if live, pairing := MUDcastCounts(); live != baseLive+1 || pairing != basePairing {
		t.Fatalf("while live MUDcastCounts() = (%d, %d), want (%d, %d)", live, pairing, baseLive+1, basePairing)
	}
	// Concurrent attempts: every one refused, and the policy unchanged.
	var wg sync.WaitGroup
	errs := make([]error, 32)
	for i := range errs {
		wg.Go(func() {
			errs[i] = SaveMUDcastPolicy(next)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if !errors.Is(err, ErrMUDcastPolicyBusy) {
			t.Errorf("concurrent save %d = %v, want ErrMUDcastPolicyBusy", i, err)
		}
	}
	if CurrentMUDcastPolicy() != DefaultMUDcastPolicy() {
		t.Error("a refused save changed the policy")
	}

	// Stopped: the same save is accepted, and the totals return to base.
	s.handleMUDcastStop()
	waitUntilMUDcast(t, "stream stopped", func() bool {
		live, pairing := MUDcastCounts()
		return live == baseLive && pairing == basePairing
	})
	if err := SaveMUDcastPolicy(next); err != nil {
		t.Fatalf("save after stop = %v, want nil", err)
	}
}

func TestMUDcastPairFreezesNarrowedScopeAndDelayFloor(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	pol := DefaultMUDcastPolicy()
	pol.DelaySec, pol.Prompt, pol.Channels, pol.Say = 45, false, true, "everyone"
	if err := SaveMUDcastPolicy(pol); err != nil {
		t.Fatal(err)
	}

	// The request asks for more than the policy allows; the stream is
	// granted the lesser of the two, and reports it. The policy here allows
	// everyone's say and channels; neither is granted (see Narrow).
	hub := newMockMUDcastHub(t, 0)
	s, status := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"full","say":"everyone","channels":true}}`)
	want := MUDcastSharing{Combat: true, Equipment: true, Socials: true, Score: "standard", Say: "mine"}
	if got := frozenSharing(s); got != want {
		t.Errorf("frozen scope = %+v, want %+v", got, want)
	}
	var st struct {
		Sharing *MUDcastSharing `json:"sharing"`
	}
	if err := json.Unmarshal([]byte(status), &st); err != nil {
		t.Fatal(err)
	}
	if st.Sharing == nil || *st.Sharing != want {
		t.Errorf("status sharing = %+v, want %+v (status %s)", st.Sharing, want, status)
	}
	// The policy's delay is the floor when the variable adds none, and the
	// attested minimum is the stream's own (it is what the hub enforces).
	if got := hubDelaySec(t, hub); got != 45 {
		t.Errorf("device-code delay = %d, want the policy floor 45", got)
	}
	s.handleMUDcastStop()

	// An explicit environment minimum stays a floor under a lower policy.
	hub = newMockMUDcastHub(t, 0)
	pairMUDcastLive(t, hub, 120, "{}")
	if got := hubDelaySec(t, hub); got != 120 {
		t.Errorf("device-code delay = %d, want the environment floor 120", got)
	}

	// A client may ask for a longer delay than either floor.
	hub = newMockMUDcastHub(t, 0)
	pairMUDcastLive(t, hub, 0, `{"delay_sec":300}`)
	if got := hubDelaySec(t, hub); got != 300 {
		t.Errorf("device-code delay = %d, want the requested 300", got)
	}
}

func TestMUDcastLegacyPairStaysRoomOnly(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	// Every policy category is on, as the defaults are.
	hub := newMockMUDcastHub(t, 0)
	s, status := pairMUDcastLive(t, hub, 0, `{"title":"no sharing object"}`)
	if strings.Contains(status, `"sharing"`) {
		t.Errorf("legacy status reports a sharing object: %s", status)
	}
	if got := frozenSharing(s); got != (MUDcastSharing{}) {
		t.Errorf("legacy stream froze a scope: %+v", got)
	}
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "You hit the rat.")
	s.captureMUDcastEvent(s.player, MUDcastEventPrompt, "<100hp 50m 100mv>")
	s.captureMUDcastStatsInventory(s.player)
	// The room view is the legacy stream's whole text, unchanged.
	captureTypedRoom(s)
	if got := waitMUDcastOutput(t, hub); got != lifecycleRoomText {
		t.Errorf("legacy stream text = %q, want the room view %q", got, lifecycleRoomText)
	}
	assertNoMUDcastOutput(t, hub, "legacy stream after event captures")
}

func TestMUDcastDisabledPolicyRefusesPairing(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	off := MUDcastPolicy{Score: "off", Say: "off"}
	if err := SaveMUDcastPolicy(off); err != nil {
		t.Fatal(err)
	}
	hub := newMockMUDcastHub(t, 0)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	s := newGMCPSession(t)
	s.EnableGMCP()
	drainQueued(t, s)
	_, before := MUDcastCounts()
	s.HandleGMCP("MUDcast.Pair", policyTestSharing)
	errJSON := waitForGMCP(t, s, "MUDcast.Error")
	if !strings.Contains(errJSON, `"disabled"`) {
		t.Errorf("pair under a disabled policy answered %s, want code \"disabled\"", errJSON)
	}
	if _, pairing := MUDcastCounts(); pairing != before {
		t.Errorf("refused pairing left a reservation: pairing = %d, want %d", pairing, before)
	}
}

func TestCaptureMUDcastEventScopeAndSafety(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)

	// Allowed categories, as the stream renders them: sanitized, trimmed,
	// one trusted colour per painted category, CRLF-terminated.
	for _, tc := range []struct {
		category, text, want string
	}{
		{MUDcastEventCombat, "You pound the rat hard.\r\nThe rat is dead!\r\n", "\x1b[31mYou pound the rat hard.\x1b[0m\r\n\x1b[31mThe rat is dead!\x1b[0m\r\n"},
		{MUDcastEventPrompt, "<100hp 50m 100mv>", "<100hp 50m 100mv>\r\n"},
		{MUDcastEventEquipment, "You are using:\r\n  a wooden sword\r\n", "\x1b[32mYou are using:\x1b[0m\r\n\x1b[32ma wooden sword\x1b[0m\r\n"},
		{MUDcastEventSocials, "Alice bows to you.", "\x1b[33mAlice bows to you.\x1b[0m\r\n"},
		{MUDcastEventScore, "Level: 5\r\n\r\nGold: 0\r\n", "Level: 5\r\nGold: 0\r\n"},
		{MUDcastEventSaySelf, "You say, 'hello'", "\x1b[33mYou say, 'hello'\x1b[0m\r\n"},
	} {
		s.captureMUDcastEvent(s.player, tc.category, tc.text)
		if got := waitMUDcastOutput(t, hub); got != tc.want {
			t.Errorf("%s rendered %q, want %q", tc.category, got, tc.want)
		}
	}

	// Everything the text can carry that a terminal acts on is removed;
	// the only escapes left are the category's own colour and reset.
	hostile := "\x1b]52;c;ZXhmaWxl\x07\x1b[41mBob\x1b[0m\x07\x1b(B says hi\x00\x7f\x9b\n\ttabbed"
	s.captureMUDcastEvent(s.player, MUDcastEventSaySelf, hostile)
	// The OSC paste, the background colour, the reset, the lone BEL, the
	// charset selection, NUL, DEL and the C1 byte are all gone; the tab and
	// the line break survive, as they do in the room view.
	if got := waitMUDcastOutput(t, hub); got != "\x1b[33mBob says hi\x1b[0m\r\n\x1b[33mtabbed\x1b[0m\r\n" {
		t.Errorf("hostile say rendered %q", got)
	}
	// An unpainted category keeps no colour at all, not one its text named.
	s.captureMUDcastEvent(s.player, MUDcastEventScore, "\x1b[31mred\x1b[0m")
	if got := waitMUDcastOutput(t, hub); got != "red\r\n" {
		t.Errorf("score kept a colour from its text: %q", got)
	}

	// Refused by the stream's scope: the default policy grants standard
	// score, so the extra fields are out; other people's speech and
	// channels are out whatever the scope says; unknown names are out.
	for _, cat := range []string{MUDcastEventScoreFull, MUDcastEventInventory, MUDcastEventConsume, MUDcastEventMovement, MUDcastEventTrade, MUDcastEventAutoloot, MUDcastEventSayOther, MUDcastEventChannels, "tell", "", "Combat"} {
		s.captureMUDcastEvent(s.player, cat, "must not be published")
	}
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, " \r\n\t ")
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "\x1b[31m\x1b[0m\x07")
	s.captureMUDcastEvent(nil, MUDcastEventCombat, "no player")
	assertNoMUDcastOutput(t, hub, "refused captures")

	// One event larger than a frame is dropped whole, not cut.
	s.captureMUDcastEvent(s.player, MUDcastEventScore, strings.Repeat("x", mudcastEventMaxBytes+10))
	assertNoMUDcastOutput(t, hub, "oversized capture")

	// Map and blackout: no event is published under either mask.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	waitUntilMUDcast(t, "map mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskMap && !s.mudcast.suppress.Load() })
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "under map")
	assertNoMUDcastOutput(t, hub, "event under map")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	waitUntilMUDcast(t, "blackout confirmed", func() bool { return s.mudcastMask() == mudcast.MaskBlackout })
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "under blackout")
	assertNoMUDcastOutput(t, hub, "event under blackout")
}

func TestCaptureMUDcastEventFollowsPolicyNarrowing(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	baseLive, _ := MUDcastCounts()
	pol := DefaultMUDcastPolicy()
	pol.Combat, pol.Score = false, "full"
	if err := SaveMUDcastPolicy(pol); err != nil {
		t.Fatal(err)
	}
	hub := newMockMUDcastHub(t, 0)
	// The client opts into combat and standard score; the policy has
	// combat off and full score on. Combat stays out, and score stays at
	// the requested standard: a wider policy never widens a request.
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "policy says no")
	s.captureMUDcastEvent(s.player, MUDcastEventScoreFull, "request says no")
	assertNoMUDcastOutput(t, hub, "narrowed captures")
	s.captureMUDcastEvent(s.player, MUDcastEventScore, "Level: 5")
	if got := waitMUDcastOutput(t, hub); got != "Level: 5\r\n" {
		t.Errorf("score = %q", got)
	}

	// Score off in the policy removes both score lanes even when asked.
	pol.Score = "off"
	s.handleMUDcastStop()
	waitUntilMUDcast(t, "stream stopped", func() bool {
		live, _ := MUDcastCounts()
		return live == baseLive
	})
	if err := SaveMUDcastPolicy(pol); err != nil {
		t.Fatal(err)
	}
	s2, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)
	s2.captureMUDcastEvent(s2.player, MUDcastEventScore, "no score")
	s2.captureMUDcastEvent(s2.player, MUDcastEventScoreFull, "no full score")
	assertNoMUDcastOutput(t, hub, "score off")
}

func TestMUDcastConfiguredAndCounts(t *testing.T) {
	SetMUDcastConfig(MUDcastConfig{})
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	if MUDcastConfigured() {
		t.Error("MUDcastConfigured() with no hub = true, want false")
	}
	SetMUDcastConfig(MUDcastConfig{HubURL: "https://hub.example.com", MinDelaySec: 90})
	if !MUDcastConfigured() {
		t.Error("MUDcastConfigured() with a hub = false, want true")
	}
	// No store installed: the configured minimum is the floor on its own,
	// and the built-in default policy's 30 does not raise it.
	if got := MUDcastDelayFloorSec(); got != 90 {
		t.Errorf("floor without a store = %d, want 90", got)
	}
	installMUDcastPolicyStore(t, t.TempDir())
	if got := MUDcastDelayFloorSec(); got != 90 {
		t.Errorf("floor with the default policy and a 90 minimum = %d, want 90", got)
	}
	SetMUDcastConfig(MUDcastConfig{HubURL: "https://hub.example.com", MinDelaySec: 0})
	if got := MUDcastDelayFloorSec(); got != 30 {
		t.Errorf("floor with the default policy and no minimum = %d, want 30", got)
	}
	live, pairing := MUDcastCounts()
	if live < 0 || pairing < 0 {
		t.Errorf("MUDcastCounts() = (%d, %d), want non-negative", live, pairing)
	}
}
