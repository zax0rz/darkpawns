// Run with OBSERVER_UI=1 go test -tags observerui -count=1 -run '^TestBrowser$' from observer/.
import { chromium } from "playwright";
import { capture } from "./media.mjs";
import { AxeBuilder } from "@axe-core/playwright";
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import path from "node:path";
const url = process.argv[2];
assert.match(url, /^http:\/\/127\.0\.0\.1:\d+$/);
const browser = await chromium.launch();
const context = await browser.newContext({
  viewport: { width: 1360, height: 860 },
  locale: "en-US",
  timezoneId: "UTC",
  reducedMotion: "reduce",
});
const page = await context.newPage();
page.setDefaultTimeout(5000);
const failures = [];
await context.route("**/*", (route) => {
  if (new URL(route.request().url()).origin === url) return route.continue();
  failures.push("Unexpected network request");
  return route.abort();
});
page.on("pageerror", (e) => failures.push(e.message));
const btn = (name) => page.getByRole("button", { name, exact: true });
const click = (name) => btn(name).click();
const key = (k) => page.keyboard.press(k);
const see = (text) => page.getByText(text, { exact: true }).first().waitFor();
const sheet = () => page.locator(".sheet").innerText();
async function event(id) {
  await page.locator('.line.selected [data-event="' + id + '"]').waitFor();
}
async function jump(id) {
  await page.locator(".time").click();
  const field = page.getByLabel("Event ID or moment link");
  await field.fill(String(id));
  await field.press("Enter");
  await event(id);
}
// The strip needs a live harness, so its two calls are answered here.
async function answers() {
  let open = [
    {
      ID: "m1",
      Step: 9,
      Name: "Wren",
      Track: "live:none",
      At: "2026-11-07T19:39:40Z",
      Text: 'Stuck trying to buy one loaf of bread. In: A Dimly Lit Hallway. Exits: north, south. Carrying: 28 coins, no bread, water skin empty. The game said: "The guard humiliates you, and blocks your way." Last tried: move south (no movement).',
    },
  ];
  const sent = [];
  let fail = true;
  await page.route("**/rpc", async (route) => {
    const { Method, Args } = route.request().postDataJSON();
    if (Method.endsWith(".Asking")) return route.fulfill({ json: open });
    if (!/\.(Answer|Agree)$/.test(Method)) return route.fallback();
    sent.push(Args);
    if (fail) return route.fulfill({ status: 400, body: "it was lost" });
    open = [];
    return route.fulfill({ json: null });
  });
  const strip = page.locator(".asking");
  await strip.getByRole("heading", { name: "Wren is stuck" }).waitFor();
  const seen = await strip.innerText();
  assert.match(seen, /Trying to buy one loaf of bread\./);
  assert.match(seen, /The guard humiliates you, and blocks your way\./);
  assert.match(seen, /Waiting since 19:39:40/);
  await audit("asking");
  await screenshot("asking");
  const full = page.viewportSize();
  await page.setViewportSize({ width: 760, height: 540 });
  await audit("asking small");
  await screenshot("asking-small");
  await page.setViewportSize(full);
  const field = page.getByLabel("What should Wren know or do next?");
  assert.equal(await btn("Send answer").isDisabled(), true);
  // Typing must not drive the player, and a new line must not send.
  await field.fill("Go around ");
  await field.press("Shift+Enter");
  await field.press("End");
  assert.equal(sent.length, 0);
  await field.fill("Go around by the bridge.");
  await field.press("Enter");
  await strip.locator("form").getByRole("alert").waitFor();
  assert.equal(await field.inputValue(), "Go around by the bridge.");
  fail = false;
  await click("Send answer");
  await see("You told Wren: Go around by the bridge.");
  assert.deepEqual(sent, [
    ["m1", 9, "Go around by the bridge."],
    ["m1", 9, "Go around by the bridge."],
  ]);
  assert.equal(await strip.count(), 0);
  // The same strip asks whether a goal is reached. Saying no needs no words.
  const claim = (Step) => [
    {
      ID: "m1",
      Step,
      Name: "Wren",
      Track: "live:none",
      At: "2026-11-07T19:41:02Z",
      Done: true,
      Text: "I think this is done: find the temple. In: The Temple Square. Exits: north, south. Carrying: 28 coins, no bread, water skin empty. Last tried: move north.",
    },
  ];
  open = claim(12);
  await strip.getByRole("heading", { name: "Wren may be done" }).waitFor();
  assert.match(await strip.innerText(), /Find the temple\./);
  await audit("claim");
  await screenshot("claim");
  await click("Not yet");
  await see("Wren is carrying on.");
  open = claim(20);
  await strip.waitFor();
  await page
    .getByLabel("If not, what is missing?")
    .fill("That is the square. Go inside.");
  await click("Not yet");
  await see("You told Wren: That is the square. Go inside.");
  open = claim(24);
  await strip.waitFor();
  await click("Yes, it’s done");
  await see("You agreed that Wren is done.");
  assert.deepEqual(sent.slice(2), [
    ["m1", 12, ""],
    ["m1", 20, "That is the square. Go inside."],
    ["m1", 24],
  ]);
  await page.unroute("**/rpc");
}
async function errands() {
  const wren = {
    ID: "",
    Name: "Wren",
    Goal: "",
    State: "",
    Room: "",
    Track: "",
    Step: 0,
    Terminal: false,
  };
  let outing = wren;
  let refuse = true;
  const calls = [];
  await page.route("**/rpc", async (route) => {
    const { Method, Args } = route.request().postDataJSON();
    if (Method.endsWith(".Outings")) return route.fulfill({ json: [outing] });
    if (Method.endsWith(".Start")) {
      calls.push(Args);
      if (refuse) {
        refuse = false;
        return route.fulfill({ status: 400, body: "the game did not open" });
      }
      return route.fulfill({ json: "m1" });
    }
    if (!Method.endsWith(".Stop")) return route.fallback();
    calls.push(Args);
    outing = { ...outing, State: "stopped", Terminal: true };
    return route.fulfill({ json: null });
  });
  const row = page.locator(".errand");
  // Reading an old run is no time to offer a new errand.
  await page.waitForResponse((r) => r.url().endsWith("/rpc"));
  assert.equal(await row.count(), 0);
  await page.locator(".run", { hasText: "Home" }).click();
  await row.getByRole("heading", { name: "Send Wren out" }).waitFor();
  await audit("errand ready");
  await screenshot("errand-ready");
  const box = row.getByLabel("What should Wren do?");
  await box.fill("temple");
  await click("Start");
  await row.getByText("Say it in two words or more.").waitFor();
  await audit("errand refused");
  assert.equal(calls.length, 0);
  await box.fill(" find  the temple ");
  await click("Start");
  await page.locator(".notice", { hasText: "The game did not open" }).waitFor();
  await btn("Start").waitFor();
  await click("Fill the water skin, buy bread, come back");
  await click("Start");
  await row.getByRole("heading", { name: "Getting Wren ready" }).waitFor();
  assert.equal(await btn("Start").isDisabled(), true);
  await screenshot("errand-preparing");
  outing = {
    ...wren,
    ID: "m1",
    Goal: "water-bread",
    State: "active",
    Room: "A Dimly Lit Hallway",
    Step: 7,
  };
  await row.getByRole("heading", { name: "Wren is out" }).waitFor();
  assert.match(await row.innerText(), /Step 7 · A Dimly Lit Hallway/);
  await audit("errand out");
  await screenshot("errand-out");
  await click("Stop errand");
  await row
    .getByRole("heading", { name: "Wren was stopped after 7 steps" })
    .waitFor();
  await btn("Start again").waitFor();
  outing = { ...outing, Silent: true };
  await row
    .getByRole("heading", { name: "Wren stopped after 7 steps" })
    .waitFor();
  assert.match(
    await row.innerText(),
    /The model didn't answer\. Check it in Settings\./,
  );
  await audit("errand silent");
  assert.deepEqual(calls, [
    ["Wren", "find the temple"],
    ["Wren", "water-bread"],
    ["Wren"],
  ]);
  const full = page.viewportSize();
  await page.setViewportSize({ width: 760, height: 540 });
  await fits("errand small");
  await screenshot("errand-small");
  await page.setViewportSize(full);
  await page.unroute("**/rpc");
  await row.waitFor({ state: "detached" });
}
async function modelSetup() {
  await click("Settings");
  await see("Retention");
  assert.equal(
    await page.locator(".models").count(),
    0,
    "no harness, no choice",
  );
  await click("Done");
  const model = (id, name, more) => ({
    id,
    name,
    key_name: id.toUpperCase() + "_KEY",
    has_key: true,
    works: false,
    latency_ms: 0,
    problem: "",
    Chosen: false,
    ...more,
  });
  let answer = { problem: "The key was refused" };
  const chosen = [];
  await page.route("**/rpc", async (route) => {
    const { Method, Args } = route.request().postDataJSON();
    if (Method.endsWith(".UseModel")) {
      chosen.push(Args[0]);
      if (chosen.length === 1)
        return route.fulfill({ status: 400, body: "the disk is full" });
      return route.fulfill({ json: null });
    }
    if (!Method.endsWith(".Models")) return route.fallback();
    const all = [
      model("first", "First model", { Chosen: true }),
      model("second", "Second model"),
      model("third", "Third model", { has_key: false }),
    ];
    return route.fulfill({
      json: all.map((m) => (m.id === Args[0] ? { ...m, ...answer } : m)),
    });
  });
  await click("Settings");
  const row = (name) => page.locator(".model", { hasText: name });
  await row("First model").waitFor();
  assert.equal(await row("First model").getByRole("radio").isChecked(), true);
  assert.equal(await row("Third model").getByRole("radio").isDisabled(), true);
  assert.match(await row("Third model").innerText(), /Needs a key: THIRD_KEY/);
  await click("Check Second model");
  await row("Second model").getByText("The key was refused").waitFor();
  answer = { works: true, latency_ms: 163 };
  await click("Check First model");
  await row("First model").getByText("Answered in 0.2 seconds").waitFor();
  await row("Second model").getByText("The key was refused").waitFor();
  await row("Second model").getByRole("radio").click();
  await page.locator(".notice", { hasText: "The disk is full" }).waitFor();
  assert.equal(await row("First model").getByRole("radio").isChecked(), true);
  await row("Second model").getByRole("radio").check();
  assert.deepEqual(chosen, ["second", "second"]);
  assert.equal(await row("First model").getByRole("radio").isChecked(), false);
  for (const r of await page.locator(".model").all()) {
    const name = await r.locator("label").boundingBox();
    const said = await r.locator("span").boundingBox();
    assert.ok(name.height < 30, "a model's name wrapped");
    if (said) assert.ok(name.x + name.width <= said.x, "text overlaps");
  }
  await audit("models");
  await screenshot("models");
  const full = page.viewportSize();
  await page.setViewportSize({ width: 760, height: 540 });
  await fits("models small");
  await page.setViewportSize(full);
  await page.unroute("**/rpc");
  await click("Done");
}
async function readerEdits(token) {
  await click("All runs");
  await openWren(false);
  const current = page.locator(".line.selected [data-event]");
  for (const [press, id] of [
    ["ArrowRight", 17],
    ["ArrowLeft", 16],
    ["Home", 1],
    ["End", 25],
  ]) {
    await current.focus();
    await key(press);
    await event(id);
    if (!(await current.evaluate((el) => el.matches(":focus"))))
      failures.push(press + " left keyboard focus behind");
  }
  await jump(16);
  await key("Control+b");
  const note = page.getByLabel("Private note");
  const draft = "Private draft at event 16";
  await note.fill(draft);
  await audit("draft");
  await click("Character");
  await click("Notes");
  if ((await note.inputValue()) !== draft)
    failures.push("Switching panels lost a draft");
  await note.fill(draft);
  await current.press("ArrowRight");
  await event(17);
  assert.equal(await note.inputValue(), "");
  await note.fill("Different draft at event 17");
  await current.press("ArrowLeft");
  await event(16);
  if ((await note.inputValue()) !== draft)
    failures.push("Stepping between events lost a draft");
  await current.press("Space");
  await btn("Pause").waitFor();
  await event(17);
  await key("Space");
  await btn("Play").waitFor();
  assert.equal(await page.locator(":focus").getAttribute("data-event"), "16");
  assert.equal(await note.inputValue(), "Different draft at event 17");

  await checkNoteSave(current, note);
  await jump(16);
  await note.fill(draft);
  await click("All runs");
  await openWren();
  if ((await note.inputValue()) !== draft)
    failures.push("Reopening the reader lost a draft");
  await checkDraftLifetime(token, note);
}
// The sample plays by itself, so a test stops it at a known event.
async function openSample() {
  await click("Watch a sample");
  await jump(16);
}
async function command(name, key = "") {
  await page.evaluate(
    ([name, key]) =>
      window.dispatchEvent(
        new CustomEvent("wails:command", { detail: { name, key } }),
      ),
    [name, key],
  );
}
async function openWren(notes = true) {
  await page.locator(".entry", { hasText: "Wren" }).click();
  await jump(16);
  if (notes) await click("Notes");
}
const rpc = (Method, ...Args) =>
  page.evaluate(
    async (body) => {
      const r = await fetch("/rpc", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!r.ok) throw Error(await r.text());
      return r.json();
    },
    { Method: "main.Desk." + Method, Args },
  );
