import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { createRoot } from "react-dom/client";
import {
  ArrowRight,
  ArrowLeft,
  Star,
  Trash2,
  FolderOpen,
  Search,
  LogOut,
  Settings2,
  Minus,
  Plus,
  Users,
  BookOpen,
} from "lucide-react";
import {
  api,
  type Library,
  type Outing,
  type Question,
  type Track,
} from "./api";
import { stamp } from "./text";
import Reader from "./Reader";
import Asking from "./Asking";
import Errand from "./Errand";
import Models from "./Models";
import { ArchiveSearch } from "./Archive";
import "./style.css";

export type Place = {
  key: string;
  id: number;
  follow: boolean;
  mode?: string;
  match?: string;
};
type Draft = { track: string; event: number; text: string };

// The reader unmounts on a perspective change or a trip back to Sessions.
// Unsubmitted notes belong to this window only.
function useNoteDrafts(lib?: Library) {
  const [entries, set] = useState(() => new Map<string, Draft>());
  useEffect(() => {
    if (!lib) return;
    set((prev) => {
      if (!prev.size) return prev;
      const next = new Map(prev);
      for (const [key, { track, event }] of prev) {
        const t = track.startsWith("live:")
          ? lib.Status.Sessions?.find(
              (s) => s.Track.Key === track && s.Status !== "Permission changed",
            )?.Track
          : lib.Archives?.find((t) => t.Key === track);
        if (!t || event < t.First) next.delete(key);
      }
      return next.size === prev.size ? prev : next;
    });
  }, [lib]);
  function clearTrackDrafts(prefix: string) {
    set(
      (prev) =>
        new Map([...prev].filter(([, d]) => !d.track.startsWith(prefix))),
    );
  }
  return { entries, set, clearTrackDrafts };
}
export type NoteDrafts = ReturnType<typeof useNoteDrafts>;

function errorText(e: unknown) {
  const message = e instanceof Error ? e.message : String(e);
  return message.charAt(0).toUpperCase() + message.slice(1);
}
export function Brand() {
  return (
    <div className="brand">
      <svg viewBox="24 8 52 88" aria-hidden="true">
        <g fill="currentColor">
          <circle cx="50" cy="23" r="12" />
          <rect x="37" y="38" width="26" height="5" />
          <polygon points="43,46 57,46 62,75 38,75" />
          <rect x="31" y="77" width="38" height="6" />
          <rect x="26" y="85" width="48" height="7" />
        </g>
      </svg>
      <span>
        DARK
        <br />
        <b>PAWNS</b>
      </span>
      <span className="title">Observer</span>
    </div>
  );
}

