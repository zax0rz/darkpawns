import {
  memo,
  useEffect,
  useRef,
  useState,
  useCallback,
  useLayoutEffect,
  type ReactNode,
} from "react";
import {
  Play,
  Pause,
  SkipForward,
  SkipBack,
  ChevronsLeft,
  ChevronsRight,
  Bookmark,
  PanelRight,
  Search,
  Link2,
  ArrowRight,
  Download,
  StepBack,
  StepForward,
} from "lucide-react";
import {
  api,
  type Line,
  type Decisions,
  type Library,
  type Point,
  type View,
  type Hit,
  type Filter,
} from "./api";
import Deciding from "./Deciding";
import { Events } from "@wailsio/runtime";
import type { NoteDrafts, Place } from "./App";
import { emptyFilter as empty, highlight as mark } from "./Archive";
import {
  called,
  over,
  came,
  clock,
  elapsed,
  parseRef,
  runs,
  stamp,
  when,
} from "./text";

type Props = {
  start: Place;
  go: (key: string, id?: number, follow?: boolean, mode?: string) => void;
  lib: Library;
  nav: ReactNode;
  drafts: NoteDrafts;
  report: (e: unknown) => void;
};
type Jump = (id: number, mode?: string, follow?: boolean) => void;
const lineNames: Record<string, string> = {
  received: "Input",
  executed: "Executed",
  automatic: "Automatic",
  automation: "Automation",
  pager: "Pager",
  round: "Round",
  omitted: "Filtered",
  decision: "Decision",
  checks: "Checks",
  damage: "Damage",
  tick: "Tick",
};
const tabs = ["Character", "Find", "Notes", "Source"];
const draftLimit = 100;
function lastLine(v: View) {
  return v.Lines![v.Lines!.length - 1];
}
const Transcript = memo(function Transcript({
  view,
  jump,
  freeze,
  plain,
  fold,
  term,
}: {
  view: View;
  jump: Jump;
  freeze: () => void;
  plain: boolean;
  fold: boolean;
  term: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [older, setOlder] = useState<Line[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const offset = useRef(0);
  const pinned = useRef(true);
  const active = useRef(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    let frame = 0;
    const bottom = () => {
      if (!pinned.current) return;
      el.scrollTop = el.scrollHeight;
      // WebKit can finish rewrapping lines after the container resize.
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        if (pinned.current) el.scrollTop = el.scrollHeight;
      });
    };
    const obs = new ResizeObserver(bottom);
    obs.observe(el);
    document.fonts.ready.then(bottom);
    return () => {
      cancelAnimationFrame(frame);
      obs.disconnect();
    };
  }, []);
  useLayoutEffect(() => {
    active.current++;
    pinned.current = true;
    setLoading(false);
    offset.current = 0;
    setOlder([]);
    setError("");
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [view.ID, view.Track.Key, fold]);
  useLayoutEffect(() => {
    const el = ref.current;
    if (el && offset.current) {
      el.scrollTop = el.scrollHeight - offset.current;
      offset.current = 0;
    }
  }, [older]);
  const lines = [...older, ...view.Lines!];
  async function previous() {
    pinned.current = false;
    freeze();
    setLoading(true);
    const id = active.current;
    try {
      const prev = await api.Read({
        Key: view.Track.Key,
        ID: lines[0].From,
        Mode: "previous",
        Fold: fold,
      });
      const el = ref.current;
      if (id === active.current && el && prev.Lines) {
        offset.current = el.scrollHeight - el.scrollTop;
        setOlder([...prev.Lines, ...older].slice(-560));
      }
    } catch {
      if (id === active.current) setError("Earlier history unavailable.");
    } finally {
      if (id === active.current) setLoading(false);
    }
  }
  let ansi = { color: 0, bold: false };
  const all = lines.map((l) => {
    const e = l.Event;
    const isGame = e.Kind === "prompt" || e.Kind === "output";
    const styled = runs(e.Text, plain, ansi);
    if (isGame) ansi = styled;
    const label = Object.hasOwn(lineNames, e.Kind) ? lineNames[e.Kind] : e.Kind;
    const selected = view.ID === e.ID;
    return (
      <div
        key={e.ID}
        className={
          "line " + (isGame ? "game " : "meta ") + (selected ? "selected" : "")
        }
      >
        {l.Flag && <div className="flag">{l.Flag}</div>}
        <button
          tabIndex={selected ? 0 : -1}
          className="at"
          title={"Go to #" + e.ID + " · " + e.Source}
          data-event={e.ID}
          aria-label={
            "Go to event #" +
            e.ID +
            (e.At ? " at " + clock(e.At) + " UTC" : "") +
            (l.Marked ? ", bookmarked" : "")
          }
          aria-current={selected ? "step" : undefined}
          onClick={() => jump(e.ID)}
        >
          {l.Marked ? <Bookmark size={12} fill="currentColor" /> : null}
          {e.At ? clock(e.At) : "#" + e.ID}
        </button>
        <span
          className="body"
          onDoubleClick={() => {
            if (!window.getSelection()?.toString()) jump(e.ID);
          }}
        >
          {!isGame && (
            <span className={"kind " + l.Category}>
              {label}
              {e.Source === "alias" ? " · alias" : ""}{" "}
            </span>
          )}
          {styled.parts.map((p, i) => (
            <span key={i} className={"c" + p.color + (p.bold ? " bright" : "")}>
              {mark(p.text, term)}
            </span>
          ))}
          {e.Vitals && (
            <span>
              {" "}
              {e.Vitals.HP}/{e.Vitals.MaxHP} HP
            </span>
          )}
        </span>
      </div>
    );
  });
  return (
    <div
      className="crt"
      ref={ref}
      tabIndex={0}
      role="region"
      aria-label={view.Track.Name + " transcript"}
      aria-live="off"
      onWheel={(e) => {
        if (e.deltaY < 0) {
          pinned.current = false;
          freeze();
        }
      }}
      onScroll={(ev) => {
        const el = ev.currentTarget;
        // Resizing also generates scroll events. Only explicit reader
        // input may unpin the current event.
        if (el.scrollHeight - el.clientHeight - el.scrollTop <= 4)
          pinned.current = true;
      }}
      onPointerDown={() => {
        pinned.current = false;
        freeze();
      }}
      onKeyDown={(e) => {
        if (["PageUp", "ArrowUp"].includes(e.key)) {
          pinned.current = false;
          freeze();
        }
      }}
    >
      {lines[0].From > view.Track.First && (
        <button
          className="earlier"
          disabled={loading}
          onClick={() => {
            if (older.length >= 560) jump(lines[0].From, "previous");
            else void previous();
          }}
        >
          {loading
            ? "Loading…"
            : older.length >= 560
              ? "Go to earlier events"
              : "Load earlier events"}
        </button>
      )}
      {error && <p>{error}</p>}
      {all}
    </div>
  );
});
function Sheet({ v }: { v: View }) {
  const st = v.Sheet;
  const vit = st?.Vitals;
  const metrics = vit
    ? ([
        ["HP", vit.HP, vit.MaxHP],
        ["Mana", vit.Mana, vit.MaxMana],
        ["Move", vit.Move, vit.MaxMove],
      ] as const)
    : [];
  return (
    <section className="sheet">
      <div className="sheethead">
        <h2>{v.Track.Name}</h2>
        {st?.Level ? <span>Level {st.Level}</span> : null}
      </div>
      {st?.Class && (
        <p>
          {st.Race} {st.Class}
        </p>
      )}
      {(v.StateID && v.StateID !== v.ID) ||
      (v.VitalsID && v.VitalsID !== v.ID) ? (
        <small className="asof">
          {v.StateID ? "Last sheet #" + v.StateID : ""}
          {v.VitalsID ? (v.StateID ? " · " : "") + "Vitals #" + v.VitalsID : ""}
        </small>
      ) : null}
      {vit && (
        <div className="vitals">
          {metrics.map(([name, x, max]) => (
            <div
              key={name}
              className={name === "HP" && x <= Number(st?.Wimpy) ? "low" : ""}
            >
              <span>{name}</span>
              <span className="bar">
                <span
                  style={{
                    width:
                      (max > 0
                        ? Math.max(0, Math.min(100, (100 * x) / max))
                        : 0) + "%",
                  }}
                />
              </span>
              <code>{max ? x + " / " + max : "Unknown"}</code>
            </div>
          ))}
        </div>
      )}
      {!v.StateID ? (
        <p className="hint">
          No complete sheet at this event.
          {vit ? " Only the recorded vitals are available." : ""}
        </p>
      ) : (
        st && (
          <>
            <dl>
              <dt>Wimpy</dt>
              <dd>{st.Wimpy || "Off"}</dd>
              <dt>Experience</dt>
              <dd>{st.XP.toLocaleString()}</dd>
              <dt>Gold carried</dt>
              <dd>{st.Gold}</dd>
            </dl>
            <section className="place">
              <h3>{st.Room || "Room unavailable"}</h3>
              {st.Exits && (
                <p>Exits · {st.Exits.join("  ").toUpperCase() || "None"}</p>
              )}
              <p>
                {st.Position}
                {st.Target ? " Target · " + st.Target : ""}
              </p>
            </section>
            {[
              ["Inventory", st.Inventory],
              ["Equipment", st.Equipment],
              ["Abilities", st.Abilities],
              ["Effects", st.Effects],
            ].map(([name, items]) => (
              <details key={String(name)} open={name === "Inventory"}>
                <summary>
                  {name}
                  <code>{items?.length ?? "?"}</code>
                </summary>
                {Array.isArray(items) && items.length ? (
                  <ul>
                    {items.map((x, i) => (
                      <li key={i}>{x}</li>
                    ))}
                  </ul>
                ) : (
                  <p>{items ? "None shown" : "Unknown"}</p>
                )}
              </details>
            ))}
            <details>
              <summary>Skills &amp; spells</summary>
              <pre>{st.Practice || "Unavailable"}</pre>
            </details>
          </>
        )
      )}
    </section>
  );
}
function Results({
  v,
  jump,
  notes,
  drafts,
  onMarked,
  query,
  setQuery,
  report,
}: {
  v: View;
  jump: Jump;
  notes: boolean;
  drafts: NoteDrafts;
  onMarked: (id: number, note: string | null) => void;
  query: Filter;
  setQuery: (f: Filter) => void;
  report: Props["report"];
}) {
  const [hits, setHits] = useState<Hit[]>();
  const [revision, setRevision] = useState(0);
  const [before, setBefore] = useState(0);
  const l = lastLine(v);
  const key = v.Track.Key + "/" + v.ID;
  const draft = drafts.entries.get(key);
  const note = draft?.text ?? l.Note;
  const full = !draft && drafts.entries.size >= draftLimit;
  function edit(text: string) {
    drafts.set((prev) => {
      if (!prev.has(key) && prev.size >= draftLimit) return prev;
      const next = new Map(prev);
      if (text === l.Note) next.delete(key);
      else next.set(key, { track: v.Track.Key, event: v.ID, text });
      return next;
    });
  }
  useEffect(() => {
    let call: ReturnType<typeof api.Find> | undefined;
    let active = true;
    const timer = setTimeout(() => {
      call = api.Find(
        notes
          ? { ...empty, Key: v.Track.Key, Bookmarks: true, Before: before }
          : {
              ...query,
              Key: v.Track.Key,
              Until: query.Until ? query.Until + 999 : 0,
            },
      );
      call
        .then((rows) => {
          if (active) setHits(rows || []);
        })
        .catch((e) => {
          if (active) {
            setHits([]);
            report(e);
          }
        });
    }, 100);
    return () => {
      active = false;
      clearTimeout(timer);
      call?.cancel();
    };
  }, [query, v.Track.Key, notes, revision, report, before]);
  const update = (f: Partial<Filter>) =>
    setQuery({ ...query, Before: 0, ...f });
  const save = async (remove = false) => {
    try {
      await api.Mark(v.Track.Key, v.ID, note, remove);
      drafts.set((prev) => {
        // A further edit while Mark was in flight is still unsaved.
        if (!draft || prev.get(key) !== draft) return prev;
        const next = new Map(prev);
        next.delete(key);
        return next;
      });
      setBefore(0);
      setRevision((n) => n + 1);
      onMarked(v.ID, remove ? null : note);
      report(remove ? "Bookmark removed" : "Bookmark saved");
    } catch (e) {
      report(e);
    }
  };
  return (
    <section className="results">
      {notes ? (
        <>
          <h3>Event #{v.ID}</h3>
          <label>
            Private note
            <textarea
              autoFocus
              rows={3}
              value={note}
              maxLength={1000}
              readOnly={full}
              onChange={(e) => edit(e.target.value)}
            />
          </label>
          {full && (
            <p className="hint" role="status">
              Save or discard one of your {draftLimit} drafts before writing
              another.
            </p>
          )}
          <div className="actions">
            <button className="primary" onClick={() => save()}>
              {l.Marked ? "Save note" : "Bookmark"}
            </button>
            {l.Marked && <button onClick={() => save(true)}>Remove</button>}
            {draft && (
              <button className="text" onClick={() => edit(l.Note)}>
                Discard draft
              </button>
            )}
          </div>
          {draft && (
            <p className="hint">
              Unsaved drafts clear when you sign out or close Observer.
            </p>
          )}
          {v.Track.Key.startsWith("live:") && (
            <p className="hint">Temporary. Notes expire with this session.</p>
          )}
          <h3>Bookmarks</h3>
        </>
      ) : (
        <>
          <label className="search">
            <Search />
            <input
              type="search"
              aria-label={"Search " + v.Track.Name}
              maxLength={200}
              autoFocus
              value={query.Text}
              placeholder={"Search " + v.Track.Name}
              onChange={(e) => update({ Text: e.target.value })}
            />
          </label>
          <div className="filters">
            <select
              aria-label="Event category"
              value={query.Category}
              onChange={(e) => update({ Category: e.target.value })}
            >
              <option value="">All events</option>
              {[
                "command",
                "combat",
                "progression",
                "loot",
                "travel",
                "lifecycle",
                "decision",
                "prompt",
              ].map((x) => (
                <option key={x} value={x}>
                  {x}
                </option>
              ))}
            </select>
            <button className="text" onClick={() => setQuery(empty)}>
              Clear
            </button>
          </div>
          <details>
            <summary>Time range · UTC</summary>
            {(["From", "Until"] as const).map((field) => (
              <label key={field}>
                {field}
                <input
                  type="datetime-local"
                  step="1"
                  value={
                    query[field]
                      ? new Date(query[field]).toISOString().slice(0, 19)
                      : ""
                  }
                  onChange={(e) =>
                    update({ [field]: e.target.valueAsNumber || 0 })
                  }
                />
              </label>
            ))}
          </details>
        </>
      )}
      {!hits ? (
        <p>Searching…</p>
      ) : !hits.length ? (
        <p>{notes ? "No bookmarks yet." : "No matching events."}</p>
      ) : (
        hits.map((hit) => (
          <button
            className="hit"
            aria-current={hit.ID === v.ID ? "step" : undefined}
            key={hit.ID}
            onClick={() => jump(hit.ID)}
          >
            <small>
              #{hit.ID} · {clock(hit.At)} · {hit.Kind}
            </small>
            {notes && hit.Note && <strong>{hit.Note}</strong>}
            <span>{mark(hit.Text || hit.Kind, notes ? "" : query.Text)}</span>
          </button>
        ))
      )}
      {hits?.length === 50 && (
        <button
          onClick={() => {
            if (notes) setBefore(hits[49].ID);
            else update({ Before: hits[49].ID });
            document.querySelector(".dock")?.scrollTo(0, 0);
          }}
        >
          Earlier results
        </button>
      )}
      {(notes ? before : query.Before) > 0 && (
        <button onClick={() => (notes ? setBefore(0) : update({ Before: 0 }))}>
          Newest results
        </button>
      )}
    </section>
  );
}
function Source({ v, report }: { v: View; report: Props["report"] }) {
  const e = lastLine(v).Event;
  const [lo, setLo] = useState(v.Track.First);
  const [hi, setHi] = useState(v.ID);
  const d = v.Decision;
  return (
    <section className="source">
      <h3>Event #{e.ID}</h3>
      <p>
        {e.Source} · {e.Kind}
      </p>
      <small>{stamp(e.At)}</small>
      {e.Source === "client" && <p>Human or automated input · unknown</p>}
      {e.Kind === "output" && (
        <p>Search category · {lastLine(v).Category} (from text)</p>
      )}
      {!v.Clock && <p>Event order only · no shared clock</p>}
      <dl>
        <dt>Pulse</dt>
        <dd>{e.Pulse || "Unknown"}</dd>
        <dt>Clock</dt>
        <dd>{e.Tick ? elapsed(e.Tick) : "Unknown"}</dd>
        {e.Ref && (
          <>
            <dt>Source</dt>
            <dd>{e.Ref}</dd>
          </>
        )}
      </dl>
      {d && (
        <details open>
          <summary>Recorded decision</summary>
          <p>
            {d.Policy} {d.Model}
          </p>
          <p>Goal · {d.Goal || "Unknown"}</p>
          <p>Choice · {d.Choice || "Unknown"}</p>
          <p>Confidence · {d.Confidence ?? "Unknown"}</p>
          <p>
            Escalated ·{" "}
            {d.Escalate == null ? "Unknown" : d.Escalate ? "Yes" : "No"}
          </p>
          <ul>
            {d.Options?.map((o, i) => (
              <li key={i}>{o}</li>
            ))}
          </ul>
        </details>
      )}
      <h3>{v.Track.Format}</h3>
      <p>{v.Track.Origin}</p>
      <small>Run · {v.Track.Run}</small>
      <small>Session · {v.Track.ID}</small>
      <small>Build · {v.Track.Build || "Unknown"}</small>
      <button
        onClick={() =>
          api
            .CopyMoment(v.Track.Key, v.ID)
            .then(() => report("Moment link copied"))
            .catch(report)
        }
      >
        <Link2 />
        Copy moment link
      </button>
      {!/^(live|sample):/.test(v.Track.Key) ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            api
              .Export(v.Track.Key, lo, hi)
              .then((saved) => {
                if (saved) report("Redacted interval saved");
              })
              .catch(report);
          }}
        >
          <h3>Redacted interval</h3>
          <div className="filters">
            <label>
              First ID
              <input
                type="number"
                value={lo}
                min={v.Track.First}
                max={hi}
                onChange={(e) => setLo(Number(e.target.value))}
              />
            </label>
            <label>
              Last ID
              <input
                type="number"
                value={hi}
                min={lo}
                max={v.Track.Last}
                onChange={(e) => setHi(Number(e.target.value))}
              />
            </label>
          </div>
          <p>
            Includes IDs, times, verbs, vitals and build details. Excludes text,
            names and notes.
          </p>
          <button>
            <Download />
            Export JSONL
          </button>
        </form>
      ) : (
        <p>Only a run you keep can be exported.</p>
      )}
    </section>
  );
}

