import { test } from "node:test";
import assert from "node:assert/strict";
import {
  clock,
  stamp,
  elapsed,
  runs,
  parseRef,
  matchRange,
} from "../src/text.ts";

test("preserves spacing, Latin-1 characters, prompt boundaries and SGR across blocks", () => {
  const first = runs("\x1b[1;31m  Café\t3\r\n");
  assert.deepEqual(first.parts, [
    { color: 31, bold: true, text: "  Café\t3\n" },
  ]);
  const next = runs("5H  100M 83V > \x1b[0m\n\r", false, first);
  assert.deepEqual(next.parts, [
    { color: 31, bold: true, text: "5H  100M 83V > " },
    { color: 0, bold: false, text: "\n" },
  ]);
  assert.equal(runs("\x1b[32m<em>&\x1b[0m", true).parts[0].text, "<em>&");
  assert.equal(runs("\x1b[31mPRIMARY\x1b[0m", true).parts[0].color, 0);
  assert.equal(
    runs("\x1b[2Jone\u202etwo")
      .parts.map((p) => p.text)
      .join(""),
    "onetwo",
  );
});
test("time and event addresses are explicit and never URL navigations", () => {
  assert.equal(clock(0), "No time");
  assert.equal(stamp(1000), "1970-01-01 00:00:01 UTC");
  assert.equal(elapsed(2 * 86400 * 1e6 + 9819000), "48:00:09");
  for (const k of ["a".repeat(32), "live:" + "a".repeat(32)]) {
    assert.deepEqual(parseRef("observer:" + k + "#18", "other"), {
      key: k,
      id: 18,
    });
    assert.deepEqual(parseRef("#5", k), { key: k, id: 5 });
  }
  for (const bad of [
    "0",
    "-2",
    "9999999999999999",
    "file:///secret",
    "https://game.example",
    "observer:q#1",
    "<b>",
  ]) {
    assert.throws(() => parseRef(bad, ""));
  }
});
test("highlights FTS phrases on the original characters", () => {
  for (const [text, q, want] of [
    ["Café!", "cafe", "Café"],
    ["áa Café!", "cAF", "Caf"],
    ["A guard  scratches you", "guard scr", "guard  scr"],
    ["Wren flees!", "flee", "flee"],
    ["Coffee, tea", "coffee tea", "Coffee, tea"],
    ["e\u0301tude", "e", "e\u0301"],
  ]) {
    const at = matchRange(text, q);
    assert.ok(at);
    assert.equal(text.slice(...at), want);
  }
  assert.equal(matchRange("west", "est"), undefined);
  assert.equal(matchRange("look", "*"), undefined);
});