function App() {
  const [lib, setLib] = useState<Library>();
  const drafts = useNoteDrafts(lib);
  const [place, setPlace] = useState<Place>();
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState("");
  const [scale, setScale] = useState(() =>
    Math.min(160, Math.max(80, Number(localStorage.getItem("scale")) || 100)),
  );
  const [settings, setSettings] = useState(false);
  const [asking, setAsking] = useState<Question[]>([]);
  const [told, setTold] = useState("");
  const [outings, setOutings] = useState<Outing[]>([]);
  const [preparing, setPreparing] = useState("");
  // The errand just started here. The reader opens it once its character is in.
  const [sent, setSent] = useState("");
  const mounted = useRef(true);
  const generation = useRef(0);
  const refresh = useCallback(async () => {
    const g = ++generation.current;
    const next = await api.Library();
    if (g === generation.current && mounted.current)
      setLib((prev) =>
        JSON.stringify(prev) === JSON.stringify(next) ? prev : next,
      );
    return next;
  }, []);
  const report = useCallback((e: unknown) => setMessage(errorText(e)), []);
  async function task(label: string, fn: () => Promise<unknown>) {
    setBusy(label);
    setMessage("");
    try {
      await fn();
      await refresh();
    } catch (e) {
      report(e);
    } finally {
      setBusy("");
    }
  }
  useEffect(() => {
    const tick = async () => {
      try {
        const value = await refresh();
        const open = (await api.Asking()) || [];
        setAsking((prev) =>
          JSON.stringify(prev) === JSON.stringify(open) ? prev : open,
        );
        const ready = (await api.Outings()) || [];
        setOutings((prev) =>
          JSON.stringify(prev) === JSON.stringify(ready) ? prev : ready,
        );
        if (value.Smoke && !place && !smoked.current) {
          smoked.current = true;
          await demo();
        }
      } catch (e) {
        report(e);
      }
      if (mounted.current) timer = window.setTimeout(tick, 650);
    };
    let timer = 0;
    mounted.current = true;
    void tick();
    return () => {
      mounted.current = false;
      clearTimeout(timer);
    };
  }, []);
  const smoked = useRef(false);
  useEffect(() => {
    document.documentElement.style.fontSize = scale + "%";
    localStorage.setItem("scale", String(scale));
  }, [scale]);
  useEffect(() => {
    if (told) {
      const timer = setTimeout(() => setTold(""), 6000);
      return () => clearTimeout(timer);
    }
  }, [told]);
  useEffect(() => {
    if (message) {
      const timer = setTimeout(() => setMessage(""), 8000);
      return () => clearTimeout(timer);
    }
  }, [message]);
  useEffect(() => {
    if (
      place?.key.startsWith("live:") &&
      !lib?.Status.Sessions?.some(
        (j) => j.Track.Key === place.key && j.Status !== "Permission changed",
      )
    ) {
      setPlace(undefined);
      setMessage(
        "Temporary session closed. Check the connection and permissions.",
      );
    }
  }, [lib, place]);
  const go = useCallback(
    (key: string, id = 0, follow = false, mode = "", match = "") => {
      setSettings(false);
      setMessage("");
      setPlace({ key, id, follow, mode, match });
    },
    [],
  );
  async function send(name: string, goal: string) {
    // The game may restart, which closes a session that is still open.
    if (place?.key.startsWith("live:")) setPlace(undefined);
    setMessage("");
    setPreparing(name);
    try {
      setSent(await api.Start(name, goal));
    } catch (e) {
      report(e);
      setPreparing("");
    }
  }
  useEffect(() => {
    const o = outings.find((o) => o.ID === sent);
    if (!sent || !o) return;
    setPreparing("");
    if (!o.Terminal && !(o.Step && o.Track)) return;
    setSent("");
    if (o.Track && !o.Terminal && !place && !settings) go(o.Track, 0, true);
  }, [outings, sent, place, settings, go]);
  async function demo() {
    const key = await api.Demo();
    await refresh();
    go(key, 16);
  }
  const connected = lib?.Status.State === "Connected";
  const question = asking[0];
  // In the reader the row appears only once the errand being watched is over.
  const errands = outings.filter(
    (o) => !place || (o.Terminal && place.key === o.Track && !preparing),
  );
  const watching = question && !settings && place?.key === question.Track;
  const back = () => {
    setPlace(undefined);
    setSettings(false);
    setMessage("");
  };
  const logout = async () => {
    await api.Logout();
    drafts.set(new Map());
    back();
  };
  const cancelImport = useRef<ReturnType<typeof api.Import> | null>(null);
  if (!lib) return <main role="status">{message || "Opening library…"}</main>;
  return (
    <div className={place && !settings ? "app reading" : "app"}>
      <header className="mast">
        <Brand />
        {(place || settings) && (
          <button className="flat back" onClick={back}>
            <ArrowLeft />
            Sessions
          </button>
        )}
        <span className="spacer" />
        <span
          role="status"
          className={
            connected
              ? "linkstate online"
              : lib.Status.State === "Connecting"
                ? "linkstate"
                : "linkstate offline"
          }
          title={lib.Status.Origin}
        >
          {connected
            ? lib.Status.Recording
              ? "Recording enabled"
              : "Connected"
            : lib.Status.State === "Connecting"
              ? "Connecting"
              : lib.Status.Origin
                ? "Interrupted"
                : "Offline"}
        </span>
        <div className="zoom">
          <button
            className="icon"
            disabled={scale <= 80}
            aria-label="Smaller text"
            onClick={() => setScale(scale - 10)}
          >
            <Minus />
          </button>
          <button
            className="icon percent"
            onClick={() => setScale(100)}
            title="Reset text size"
          >
            {scale}%
          </button>
          <button
            className="icon"
            disabled={scale >= 160}
            aria-label="Larger text"
            onClick={() => setScale(scale + 10)}
          >
            <Plus />
          </button>
        </div>
        <button
          className="icon"
          title="Settings"
          aria-label="Settings"
          aria-pressed={settings}
          onClick={() => {
            setSettings(!settings);
            window.scrollTo(0, 0);
          }}
        >
          <Settings2 />
        </button>
        {lib.Status.Origin && (
          <button className="flat" onClick={() => task("Signing out", logout)}>
            <LogOut />
            Sign out
          </button>
        )}
      </header>
      {message && (
        <div className="notice" role="alert">
          {message}
          <button className="text" onClick={() => setMessage("")}>
            Dismiss
          </button>
        </div>
      )}
      {busy && (
        <div className="notice" role="status">
          {busy}…
          {busy === "Importing" && (
            <button onClick={() => cancelImport.current?.cancel()}>
              Cancel
            </button>
          )}
        </div>
      )}
      {question ? (
        <Asking
          key={question.ID + question.Step}
          question={question}
          watch={watching ? undefined : () => go(question.Track, 0, true)}
          answer={async (text) => {
            await api.Answer(question.ID, question.Step, text);
            setAsking((all) => all.filter((q) => q !== question));
            setTold(
              text
                ? `You told ${question.Name}: ${text}`
                : question.Done
                  ? `${question.Name} is carrying on.`
                  : `${question.Name} is carrying on without help.`,
            );
          }}
          agree={async () => {
            await api.Agree(question.ID, question.Step);
            setAsking((all) => all.filter((q) => q !== question));
            setTold(`You agreed that ${question.Name} is done.`);
          }}
        />
      ) : (
        told && (
          <p className="told" role="status">
            {told}
          </p>
        )
      )}
      {!settings &&
        errands.map((o) => (
          <Errand
            key={o.Name}
            outing={o}
            preparing={preparing === o.Name}
            start={(goal) => void send(o.Name, goal)}
            stop={() => api.Stop(o.Name).catch(report)}
            watch={o.Track ? () => go(o.Track, 0, true) : undefined}
          />
        ))}
      {settings && (
        <Settings
          lib={lib}
          run={task}
          report={report}
          close={() => setSettings(false)}
        />
      )}
      <div className="workspace" hidden={settings}>
        {place ? (
          <Reader
            key={place.key}
            start={place}
            go={go}
            lib={lib}
            drafts={drafts}
            report={report}
            refresh={refresh}
          />
        ) : (
          <Home
            lib={lib}
            busy={!!busy}
            run={task}
            logout={logout}
            clearTrackDrafts={drafts.clearTrackDrafts}
            go={go}
            demo={() => task("Opening sample", demo)}
            importFiles={() =>
              task("Importing", async () => {
                const call = api.Import();
                cancelImport.current = call;
                const result = await call;
                if (result.Keys?.length) {
                  await refresh();
                  go(result.Keys[0], 0);
                  setMessage(
                    "Imported " +
                      result.Keys.length +
                      (result.Keys.length === 1 ? " segment" : " segments") +
                      " · " +
                      result.Skipped +
                      (result.Skipped === 1 ? " row" : " rows") +
                      " filtered · " +
                      result.Incomplete +
                      " incomplete." +
                      (result.Incomplete ? " Reopen the file to resume." : ""),
                  );
                } else setMessage("No recordings added.");
              })
            }
          />
        )}
      </div>
    </div>
  );
}
type Runner = (label: string, fn: () => Promise<unknown>) => Promise<void>;
function Home({
  lib,
  busy,
  run,
  logout,
  clearTrackDrafts,
  go,
  demo,
  importFiles,
}: {
  lib: Library;
  busy: boolean;
  run: Runner;
  logout: () => Promise<void>;
  clearTrackDrafts: NoteDrafts["clearTrackDrafts"];
  go: (
    key: string,
    id?: number,
    follow?: boolean,
    mode?: string,
    match?: string,
  ) => void;
  demo: () => void;
  importFiles: () => void;
}) {
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("All");
  const [searchSaved, setSearchSaved] = useState(false);
  const [address, setAddress] = useState(lib.Profiles?.[0]?.Origin || "");
  const [remember, setRemember] = useState(
    lib.Profiles?.[0]?.Remember || false,
  );
  const [record, setRecord] = useState(false);
  const [confirmRecord, setConfirmRecord] = useState(false);
  const [tested, setTested] = useState("");
  const [remove, setRemove] = useState("");
  const token = useRef<HTMLInputElement>(null);
  const first = useRef<HTMLInputElement>(null);
  const remote = lib.Status.Sessions || [];
  const liveKeys = new Set(remote.map((r) => r.Track.Key));
  const archives = (lib.Archives || [])
    .filter((t) => !liveKeys.has(t.Key))
    .map((Track) => ({
      Track,
      Status:
        Track.Format === "Synthetic"
          ? "Sample"
          : Track.Ended
            ? "Saved · Ended"
            : "Saved",
      Recording: false,
    }));
  const all = [...remote, ...archives].sort(
    (a, b) =>
      Number(b.Track.Favorite) - Number(a.Track.Favorite) ||
      Number(liveKeys.has(b.Track.Key)) - Number(liveKeys.has(a.Track.Key)) ||
      b.Track.Updated - a.Track.Updated ||
      a.Track.Name.localeCompare(b.Track.Name),
  );
  const results = all.filter(
    ({ Track: t }) =>
      [t.Name, t.Origin, t.Format, t.ID]
        .join(" ")
        .toLowerCase()
        .includes(query.toLowerCase()) &&
      (filter === "All" ||
        (filter === "Favorites" && t.Favorite) ||
        (filter === "Active" && liveKeys.has(t.Key) && !t.Ended) ||
        (filter === "Ended" && t.Ended) ||
        (filter === "Saved" && !!t.Last && !t.Key.startsWith("live:"))),
  );
  const open = (t: Track) => go(t.Key, 0, liveKeys.has(t.Key) && !t.Ended);
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (document.querySelector(".workspace[hidden]")) return;
      if (e.key === "Escape" && searchSaved) {
        setSearchSaved(false);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        if (e.shiftKey && lib.Archives?.length) setSearchSaved(true);
        if (searchSaved)
          document.querySelector<HTMLInputElement>(".archive input")?.focus();
        else first.current?.focus();
      }
    };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [searchSaved, lib.Archives?.length]);
  function signIn(e: FormEvent) {
    e.preventDefault();
    void run("Signing in", async () => {
      await api
        .Connect(address, token.current?.value || "", remember, record)
        .finally(() => {
          if (token.current) token.current.value = "";
        });
      clearTrackDrafts("live:");
      setFilter("All");
      setQuery("");
    });
  }
  const profile = lib.Profiles?.find((p) => p.Origin === address);
  const active = lib.Status.State === "Connected";
  return (
    <main className="home">
      <section className="ledger">
        <div className="sectionhead">
          <h1>Sessions</h1>
          <div className="actions">
            {!!lib.Archives?.length && (
              <button
                className="flat"
                aria-pressed={searchSaved}
                onClick={() => setSearchSaved(!searchSaved)}
              >
                <Search />
                {searchSaved ? "Show sessions" : "Find in recordings"}
              </button>
            )}
            <button className="flat" disabled={busy} onClick={importFiles}>
              <FolderOpen />
              Import JSONL
            </button>
          </div>
        </div>
        {searchSaved ? (
          <ArchiveSearch
            tracks={lib.Archives || []}
            open={(key, id, term) => go(key, id, false, "", term)}
          />
        ) : all.length > 0 ? (
          <>
            <div className="filters">
              <label className="search">
                <Search />
                <input
                  type="search"
                  ref={first}
                  value={query}
                  aria-label="Find character or server"
                  placeholder="Find character or server"
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && results[0]?.Track.Last)
                      open(results[0].Track);
                  }}
                  onChange={(e) => setQuery(e.target.value)}
                />
              </label>
              <select
                aria-label="Session filter"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              >
                {["All", "Active", "Ended", "Saved", "Favorites"].map((f) => (
                  <option key={f}>{f}</option>
                ))}
              </select>
            </div>
            <div
              className="rows"
              onKeyDown={(e) => {
                if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
                const list = Array.from(
                  e.currentTarget.querySelectorAll<HTMLButtonElement>(
                    ".entry:not(:disabled)",
                  ),
                );
                const pos = list.indexOf(e.target as HTMLButtonElement);
                if (pos >= 0) {
                  e.preventDefault();
                  list[pos + (e.key === "ArrowDown" ? 1 : -1)]?.focus();
                }
              }}
            >
              {results.length === 0 && (
                <p>
                  No matching sessions.{" "}
                  <button
                    className="flat"
                    onClick={() => {
                      setFilter("All");
                      setQuery("");
                    }}
                  >
                    Clear filters
                  </button>
                </p>
              )}
              {results.map(({ Track: t, Status, Recording }) => (
                <div className="session" key={t.Key}>
                  <button
                    className="icon"
                    aria-label={"Favorite " + t.Name}
                    aria-pressed={t.Favorite}
                    disabled={!t.Last}
                    onClick={() =>
                      run("Saving", () => api.Favorite(t.Key, !t.Favorite))
                    }
                  >
                    <Star fill={t.Favorite ? "currentColor" : "none"} />
                  </button>
                  <button
                    className="entry"
                    disabled={!t.Last || busy}
                    onClick={() => open(t)}
                  >
                    <span>
                      <strong>{t.Name}</strong>
                      <small>{t.Origin}</small>
                    </span>
                    <span className="hp">
                      {t.MaxHP ? t.HP + "/" + t.MaxHP + " HP" : ""}
                    </span>
                    <span className="right">
                      <span className={Status === "Following" ? "online" : ""}>
                        {Status}
                        {Recording && !t.Ended ? " · Recording" : ""}
                        {t.Incomplete
                          ? " · Incomplete"
                          : t.Partial
                            ? " · Partial"
                            : ""}
                      </span>
                      <small>{stamp(t.Updated)}</small>
                    </span>
                  </button>
                  {!liveKeys.has(t.Key) && (
                    <button
                      className="icon"
                      aria-label={"Delete " + t.Name}
                      onClick={() => setRemove(t.Key)}
                    >
                      <Trash2 />
                    </button>
                  )}
                  {remove === t.Key && (
                    <div className="remove">
                      Delete {t.Name} and all its notes?{" "}
                      <button onClick={() => setRemove("")}>Cancel</button>
                      <button
                        className="primary"
                        onClick={() =>
                          run("Deleting", async () => {
                            await api.Delete(t.Key);
                            clearTrackDrafts(t.Key);
                            setRemove("");
                          })
                        }
                      >
                        Delete recording
                      </button>
                    </div>
                  )}
                </div>
              ))}
            </div>
          </>
        ) : (
          <div className="empty">
            <BookOpen size={36} />
            <h2>{active ? "No sessions available" : "No recordings yet"}</h2>
            {active && (
              <p>
                Check the character grant and enter the game on a separate
                connection.
              </p>
            )}
          </div>
        )}
        {!searchSaved && (
          <div className="sample">
            <Users />
            <span>
              <strong>Sample play</strong>
              <small>Wren, Rook &amp; Hester · Synthetic</small>
            </span>
            <button disabled={busy} onClick={demo}>
              Open sample <ArrowRight />
            </button>
          </div>
        )}
      </section>
      <aside className="connect">
        <h2>{active ? "Game server" : "Connect to a game"}</h2>
        {active ? (
          <>
            <p className="mono">{lib.Status.Origin}</p>
            <p>
              {remote.length} {remote.length === 1 ? "session" : "sessions"} ·{" "}
              {remote.filter((x) => x.Recording && !x.Track.Ended).length}{" "}
              recording
            </p>
            <p>
              {lib.Status.Recording
                ? "Only sessions with history and export access are saved."
                : "Temporary sessions close when you sign out."}
            </p>
            {confirmRecord ? (
              <div className="recordchoice">
                <p>
                  {lib.Status.Recording
                    ? "Keep existing recordings and switch to temporary viewing?"
                    : "Save available history and new events for all permitted sessions? Temporary notes will close."}
                </p>
                <div className="actions">
                  <button onClick={() => setConfirmRecord(false)}>
                    Cancel
                  </button>
                  <button
                    disabled={busy}
                    className="primary"
                    onClick={() =>
                      run("Updating recording", async () => {
                        await api.Recording(!lib.Status.Recording);
                        clearTrackDrafts("live:");
                        setConfirmRecord(false);
                      })
                    }
                  >
                    {lib.Status.Recording
                      ? "Stop recording"
                      : "Start recording"}
                  </button>
                </div>
              </div>
            ) : (
              <button
                disabled={busy}
                className="text"
                onClick={() => setConfirmRecord(true)}
              >
                {lib.Status.Recording ? "Stop recording…" : "Start recording…"}
              </button>
            )}
            <p>
              <button
                disabled={busy}
                onClick={() => run("Disconnecting", logout)}
              >
                Disconnect
              </button>
            </p>
          </>
        ) : (
          <form onSubmit={signIn}>
            {lib.Status.Origin && (
              <p role="status">{errorText(lib.Status.State)}</p>
            )}
            {lib.Profiles?.length ? (
              <label>
                Saved server
                <select
                  value={profile?.Origin || ""}
                  onChange={(e) => {
                    const addr = e.target.value;
                    setAddress(addr);
                    setRemember(
                      !!lib.Profiles?.find((p) => p.Origin === addr)?.Remember,
                    );
                    setTested("");
                    if (token.current) token.current.value = "";
                  }}
                >
                  <option value="">New address</option>
                  {lib.Profiles.map((p) => (
                    <option key={p.Origin}>{p.Origin}</option>
                  ))}
                </select>
              </label>
            ) : null}
            <label>
              Server address
              <input
                required
                type="url"
                value={address}
                placeholder="https://game.example.org"
                spellCheck="false"
                autoComplete="off"
                onChange={(e) => {
                  setAddress(e.target.value);
                  setTested("");
                  setRemember(false);
                  if (token.current) token.current.value = "";
                }}
              />
            </label>
            <button
              type="button"
              className="text"
              disabled={!address || busy}
              onClick={() =>
                run("Checking server", async () => {
                  const h = await api.Check(address);
                  setTested("Observer v" + h.Version + " · " + h.Build);
                })
              }
            >
              Check compatibility
            </button>
            {tested && <small role="status">{tested}</small>}
            <label>
              Observer token
              <input
                type="password"
                key={lib.Status.Origin}
                ref={token}
                required={!profile?.Remember}
                placeholder={
                  profile?.Remember
                    ? "Saved in keyring"
                    : "Issued by the operator"
                }
                autoComplete="off"
                maxLength={64}
              />
            </label>
            <label className="choice">
              <input
                type="checkbox"
                checked={remember}
                onChange={(e) => setRemember(e.target.checked)}
              />
              Remember token in system keyring
            </label>
            <label className="choice">
              <input
                type="checkbox"
                checked={record}
                onChange={(e) => setRecord(e.target.checked)}
              />
              Record permitted sessions locally
            </label>
            <button className="primary full" disabled={busy}>
              Sign in <ArrowRight />
            </button>
            <p className="hint">
              Use the game’s HTTP address and a separate observer token. Keep
              your player password private.
            </p>
          </form>
        )}
        {active && !remote.length && <p>Waiting for the next login.</p>}
      </aside>
    </main>
  );
}