type Member = {
  Key: string;
  Name: string;
  HP: number;
  MaxHP: number;
  ID: number;
};
function Trace({
  member,
  view,
  jump,
  go,
  active,
}: {
  member: Member;
  view: View;
  jump: Jump;
  go: Props["go"];
  active: boolean;
}) {
  const [points, set] = useState<Point[]>([]);
  const { StartTick, EndTick, First, Last } = view.Track;
  const timed = EndTick > StartTick;
  useEffect(() => {
    let current = true;
    const req = api.Trace(member.Key);
    req
      .then((data) => {
        if (current) set(data || []);
      })
      .catch(() => {
        if (current) set([]);
      });
    return () => {
      current = false;
      req.cancel();
    };
  }, [member.Key, Last]);
  const x = (p: Point) =>
    1000 *
    (EndTick > StartTick
      ? (p.Tick - StartTick) / (EndTick - StartTick)
      : (p.ID - First) / (Last - First || 1));
  const y = (p: Point) =>
    p.MaxHP ? 25 - 21 * Math.max(0, Math.min(1, p.HP / p.MaxHP)) : 24;
  const fraction =
    EndTick > StartTick
      ? (view.Clock - StartTick) / (EndTick - StartTick)
      : (view.ID - First) / (Last - First || 1);
  return (
    <div className={"trace " + (active ? "current" : "")}>
      <button
        title={
          active
            ? member.Name + " · current perspective"
            : "Watch " + member.Name + " at this time"
        }
        aria-pressed={active}
        onClick={() => {
          if (!active) go(member.Key, view.Clock, false, "tick");
          else jump(member.ID);
        }}
      >
        {member.Name}
      </button>
      <code>{member.MaxHP ? member.HP + "/" + member.MaxHP : "?"}</code>
      <svg
        aria-hidden="true"
        viewBox="0 0 1000 28"
        preserveAspectRatio="none"
        onClick={(e) => {
          const box = e.currentTarget.getBoundingClientRect();
          const f = (e.clientX - box.left) / box.width;
          const position = timed
            ? Math.round(StartTick + (EndTick - StartTick) * f)
            : Math.round(First + (Last - First) * f);
          if (active) jump(position, timed ? "tick" : "closest");
          else if (points.length)
            go(
              member.Key,
              Math.max(points[0].Tick, position),
              false,
              timed ? "tick" : "closest",
            );
        }}
      >
        <path className="base" d="M0 24 H1000" />
        <path
          className="steps"
          d={points
            .map((p, i) =>
              i && p.MaxHP && points[i - 1].MaxHP
                ? "H" + x(p) + "V" + y(p)
                : "M" + x(p) + " " + y(p),
            )
            .join(" ")}
        />
        {points
          .filter((p) =>
            [
              "received",
              "executed",
              "round",
              "automatic",
              "damage",
              "death",
              "decision",
              "gap",
            ].includes(p.Kind),
          )
          .map((p) => (
            <rect key={p.ID} x={x(p) - 3} y={y(p) - 3} width="6" height="6" />
          ))}
        <path
          className="cursor"
          d={"M" + Math.min(999, Math.max(1, 1000 * fraction)) + " 0v28"}
        />
      </svg>
    </div>
  );
}