async function checkNoteSave(current, note) {
  // An empty edit of a saved note is itself a draft.
  await current.press("ArrowRight");
  await event(18);
  assert.equal(await note.inputValue(), "Before the next prompt.");
  await note.clear();
  await click("Character");
  await click("Notes");
  assert.equal(await note.inputValue(), "");
  await click("Discard draft");
  assert.equal(await note.inputValue(), "Before the next prompt.");

  const failSave = (route) =>
    route.request().postDataJSON().Method === "main.Desk.Mark"
      ? route.fulfill({ status: 400, body: "Synthetic save failure" })
      : route.fallback();
  await page.route(url + "/rpc", failSave);
  await note.fill("Retry this edit");
  await click("Save note");
  await page
    .getByRole("alert")
    .filter({ hasText: "Synthetic save failure" })
    .waitFor();
  await page.unroute(url + "/rpc", failSave);
  await click("Character");
  await click("Notes");
  assert.equal(await note.inputValue(), "Retry this edit");
  // Hold the real save response while moving the cursor. Completing the
  // previous save must not pull us back or replace the newer edit.
  const saved = page.locator(".hit strong");
  await saved.filter({ hasText: "Before the next prompt." }).waitFor();
  const pending = Promise.withResolvers();
  const deferSave = async (route) => {
    if (route.request().postDataJSON().Method !== "main.Desk.Mark")
      return route.fallback();
    const response = await route.fetch();
    await pending.promise;
    return route.fulfill({ response });
  };
  await page.route(url + "/rpc", deferSave);
  await click("Save note");
  await current.press("ArrowLeft");
  await event(17);
  await note.fill("Keep this newer edit");
  pending.resolve();
  await saved.filter({ hasText: "Retry this edit" }).waitFor();
  await page.unroute(url + "/rpc", deferSave);
  assert.equal(await current.getAttribute("data-event"), "17");
  assert.equal(await note.inputValue(), "Keep this newer edit");
  await current.press("ArrowRight");
  await event(18);
  assert.equal(await note.inputValue(), "Retry this edit");
  assert.equal(await btn("Discard draft").count(), 0);
  await note.fill("Remove this edit with its bookmark");
  await click("Remove");
  await btn("Bookmark").waitFor();
  assert.equal(await note.inputValue(), "");
}
async function checkDraftLifetime(token, note) {
  // The disposable Desk never connects. Keep the real Library response and
  // simulate only its interrupted link and the unavailable Logout RPC.
  let interrupted = true;
  await page.route(url + "/rpc", async (route) => {
    const { Method } = route.request().postDataJSON();
    if (Method === "main.Desk.Logout") {
      interrupted = false;
      return route.fulfill({ contentType: "application/json", body: "null" });
    }
    if (Method === "main.Desk.Library" && interrupted) {
      const response = await route.fetch();
      const lib = await response.json();
      lib.Status.Origin = "https://offline.example.org";
      lib.Status.State = "server unreachable";
      return route.fulfill({ response, json: lib });
    }
    return route.fallback();
  });
  await see("Interrupted");
  await click("Settings");
  await click("Sign out");
  await see("Offline");
  assert.equal(interrupted, false);
  await click("All runs");
  await openWren();
  assert.equal(await note.inputValue(), "");

  // Saving the run again recreates Wren with the same key.
  await note.fill("Discard on delete");
  await click("All runs");
  await click("Delete Wren");
  await click("Delete run");
  await btn("Delete Wren").waitFor({ state: "detached" });
  await rpc("Seed");
  await openWren();
  assert.equal(await note.inputValue(), "");
  await note.fill("Keep in memory only");
  await page.unrouteAll({ behavior: "wait" });
  await page.reload();
  await click("All runs");
  await openWren();
  assert.equal(await note.inputValue(), "");
}
// The column names runs by their errands and opens them playing.
async function column() {
  const key = (n) => String(n).repeat(32);
  const run = (n, more) => ({
    Key: key(n),
    Origin: "https://game.example.org",
    Run: "r",
    ID: key(n),
    Name: "Wren",
    Build: "",
    Format: "Observer v1",
    First: 1,
    Last: 25,
    Updated: 1000 * n,
    StartTick: 0,
    EndTick: 0,
    Ended: true,
    Favorite: false,
    Partial: false,
    Incomplete: false,
    HP: 5,
    MaxHP: 21,
    ...more,
  });
  const sample = await rpc("Demo");
  let sessions = [];
  const stars = [];
  await page.route(url + "/rpc", async (route) => {
    const { Method, Args } = route.request().postDataJSON();
    const real = Args[0]?.Key;
    if (Method.endsWith(".Read") && /^[1-9]{32}$/.test(real)) {
      const view = await rpc("Read", { ...Args[0], Key: sample });
      view.Track = { ...view.Track, Key: real, Name: "Wren", Format: "" };
      return route.fulfill({ json: view });
    }
    if (Method.endsWith(".Trace")) return route.fulfill({ json: [] });
    if (Method.endsWith(".Favorite")) {
      stars.push(Args);
      return route.fulfill({ json: null });
    }
    if (!Method.endsWith(".Library")) return route.fallback();
    const lib = await (await route.fetch()).json();
    lib.Status = {
      State: "Connected",
      Origin: "https://game.example.org",
      Run: "r",
      Recording: true,
      Sessions: sessions,
    };
    lib.Archives = [run(1), run(2), run(3), run(4)];
    lib.Runs = {
      [key(1)]: { Goal: "find the bank", State: "completed", Steps: 8 },
      [key(2)]: { Goal: "bread-water", State: "stopped", Steps: 1 },
      [key(3)]: { Goal: "", State: "", Steps: 0 },
    };
    return route.fulfill({ json: lib });
  });
  await page.reload();
  await see("Nobody is playing");
  const list = page.locator(".lists .run");
  await list.nth(3).waitFor();
  const names = await list.locator("strong").allInnerTexts();
  assert.deepEqual(names, [
    "Nobody yet",
    "Wren",
    "Buy bread, fill the water skin, come back",
    "Find the bank",
  ]);
  assert.match(await list.nth(2).innerText(), /Stopped, 1 step ·/);
  assert.match(await list.nth(3).innerText(), /Done, 8 steps ·/);
  await audit("column");
  await screenshot("column");
  await list.nth(3).click();
  await page.locator("h1", { hasText: "Find the bank" }).waitFor();
  await btn("Pause").waitFor();
  await command("open", key(2));
  await page.locator("h1", { hasText: "Buy bread" }).waitFor();
  await command("favorite", key(2));
  await command("delete", key(2));
  await btn("Delete run").waitFor();
  await audit("delete in column");
  await click("Cancel");
  assert.deepEqual(stars, [[key(2), true]]);
  await command("runs");
  await btn("Show runs").waitFor();
  await command("runs");
  // Someone who signs in while an old run is open does not take its place.
  sessions = [
    { Track: run(5, { Ended: false }), Status: "Following", Recording: true },
  ];
  await see("Live");
  assert.match(await page.locator("h1").innerText(), /Buy bread/);
  await list.first().click();
  await page.locator("h1", { hasText: "Wren" }).waitFor();
  assert.equal(await page.locator(".transport").count(), 0);
  assert.deepEqual(await page.locator(".margin nav button").allInnerTexts(), [
    "Character",
  ]);
  await audit("live");
  await screenshot("live");
  // The game writes 80 columns. They fit while watching and while reading back.
  const columns = () =>
    page.evaluate(async () => {
      await new Promise((r) => requestAnimationFrame(() => setTimeout(r, 50)));
      const body = document.querySelector(".crt .line.game .body");
      const probe = body.appendChild(document.createElement("span"));
      probe.textContent = "0".repeat(80);
      probe.style.whiteSpace = "pre";
      const one = probe.getBoundingClientRect().width / 80;
      probe.remove();
      return Math.floor(body.clientWidth / one || 0);
    });
  await page.addStyleTag({ content: ".line .body { display: block }" });
  for (const width of [1360, 1280, 1216, 1100]) {
    await page.setViewportSize({ width, height: 860 });
    for (const mode of ["watching", "reading back"]) {
      const n = await columns();
      console.log(width, mode, n, "columns");
      if (n < 80) failures.push([width, mode, n + " columns"]);
      await click("Playback");
    }
  }
  for (const [width, height] of [
    [1024, 600],
    [760, 540],
  ]) {
    await page.setViewportSize({ width, height });
    await fits("live " + width);
    await screenshot("live-" + width);
  }
  await click("Show runs");
  await audit("drawer");
  await screenshot("drawer");
  await list.last().click();
  await page.locator(".runs").waitFor({ state: "detached" });
  await page.locator("h1", { hasText: "Find the bank" }).waitFor();
  await page.setViewportSize({ width: 1360, height: 860 });
  await page.unrouteAll({ behavior: "wait" });
  await page.reload();
}
async function screenshot(name) {
  await capture(page, name);
  const dest = process.env.OBSERVER_SCREENSHOTS;
  if (!dest) return;
  await mkdir(dest, { recursive: true });
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await page.screenshot({
    path: path.join(dest, name + ".png"),
    animations: "disabled",
  });
}
// Every screen is checked in both shades.
async function audit(label) {
  await page.emulateMedia({ colorScheme: "dark" });
  await inspect(label + ", dark");
  await page.emulateMedia({ colorScheme: "light" });
  await inspect(label);
}
async function inspect(label) {
  const results = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"])
    .analyze();
  console.log(
    label,
    results.passes.length,
    "axe rules passed,",
    results.violations.length,
    "violations",
  );
  for (const issue of results.violations) {
    failures.push([
      label,
      issue.id,
      issue.nodes.slice(0, 3).map((n) => n.target + " " + n.failureSummary),
    ]);
  }
}
async function fits(label) {
  await page.evaluate(
    () =>
      new Promise((done) =>
        requestAnimationFrame(() => requestAnimationFrame(() => done())),
      ),
  );
  await page.evaluate(() => document.fonts.ready);
  const geometry = await page.evaluate(() => {
    const body = document.documentElement;
    const excess = body.scrollWidth - body.clientWidth;
    const bad = [
      ...document.querySelectorAll(
        ".controls,.time,.focus,.line,.crt,.dock,.entry,.margin nav,.stepset,.trace,.session,.scrub,.stage,.prompt,.lists,.run",
      ),
    ]
      .filter((el) => el.scrollWidth > el.clientWidth + 3)
      .map((el) => el.className)
      .slice(0, 4);
    const vp = document.querySelector(".crt")?.getBoundingClientRect();
    const current = document
      .querySelector(".selected")
      ?.getBoundingClientRect();
    return {
      excess,
      bad,
      active:
        !vp ||
        !current ||
        (current.bottom <= vp.bottom + 2 && current.bottom > vp.top),
    };
  });
  console.log(label, JSON.stringify(geometry));
  if (geometry.excess > 1 || geometry.bad.length || !geometry.active)
    failures.push([label, geometry]);
}
try {
  await page.goto(url);
  await see("Connect to a game");
  await screenshot("first");
  await audit("first");
  await fits("first");
  const address = page.getByLabel("Server address");
  const token = page.getByLabel("Observer token", { exact: true });
  for (const [site, text] of [
    ["offline", "Server unreachable"],
    ["stock", "Observer v1 unavailable"],
  ]) {
    await address.fill("https://" + site + ".example.org");
    await click("Check compatibility");
    await page.getByRole("alert").filter({ hasText: text }).waitFor();
    await click("Dismiss");
  }
  await token.fill("f".repeat(64));
  await click("Connect");
  await page
    .getByRole("alert")
    .filter({ hasText: "Access denied or expired" })
    .waitFor();
  assert.equal(await token.inputValue(), "");
  await fits("permission denied");
  await audit("permission denied");
  await screenshot("denied");
  await click("Dismiss");
  await page.reload();
  await see("Connect to a game");
  for (
    let i = 0;
    i < 10 &&
    !(await btn("Watch a sample").evaluate((el) => el.matches(":focus")));
    i++
  )
    await key("Tab");
  assert(
    await btn("Watch a sample").evaluate((el) => el.matches(":focus-visible")),
  );
  await key("Enter");
  await btn("Pause").waitFor();
  await jump(16);
  await page.waitForFunction(
    () => document.querySelectorAll(".trace path.steps[d^=M]").length === 3,
  );
  assert.match(await sheet(), /5 \/ 21/);
  assert.equal(await page.locator(".trace").count(), 3);
  assert.equal(await page.locator(".crt").getAttribute("aria-live"), "off");
  await screenshot("reading");
  await audit("reader");
  await fits("reader");
  await page.locator(".crt").focus();
  await key("Home");
  await event(1);
  await key("End");
  await event(25);
  await jump(16);
  await page.locator(".crt").focus();
  await key("ArrowLeft");
  await event(15);
  await audit("selected combat text");
  await page.getByRole("slider").press("ArrowRight");
  await event(16);
  await page.locator(".crt").focus();
  await key("ArrowRight");
  await event(17);
  assert.match(await page.locator(".selected").innerText(), /Input.*flee/s);
  await key("Shift+ArrowRight");
  await event(18);
  assert.match(await page.locator(".selected").innerText(), /Executed.*flee/s);
  await key("Alt+ArrowLeft");
  await event(14);
  await key("Shift+ArrowLeft");
  await event(10);
  await key("Alt+ArrowRight");
  await event(11);
  // Folding starts on. A choice of view must not move the event being read.
  for (const on of ["false", "true"]) {
    await click("Fold checks");
    await page
      .locator(`button[aria-pressed="${on}"]`, { hasText: "Fold checks" })
      .waitFor();
    await event(11);
  }
  await click("Plain text");
  assert.equal(await page.locator(".crt .c31").count(), 0);
  await click("Plain text");
  await jump(4);
  assert.doesNotMatch(await sheet(), /brass key/);
  await jump(16);
  assert.match(await sheet(), /brass key/);
  await click("Hester");
  await page.locator("h1", { hasText: "Hester" }).waitFor();
  await see("You lost your concentration!");
  await click("Rook");
  await page.locator("h1", { hasText: "Rook" }).waitFor();
  await click("Wren");
  await event(16);
  await click("Solo");
  assert.equal(await page.locator(".trace").count(), 1);
  await click("Show party");
  await key("Control+f");
  const search = page.getByLabel("Search Wren");
  await search.fill("neverlisted");
  await see("No matching events.");
  await search.fill("flee");
  await page.locator(".hit mark").first().waitFor();
  await page.getByLabel("Event category").selectOption("command");
  await page.waitForFunction(
    () => document.querySelectorAll(".hit").length === 2,
  );
  await screenshot("find");
  await audit("search");
  await page.locator(".hit").first().click();
  await event(18);
  await click("Clear");
  await event(18);
  await page.getByText("Time range · UTC").click();
  await page.getByLabel("From", { exact: true }).fill("2026-11-07T19:39:38");
  await page.getByLabel("Until", { exact: true }).fill("2026-11-07T19:39:38");
  await page.waitForFunction(
    () => document.querySelectorAll(".hit").length === 3,
  );
  await click("Clear");
  await event(18);
  await key("Control+b");
  await page.getByLabel("Private note").fill("Before the next prompt.");
  await click("Bookmark");
  await page.getByRole("alert").filter({ hasText: "Bookmark saved" }).waitFor();
  await click("Dismiss");
  await page.locator(".hit strong").waitFor();
  await audit("notes");
  await click("Source");
  await see("interpreter · executed");
  await audit("source");
  await click("Toggle details");
  assert.equal(await page.locator(".margin").count(), 0);
  await click("Toggle details");
  await page.locator(".crt").focus();
  await key("End");
  await event(25);
  await page.getByLabel("Playback speed").selectOption("16");
  await click("Play");
  await event(1);
  await click("Pause");
  await jump(16);
  await page.locator(".time").click();
  await page.getByLabel("UTC date and time").fill("2026-11-07T19:39:26");
  await click("Go UTC");
  await event(6);
  await jump(16);
  for (const [width, height] of [
    [3200, 1220],
    [1280, 720],
    [1024, 600],
    [760, 540],
  ]) {
    await page.setViewportSize({ width, height });
    await fits("reader " + width);
    await screenshot("reader-" + width);
  }
  for (let i = 0; i < 6; i++) await command("larger");
  await fits("minimum at 160%");
  await screenshot("reader-zoom");
  await click("Back");
  // Nothing of the sample stays behind.
  await see("Connect to a game");
  assert.equal(await page.locator(".runs").count(), 0);
  const wren = await rpc("Seed");
  await rpc("Mark", wren, 18, "Before the next prompt.", false);
  await btn("Show runs").waitFor();
  await command("settings");
  await fits("settings at 160%");
  await click("160%");
  await click("Done");
  await command("library");
  // The library refreshes on a timer, so it can first show a half-made sample.
  await page.waitForFunction(
    () => document.querySelectorAll(".entry").length === 8,
  );
  await fits("library 760");
  await page.setViewportSize({ width: 1360, height: 860 });
  await btn("Hide runs").waitFor();
  await audit("library");
  await screenshot("library");
  await click("Find in recordings");
  await page.getByLabel("Search saved transcripts").fill("flee");
  await page.getByLabel("Recorded character").selectOption("Wren");
  await page.waitForFunction(
    () => document.querySelectorAll(".archive .hit").length === 3,
  );
  await audit("search across recordings");
  await page.locator(".archive .hit").last().click();
  await event(17);
  await page.locator(".selected mark").waitFor();
  await click("All runs");
  await click("Favorite Wren");
  await page.getByLabel("Run filter").selectOption("Favorites");
  await page.waitForFunction(
    () => document.querySelectorAll(".entry").length === 1,
  );
  await page.getByLabel("Run filter").selectOption("All");
  await key("Control+f");
  await page.keyboard.type("Wren");
  await key("Enter");
  await event(25);
  await click("Notes");
  await page.locator(".hit strong").click();
  await event(18);
  await click("Settings");
  await audit("settings");
  // The page follows the desktop until its owner picks a shade.
  const ground = () =>
    page.evaluate(
      () => getComputedStyle(document.documentElement).backgroundColor,
    );
  const [light, dark] = ["rgb(244, 241, 235)", "rgb(28, 26, 25)"];
  assert.equal(await ground(), light);
  await page.emulateMedia({ colorScheme: "dark" });
  assert.equal(await ground(), dark);
  await click("Light");
  assert.equal(await ground(), light);
  await page.emulateMedia({ colorScheme: "light" });
  await click("Dark");
  assert.equal(await ground(), dark);
  assert.equal(await page.evaluate(() => localStorage.getItem("look")), "dark");
  await click("Match the desktop");
  assert.equal(await ground(), light);
  await page.getByLabel("Days to keep").fill("60");
  await click("Apply and prune");
  await event(18);
  await click("All runs");
  // Only Perrin has a harness in this fixture. Its choices follow the cursor.
  assert.equal(await btn("Choices").count(), 0);
  await page.locator(".entry", { hasText: "Perrin" }).locator("strong").click();
  const deciding = page.locator(".deciding");
  await deciding.locator("h2", { hasText: "ask for help" }).waitFor();
  assert.match(await deciding.innerText(), /Go around by the bridge\./);
  await audit("decisions");
  await screenshot("decisions");
  await page.locator(".deciding .hit", { hasText: "move south" }).click();
  await deciding.locator("h2", { hasText: "move south" }).waitFor();
  const seen = await deciding.innerText();
  assert.match(seen, /88%/);
  assert.match(seen, /<1%/);
  assert.match(seen, /The guard humiliates you, and blocks your way\./);
  assert.doesNotMatch(seen, /bridge/, "a later choice showed early");
  await key("Home");
  await see("No decision had been made by this point in the recording.");
  await click("All runs");
  await click("Delete Fen");
  await click("Delete run");
  await page.waitForFunction(
    () => document.querySelectorAll(".entry").length === 7,
  );
  await readerEdits(token);
  await answers();
  await errands();
  await column();
  await modelSetup();
  assert.deepEqual(failures, []);
} catch (e) {
  console.error(failures);
  console.error((await page.locator("body").innerText()).slice(-900));
  await screenshot("error");
  throw e;
} finally {
  await browser.close();
}