function Settings({
  lib,
  run,
  report,
  close,
}: {
  lib: Library;
  run: Runner;
  report: (e: unknown) => void;
  close: () => void;
}) {
  const [days, setDays] = useState(lib.Days);
  return (
    <main className="settings">
      <h1>Settings</h1>
      <Models report={report} />
      <h2>Retention</h2>
      <p>
        Delete recordings and notes after this many days without new events. The
        limit applies now and each time Observer opens.
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void run("Applying retention", async () => {
            await api.Retention(days);
            close();
          });
        }}
      >
        <label>
          Days to keep
          <input
            type="number"
            min={1}
            max={3650}
            value={days}
            required
            onChange={(e) => setDays(Number(e.target.value))}
          />
        </label>
        <button className="primary" disabled={days === lib.Days}>
          Apply and prune
        </button>
      </form>
      <h2>Saved servers</h2>
      {lib.Profiles?.length ? (
        lib.Profiles.map((p) => (
          <p className="sectionhead" key={p.Origin}>
            {p.Origin} {p.Remember ? " · Keyring" : ""}
            <button
              onClick={() =>
                run("Removing profile", () => api.Forget(p.Origin))
              }
            >
              Forget
            </button>
          </p>
        ))
      ) : (
        <p>No saved servers.</p>
      )}
      <h2>Keyboard</h2>
      <p>
        Space pauses or plays. Left and right step by event. Hold Shift for
        commands or Alt for rounds. Home jumps to the first available event. End
        jumps to the latest event. Ctrl+F searches. Ctrl+B opens a bookmark. On
        Sessions, Ctrl+Shift+F searches saved transcripts. Use Command on Mac.
      </p>
      <small>Observer · {lib.Build}</small>
      <button onClick={close}>Done</button>
    </main>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
