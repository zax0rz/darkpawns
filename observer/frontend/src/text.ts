export function clock(at: number) {
  return at ? new Date(at).toISOString().slice(11, 19) : "No time";
}
export function stamp(at: number) {
  return at
    ? new Date(at).toISOString().slice(0, 19).replace("T", " ") + " UTC"
    : "Unstamped";
}
export function elapsed(micros: number) {
  const seconds = Math.max(0, Math.floor(micros / 1000000));
  return [
    Math.floor(seconds / 3600),
    Math.floor(seconds / 60) % 60,
    seconds % 60,
  ]
    .map((n) => String(n).padStart(2, "0"))
    .join(":");
}
export function parseRef(text: string, key: string) {
  const match =
    /^(?:observer:((?:live:|sample:)?[a-f0-9]{32}))?#?(\d{1,16})$/.exec(
      text.trim(),
    );
  if (!match || Number(match[2]) < 1 || !Number.isSafeInteger(Number(match[2])))
    throw Error("Enter a positive event ID or an Observer link.");
  return { key: match[1] || key, id: Number(match[2]) };
}
export type Run = { text: string; color: number; bold: boolean };
// FTS5 matches accent-insensitive tokens, including a partial last word.
// Keep the original UTF-16 offsets so emphasis never changes game text.
export function matchRange(
  text: string,
  query: string,
): [number, number] | undefined {
  const tokens = /[\p{L}\p{N}][\p{L}\p{N}\p{M}]*/gu;
  const fold = (s: string) =>
    s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
  const words = Array.from(query.matchAll(tokens), (m) => fold(m[0]));
  if (!words.length) return;
  const matches = Array.from(text.matchAll(tokens));
  const values = matches.map((m) => fold(m[0]));
  for (let i = 0; i + words.length <= matches.length; i++) {
    if (
      !words.every((word, j) =>
        j + 1 === words.length
          ? values[i + j].startsWith(word)
          : word === values[i + j],
      )
    )
      continue;
    const end = matches[i + words.length - 1];
    let length = 0,
      units = 0;
    for (const char of end[0]) {
      const n = fold(char).length;
      if (n && units >= words[words.length - 1].length) break;
      units += n;
      length += char.length;
    }
    return [matches[i].index!, end.index! + length];
  }
}
// Accept SGR only. Treat escape sequences as data, never as terminal or HTML commands.
export function runs(
  raw: string,
  plain = false,
  initial = { color: 0, bold: false },
) {
  let { color, bold } = initial;
  const parts: Run[] = [];
  const src = raw
    .replace(/\r\n|\n\r|\r/g, "\n")
    .replace(
      /[\u0000-\u0008\u000b-\u001a\u001c-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g,
      "",
    );
  let offset = 0;
  function emit(end: number) {
    if (end <= offset) return;
    const text = src.slice(offset, end).replaceAll("\x1b", "");
    if (text)
      parts.push({ text, color: plain ? 0 : color, bold: !plain && bold });
  }
  for (const m of src.matchAll(/\x1b\[([0-9;]{0,24})([a-zA-Z])/g)) {
    emit(m.index!);
    offset = m.index! + m[0].length;
    if (m[2] !== "m") continue;
    for (const code of m[1].split(";").map(Number)) {
      if (!code) {
        color = 0;
        bold = false;
      } else if (code === 1) bold = true;
      else if (code === 22) bold = false;
      else if (code === 39) color = 0;
      else if (code >= 30 && code <= 37) color = code;
      else if (code >= 90 && code <= 97) {
        color = code - 60;
        bold = true;
      }
    }
  }
  emit(src.length);
  return { parts, color, bold };
}

// The errands Pawn Harness checks by itself.
export const goals: Record<string, string> = {
  "bread-water": "Buy bread, fill the water skin, come back",
  "water-bread": "Fill the water skin, buy bread, come back",
};

// A goal as its owner reads it.
export const said = (goal: string) => goals[goal] || goal;
// What the harness is sent for words typed or picked.
export const meant = (words: string) =>
  Object.keys(goals).find((k) => goals[k] === words) || words;

const endings: Record<string, string> = {
  completed: "Done",
  stopped: "Stopped",
  exhausted: "Ran out of time",
  escalated: "Gave up",
};
type Held = { Goal: string; State: string; Steps: number };
// What a run is called: the errand in it, or whoever was playing.
export const called = (t: { Name: string }, run?: Held) =>
  run?.Goal ? said(run.Goal).replace(/^./, (c) => c.toUpperCase()) : t.Name;
export const over = (run?: Held) => !!run && run.State in endings;
// How its errand went.
export const came = (run?: Held) =>
  run?.Goal
    ? (endings[run.State] ? endings[run.State] + ", " : "") +
      run.Steps +
      (run.Steps === 1 ? " step" : " steps")
    : "";
export function when(at: number, brief = false) {
  if (!at) return "";
  const d = new Date(at);
  const day = { month: "short", day: "numeric" } as const;
  const hour = { hour: "numeric", minute: "2-digit" } as const;
  if (!brief) return d.toLocaleString(undefined, { ...day, ...hour });
  return d.toDateString() === new Date().toDateString()
    ? d.toLocaleTimeString(undefined, hour)
    : d.toLocaleDateString(undefined, day);
}