export default function Reader({ start, go, lib, nav, drafts, report }: Props) {
  // Watching needs none of the tools for reading back.
  const [tools, setTools] = useState(!start.follow);
  const [view, setView] = useState<View>();
  const [overview, setOverview] = useState(false);
  const [follow, setFollow] = useState(start.follow);
  const [playing, play] = useState(false);
  const restart = useRef(false);
  const [speed, setSpeed] = useState(1);
  const [panel, setPanel] = useState(start.match ? "Find" : "Character");
  const [plain, setPlain] = useState(false);
  const [fold, setFold] = useState(true);
  const folding = useRef(true);
  const [query, setQuery] = useState({ ...empty, Text: start.match || "" });
  const [err, setError] = useState("");
  const [reference, setReference] = useState("");
  const [seeking, seekForm] = useState(false);
  const pending = useRef<ReturnType<typeof api.Read> | null>(null);
  const moveFocus = useRef(false);
  const [decided, setDecided] = useState<Decisions | null>(null);
  const [harnessError, setHarnessError] = useState("");
  const [harnessed, setHarnessed] = useState(false);
  useLayoutEffect(() => {
    if (!moveFocus.current) return;
    moveFocus.current = false;
    document
      .querySelector<HTMLButtonElement>(".crt .selected .at")
      ?.focus({ preventScroll: true });
  }, [view]);
  const info = lib.Status.Sessions?.find((s) => s.Track.Key === start.key);
  const active =
    !!info &&
    !info.Track.Ended &&
    !over(lib.Runs?.[start.key]) &&
    ![
      "Permission changed",
      "History denied",
      "History after logout",
      "Incompatible feed",
      "Library unavailable",
    ].includes(info.Status);
  const origin = view?.Track.Origin;
  const name = view?.Track.Name;
  const moment = active || !view?.Lines?.length ? 0 : lastLine(view).Event.At;
  // Follow a harness while its character plays. A recording asks once for each
  // moment, because one session can hold several errands.
  useEffect(() => {
    if (!origin || !name) return;
    let timer = 0;
    let req: ReturnType<typeof api.Decisions> | undefined;
    const ask = () => {
      req = api.Decisions(origin, name, moment);
      req
        .then((next) => {
          setHarnessError("");
          setDecided(next);
          if (next?.id) setHarnessed(true);
          if (active && next) timer = window.setTimeout(ask, 1000);
        })
        .catch((e) => {
          if (e?.name === "CancelError") return;
          setHarnessError(String(e));
          if (active) timer = window.setTimeout(ask, 3000);
        });
    };
    ask();
    return () => {
      clearTimeout(timer);
      req?.cancel();
    };
  }, [origin, name, moment, active]);
  useEffect(() => {
    if (harnessed) setPanel((p) => (p === "Character" ? "Choices" : p));
  }, [harnessed]);
  const read = useCallback(
    (id: number, mode = "", from?: Element | null) => {
      pending.current?.cancel();
      const req = api.Read({
        Key: start.key,
        ID: id,
        Mode: mode,
        Fold: folding.current,
      });
      pending.current = req;
      req
        .then((next) => {
          if (pending.current !== req) return;
          if (!next.Lines?.length) {
            pending.current = null;
            setError("Waiting for the first event.");
            return;
          }
          // Only manual navigation from a timestamp moves focus. A pending
          // read must not steal it back from the note editor or controls.
          moveFocus.current = !!from && from === document.activeElement;
          setView(next);
          setError("");
          pending.current = null;
          if (restart.current) {
            restart.current = false;
            play(true);
          }
        })
        .catch((e) => {
          if (pending.current === req) {
            pending.current = null;
            restart.current = false;
            play(false);
            setError(String(e));
            report(e);
          }
        });
    },
    [start.key, report],
  );
  const freeze = useCallback(() => {
    setFollow(false);
    play(false);
    restart.current = false;
    const req = pending.current;
    pending.current = null;
    req?.cancel();
  }, []);
  const jump: Jump = useCallback(
    (id, mode = "", live = false) => {
      play(false);
      restart.current = false;
      setFollow(live);
      read(id, mode, document.activeElement?.closest(".crt .at"));
    },
    [read],
  );
  useEffect(() => {
    jump(start.id, start.mode, start.follow);
    if (start.play) restart.current = true;
    return () => {
      const p = pending.current;
      pending.current = null;
      p?.cancel();
    };
  }, [start, jump]);
  useEffect(() => {
    if (
      follow &&
      info?.Track.Last &&
      info.Track.Last > (view?.ID || 0) &&
      !pending.current
    )
      read(0);
  }, [follow, info?.Track.Last, view?.ID, read]);
  useEffect(() => {
    if (!view || !playing) return;
    if (view.ID >= Math.max(view.Track.Last, info?.Track.Last || 0)) {
      play(false);
      setFollow(active);
      return;
    }
    const ms =
      view.NextTick || view.Clock
        ? Math.max(30, (view.NextTick - view.Clock) / 1000)
        : 700;
    const timer = setTimeout(
      () => read(view.ID, "next"),
      Math.min(2147483647, Math.max(30, ms / speed)),
    );
    return () => clearTimeout(timer);
  }, [playing, speed, view, active, read]);
  useEffect(() => {
    if (
      !lib.Smoke ||
      !view ||
      view.ID !== 16 ||
      view.Sheet?.Vitals?.HP !== 5 ||
      view.Peers?.length !== 2
    )
      return;
    if (document.querySelector(".selected") && document.querySelector(".sheet"))
      void api.SmokeOK();
  }, [view, lib.Smoke]);
  function toggle() {
    if (!view) return;
    if (playing || (follow && active && info?.Status === "Following")) {
      freeze();
      return;
    }
    if (view.ID === view.Track.Last && view.ID < (info?.Track.Last || 0)) {
      restart.current = true;
      read(view.ID);
      return;
    }
    if (view.ID === view.Track.Last) {
      if (active) {
        setFollow(true);
        return;
      }
      restart.current = true;
      read(view.Track.First);
      return;
    }
    setFollow(false);
    play(true);
  }
  function playback() {
    setTools(!tools);
    if (tools)
      setPanel((p) =>
        ["Find", "Notes", "Source"].includes(p) ? "Character" : p,
      );
  }
  useEffect(() =>
    Events.On("command", (e) => {
      if (document.querySelector(".workspace[hidden]")) return;
      if (e.data.name === "playback") playback();
      if (e.data.name === "details")
        setPanel((p) => (p ? "" : harnessed ? "Choices" : "Character"));
    }),
  );
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!view || document.querySelector(".workspace[hidden]")) return;
      if (e.key === "Escape") {
        seekForm(false);
        (document.querySelector(".crt") as HTMLElement)?.focus();
        return;
      }
      if ((e.metaKey || e.ctrlKey) && ["f", "b"].includes(e.key)) {
        e.preventDefault();
        freeze();
        setTools(true);
        setPanel(e.key === "f" ? "Find" : "Notes");
        window.requestAnimationFrame(() => {
          document
            .querySelector<HTMLInputElement>(
              ".dock input[type=search],.dock textarea",
            )
            ?.focus();
        });
        return;
      }
      if ((e.target as HTMLElement).closest("input,select,textarea")) return;
      if (
        e.key === " " &&
        !(e.target as HTMLElement).closest("button:not(.at),summary")
      ) {
        e.preventDefault();
        toggle();
      } else if (e.key === "Home") {
        e.preventDefault();
        jump(info?.Track.First || view.Track.First);
      } else if (e.key === "End") {
        e.preventDefault();
        jump(0, "", active);
      } else if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
        e.preventDefault();
        const next = e.key === "ArrowRight";
        jump(
          view.ID,
          e.altKey
            ? "round" + (next ? "+" : "-")
            : e.shiftKey
              ? "command" + (next ? "+" : "-")
              : next
                ? "next"
                : "previous",
        );
      }
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  if (!view)
    return (
      <main role="status">
        {err || "Opening session…"}
        {err && <button onClick={() => read(0)}>Latest event</button>}
      </main>
    );
  const v = view,
    t = info && info.Track.Last >= v.Track.Last ? info.Track : v.Track,
    last = t.Last,
    e = lastLine(v).Event;
  const peers: Member[] = [
    {
      Key: t.Key,
      Name: t.Name,
      ID: v.ID,
      HP: v.Sheet?.Vitals?.HP || 0,
      MaxHP: v.Sheet?.Vitals?.MaxHP || 0,
    },
    ...(v.Peers || []),
  ].sort((a, b) => a.Name.localeCompare(b.Name));
  const lag = t.EndTick - v.Clock;
  const waiting =
    active && info.Status !== "Following" && info.Status !== "Ended";
  const latest = active && follow && !waiting;
  const timed = t.EndTick > t.StartTick;
  const overviewView = t === v.Track ? v : { ...v, Track: t };
  const run = lib.Runs?.[t.Key];
  const facts = active
    ? [
        info.Status === "Following" ? "" : info.Status,
        info.Recording ? "Keeping this run" : "",
      ]
    : [
        run?.Goal && t.Name,
        came(run),
        t.Format === "Synthetic" ? "Sample" : when(t.Updated),
        t.Incomplete ? "Incomplete" : t.Partial ? "Partial" : "",
      ];
  const standing = (
    <small role="status" className={latest ? "online" : undefined}>
      {latest
        ? "Live"
        : waiting && follow
          ? "Feed paused"
          : playing
            ? "Playing"
            : lag > 0
              ? elapsed(lag) + " behind"
              : last > v.ID
                ? last - v.ID + " events behind"
                : active
                  ? "Paused"
                  : "Ended"}
    </small>
  );
  const follower = (
    <button
      className="primary"
      onClick={() => jump(0, "", active)}
      disabled={latest || (!!waiting && follow)}
    >
      {active && !waiting ? "Follow live" : "Latest"} <ArrowRight />
    </button>
  );
  const mine = peers.find((p) => p.Key === t.Key)!;
  const party = overview ? [mine] : peers;

  // A save can finish after the reader has moved to another event.
  function onMarked(id: number, note: string | null) {
    setView((current) => {
      if (!current?.Lines) return current;
      const i = current.Lines.findIndex((l) => l.Event.ID === id);
      if (i < 0) return current;
      const lines = current.Lines.slice();
      lines[i] = { ...lines[i], Marked: note !== null, Note: note ?? "" };
      return { ...current, Lines: lines };
    });
  }

  function change(p: string) {
    setPanel(p);
    if (p !== "Character" && p !== "Choices") freeze();
    requestAnimationFrame(() =>
      document.querySelector(".margin")?.scrollIntoView({ block: "nearest" }),
    );
  }
  const control = (
    mode: string,
    title: string,
    icon: ReactNode,
    disabled: boolean,
  ) => (
    <button
      className="icon"
      disabled={disabled}
      title={title}
      aria-label={title}
      onClick={() => jump(v.ID, mode)}
    >
      {icon}
      <span className="steplabel">
        {mode.startsWith("command")
          ? "Command"
          : mode.startsWith("round")
            ? "Round"
            : "Event"}
      </span>
    </button>
  );
  return (
    <main className="reader">
      <section className="focus">
        {nav}
        <h1>{active ? t.Name : called(t, run)}</h1>
        <small className="focusmeta">{facts.filter(Boolean).join(" · ")}</small>
        <span className="spacer" />
        {!tools && (
          <>
            {standing}
            {active && !latest && !waiting && follower}
          </>
        )}
        {tools && (
          <>
            <button
              className="flat"
              aria-pressed={fold}
              title="Show a harness's look, exits, inventory and score before each choice as one line"
              onClick={() => {
                folding.current = !fold;
                setFold(!fold);
                read(v.ID);
              }}
            >
              Fold checks
            </button>
            <button
              className="flat"
              aria-pressed={plain}
              onClick={() => setPlain(!plain)}
            >
              Plain text
            </button>
          </>
        )}
        {start.follow && (
          <button className="flat" aria-pressed={tools} onClick={playback}>
            Playback
          </button>
        )}
        <button
          className="icon"
          aria-label="Toggle details"
          aria-pressed={!!panel}
          onClick={() =>
            setPanel(panel ? "" : harnessed ? "Choices" : "Character")
          }
        >
          <PanelRight />
        </button>
      </section>
      <div
        className={"split" + (panel ? "" : " wide") + (tools ? "" : " watch")}
      >
        <Transcript
          view={v}
          jump={jump}
          freeze={freeze}
          plain={plain}
          fold={fold}
          term={panel === "Find" ? query.Text : ""}
        />
        {panel && (
          <aside className="margin">
            <nav aria-label="Details">
              {[
                ...(harnessed || harnessError ? ["Choices"] : []),
                ...(tools ? tabs : tabs.slice(0, 1)),
              ].map((p) => (
                <button
                  key={p}
                  onClick={() => change(p)}
                  aria-pressed={p === panel}
                >
                  {p}
                </button>
              ))}
            </nav>
            <div className="dock" key={panel} tabIndex={0}>
              {panel === "Choices" ? (
                <Deciding
                  log={decided}
                  error={harnessError}
                  at={e.At}
                  jump={(at) => jump(at, "since")}
                />
              ) : panel === "Character" ? (
                <Sheet v={v} />
              ) : panel === "Source" ? (
                <Source v={v} report={report} />
              ) : (
                <Results
                  v={v}
                  query={query}
                  setQuery={setQuery}
                  notes={panel === "Notes"}
                  drafts={drafts}
                  onMarked={onMarked}
                  jump={jump}
                  report={report}
                />
              )}
            </div>
          </aside>
        )}
      </div>
      {tools && (
        <section className="transport" aria-label="Playback">
          <div className="controls">
            <button
              className="time"
              title="Jump to time, event or link"
              aria-expanded={seeking}
              onClick={() => {
                freeze();
                seekForm(!seeking);
              }}
            >
              <code>
                {e.At
                  ? clock(e.At) + " UTC"
                  : v.Clock
                    ? elapsed(v.Clock)
                    : "No time"}
              </code>
              <span>#{v.ID} · Jump</span>
            </button>
            <div className="stepset">
              {control(
                "round-",
                "Previous round",
                <ChevronsLeft />,
                v.ID <= t.First,
              )}
              {control(
                "command-",
                "Previous command",
                <SkipBack />,
                v.ID <= t.First,
              )}
              {control(
                "previous",
                "Previous event",
                <StepBack />,
                v.ID <= t.First,
              )}
              <button
                className="icon player"
                title={playing || latest ? "Pause" : "Play"}
                aria-label={playing || latest ? "Pause" : "Play"}
                onClick={toggle}
              >
                {playing || latest ? <Pause /> : <Play />}
              </button>
              {control("next", "Next event", <StepForward />, v.ID >= last)}
              {control(
                "command+",
                "Next command",
                <SkipForward />,
                v.ID >= last,
              )}
              {control("round+", "Next round", <ChevronsRight />, v.ID >= last)}
            </div>
            <select
              aria-label="Playback speed"
              value={speed}
              onChange={(e) => setSpeed(Number(e.target.value))}
            >
              {[0.25, 0.5, 1, 2, 4, 8, 16, 60].map((x) => (
                <option key={x} value={x}>
                  {x}×
                </option>
              ))}
            </select>
            <span className="spacer" />
            {standing}
            {follower}
          </div>
          {seeking && (
            <div className="jump">
              <form
                onSubmit={(ev) => {
                  ev.preventDefault();
                  try {
                    const dest = parseRef(reference, t.Key);
                    if (dest.key === t.Key) jump(dest.id);
                    else go(dest.key, dest.id);
                    seekForm(false);
                  } catch (e) {
                    report(e);
                  }
                }}
              >
                <input
                  autoFocus
                  aria-label="Event ID or moment link"
                  placeholder="Event ID or moment link"
                  value={reference}
                  onChange={(e) => setReference(e.target.value)}
                />
                <button>Go</button>
              </form>
              {e.At > 0 && (
                <form
                  onSubmit={(ev) => {
                    ev.preventDefault();
                    jump(
                      (
                        ev.currentTarget.elements.namedItem(
                          "at",
                        ) as HTMLInputElement
                      ).valueAsNumber,
                      "time",
                    );
                    seekForm(false);
                  }}
                >
                  <input
                    type="datetime-local"
                    required
                    aria-label="UTC date and time"
                    step="0.001"
                    name="at"
                    defaultValue={new Date(e.At).toISOString().slice(0, -1)}
                  />
                  <button>Go UTC</button>
                </form>
              )}
              <button onClick={() => seekForm(false)}>Close</button>
            </div>
          )}
          <div className="timeline">
            {party.map((m) => (
              <Trace
                key={m.Key}
                member={m}
                active={m.Key === t.Key}
                view={overviewView}
                jump={jump}
                go={go}
              />
            ))}
            <div className="scrub">
              {peers.length > 1 ? (
                <button className="text" onClick={() => setOverview(!overview)}>
                  {overview ? "Show party" : "Solo"}
                </button>
              ) : (
                <span>{timed ? "Time" : "Event"}</span>
              )}
              <code>
                {timed
                  ? elapsed(Math.max(0, v.Clock - t.StartTick))
                  : "#" + v.ID}
              </code>
              <input
                type="range"
                aria-label={timed ? "Seek time" : "Seek event"}
                aria-valuetext={
                  "Event " + v.ID + (e.At ? " at " + clock(e.At) + " UTC" : "")
                }
                min={timed ? t.StartTick : t.First}
                max={timed ? t.EndTick : last}
                value={timed ? v.Clock : v.ID}
                onKeyDown={(e) => {
                  if (
                    [
                      "ArrowLeft",
                      "ArrowDown",
                      "ArrowRight",
                      "ArrowUp",
                    ].includes(e.key)
                  ) {
                    e.preventDefault();
                    const forward = ["ArrowRight", "ArrowUp"].includes(e.key);
                    if (forward ? v.ID < last : v.ID > t.First)
                      jump(v.ID, forward ? "next" : "previous");
                  }
                }}
                onChange={(e) =>
                  jump(Number(e.target.value), timed ? "tick" : "closest")
                }
              />
            </div>
          </div>
        </section>
      )}
    </main>
  );
}
