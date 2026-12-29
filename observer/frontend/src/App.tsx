import { useCallback, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { Events, Window } from "@wailsio/runtime";
import { ArrowLeft, PanelLeft } from "lucide-react";
import { api, type Library as Shelf, type Outing, type Question } from "./api";
import { called, said } from "./text";
import Reader from "./Reader";
import Asking from "./Asking";
import Errand from "./Errand";
import Connect from "./Connect";
import Library from "./Library";
import Runs from "./Runs";
import Settings from "./Settings";
import "./style.css";

export type Place = {
  key: string;
  id: number;
  follow: boolean;
  mode?: string;
  match?: string;
  play?: boolean;
};
export type Page = "" | "settings" | "library";
export type Go = (
  key: string,
  id?: number,
  follow?: boolean,
  mode?: string,
  match?: string,
) => void;
export type Runner = (
  label: string,
  fn: () => Promise<unknown>,
) => Promise<void>;
type Imported = Awaited<ReturnType<typeof api.Import>>;
type Draft = { track: string; event: number; text: string };

// The reader unmounts on a perspective change or a trip home.
// Unsubmitted notes belong to this window only.
function useNoteDrafts(lib?: Shelf) {
  const [entries, set] = useState(() => new Map<string, Draft>());
  useEffect(() => {
    if (!lib) return;
    set((prev) => {
      if (!prev.size) return prev;
      const next = new Map(prev);
      for (const [key, { track, event }] of prev) {
        if (track.startsWith("sample:")) continue;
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

export function errorText(e: unknown) {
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

// Empty follows the desktop.
export type Look = "" | "light" | "dark";

// Below this many rem the runs column gives its room to the page. A game takes
// it sooner, because it writes 80 columns.
const room = { page: 56, game: 84 };
function useNarrow(scale: number, below: number) {
  const [width, setWidth] = useState(window.innerWidth);
  useEffect(() => {
    const measure = () => setWidth(window.innerWidth);
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);
  return width / ((16 * scale) / 100) < below;
}

function App() {
  const [lib, setLib] = useState<Shelf>();
  const drafts = useNoteDrafts(lib);
  const [place, setPlace] = useState<Place>();
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState("");
  const [scale, setScale] = useState(() =>
    Math.min(160, Math.max(80, Number(localStorage.getItem("scale")) || 100)),
  );
  const [look, setLook] = useState<Look>(() => {
    const kept = localStorage.getItem("look");
    return kept === "light" || kept === "dark" ? kept : "";
  });
  const [page, open] = useState<Page>("");
  const narrow = useNarrow(scale, place && !page ? room.game : room.page);
  const [column, setColumn] = useState<boolean>();
  useEffect(() => setColumn(undefined), [narrow]);
  const [who, setWho] = useState("");
  const [removing, setRemoving] = useState("");
  const [asking, setAsking] = useState<Question[]>([]);
  const [told, setTold] = useState("");
  const [outings, setOutings] = useState<Outing[]>([]);
  const [preparing, setPreparing] = useState("");
  // The errand just started here.
  const [sent, setSent] = useState("");
  const mounted = useRef(true);
  const opened = useRef(false);
  const [returning, setReturning] = useState(false);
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
        if (!opened.current) {
          opened.current = true;
          if (value.Smoke) await demo(true);
          else if (value.Profiles?.[0]?.Remember && !value.Status.Origin) {
            setReturning(true);
            void api
              .Reconnect()
              .then(refresh)
              .catch(report)
              .finally(() => setReturning(false));
          }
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
  // The page follows the desktop unless its owner chose, and the window follows
  // the page.
  useEffect(() => {
    const root = document.documentElement;
    const system = matchMedia("(prefers-color-scheme: dark)");
    const match = () => {
      root.dataset.look = look;
      void api
        .Look(look ? look === "dark" : system.matches)
        .catch(() => undefined);
    };
    match();
    localStorage.setItem("look", look);
    system.addEventListener("change", match);
    return () => system.removeEventListener("change", match);
  }, [look]);
  useEffect(() => {
    const step = () =>
      document.documentElement.classList.toggle("away", !document.hasFocus());
    window.addEventListener("focus", step);
    window.addEventListener("blur", step);
    return () => {
      window.removeEventListener("focus", step);
      window.removeEventListener("blur", step);
    };
  }, []);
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
  const narrowed = useRef(narrow);
  narrowed.current = narrow;
  const show = useCallback((next?: Place) => {
    open("");
    setMessage("");
    setRemoving("");
    setPlace(next);
    if (narrowed.current) setColumn(undefined);
  }, []);
  const go: Go = useCallback(
    (key, id = 0, follow = false, mode = "", match = "") =>
      show({ key, id, follow, mode, match }),
    [show],
  );
  async function send(name: string, goal: string) {
    // Starting means watching. The reader opens once the character is out.
    show();
    setWho(name);
    setPreparing(name);
    try {
      setSent(await api.Start(name, goal));
    } catch (e) {
      report(e);
      setPreparing("");
    }
  }
  useEffect(() => {
    if (!sent || !outings.some((o) => o.ID === sent)) return;
    setPreparing("");
    setSent("");
  }, [outings, sent]);
  // Someone who starts to play is opened once, if nothing else is.
  const met = useRef(new Set<string>());
  useEffect(() => {
    if (!lib || place || page || preparing || returning) return;
    const sessions = lib.Status.Sessions || [];
    const key =
      outings.find((o) => o.Track && o.Step && !o.Terminal)?.Track ||
      sessions.find(
        ({ Track: t, Status }) =>
          Status === "Following" &&
          !t.Ended &&
          t.Last &&
          !lib.Mine?.includes(t.Name),
      )?.Track.Key;
    if (!key || met.current.has(key)) return;
    met.current.add(key);
    go(key, 0, true);
  }, [lib, outings, place, page, preparing, returning, go]);
  async function demo(still = false) {
    const key = await api.Demo();
    show({ key, id: still ? 16 : 1, follow: false, play: !still });
  }
  const question = asking[0];
  const signedIn = !!lib?.Status.Origin;
  const watched =
    place &&
    lib?.Status.Sessions?.find((s) => s.Track.Key === place.key)?.Track;
  const errand =
    outings.find((o) => o.Track && o.Track === place?.key) ||
    outings.find((o) => o.Name === who) ||
    outings[0];
  const out = !!errand?.ID && !errand.Terminal && !preparing;
  // Reading an old run keeps the bar only for a character who is out.
  const barred =
    question ||
    (errand &&
      !page &&
      (!place || out || place.key === errand.Track || preparing));
  const watching = !page && !!place && place.key === question?.Track;
  const run = place && lib?.Runs?.[place.key];
  const title = question
    ? question.Name + (question.Done ? " may be done" : " is stuck")
    : out && errand
      ? errand.Name + ": " + said(errand.Goal)
      : watched || (run && lib?.Archives?.find((t) => t.Key === place.key))
        ? called(watched || { Name: "" }, run)
        : "";
  useEffect(() => {
    void Window.SetTitle((title ? title + " · " : "") + "Dark Pawns Observer");
  }, [title]);
  const logout = async () => {
    await api.Logout();
    drafts.set(new Map());
    show();
  };
  const cancelImport = useRef<ReturnType<typeof api.Import> | null>(null);
  const imported = useCallback(
    async (result: Imported) => {
      if (!result.Keys?.length) return setMessage("No recordings added.");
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
    },
    [refresh, go],
  );
  const importFiles = () =>
    void task("Importing", async () => {
      const call = api.Import();
      cancelImport.current = call;
      await imported(await call);
    });
  const fresh =
    !!lib && !signedIn && !lib.Profiles?.length && !lib.Archives?.length;
  const columned = !fresh && (narrow ? !!column : (column ?? true));
  // Menus are native. They only name what the page should do.
  const commands = useRef<Record<string, (key: string) => void>>({});
  commands.current = {
    import: importFiles,
    settings: () => open("settings"),
    library: () => open("library"),
    runs: () => setColumn(!columned),
    larger: () => setScale((n) => Math.min(160, n + 10)),
    smaller: () => setScale((n) => Math.max(80, n - 10)),
    normal: () => setScale(100),
    open: (key) =>
      go(key, lib?.Archives?.find((t) => t.Key === key)?.First || 0),
    favorite: (key) => {
      const t = lib?.Archives?.find((t) => t.Key === key);
      if (t) void task("Saving", () => api.Favorite(key, !t.Favorite));
    },
    delete: setRemoving,
  };
  useEffect(() => {
    const picked = Events.On("command", (e) =>
      commands.current[e.data.name]?.(e.data.key),
    );
    const dropped = Events.On("imported", (e) => {
      if (e.data.error) report(e.data.error);
      else void imported(e.data.report);
    });
    return () => {
      picked();
      dropped();
    };
  }, [imported, report]);
  if (!lib) return <main role="status">{message || "Opening library…"}</main>;
  const nav = fresh ? (
    <button className="flat back" onClick={() => show()}>
      <ArrowLeft />
      Back
    </button>
  ) : columned ? null : (
    <button
      className="icon"
      title="Show runs"
      aria-label="Show runs"
      onClick={() => setColumn(true)}
    >
      <PanelLeft />
    </button>
  );
  const resting = !place && !page;
  return (
    <div
      className={"app" + (columned ? (narrow ? " drawer" : " columned") : "")}
      data-file-drop-target
    >
      {columned && (
        <Runs
          lib={lib}
          outings={outings}
          preparing={preparing}
          at={place?.key || ""}
          page={page}
          removing={removing}
          setRemoving={setRemoving}
          run={task}
          forget={drafts.clearTrackDrafts}
          go={go}
          replay={(key, id) => show({ key, id, follow: false, play: true })}
          home={(name) => {
            setWho(name);
            show();
          }}
          open={(next) => {
            open(next);
            if (narrow) setColumn(undefined);
          }}
          fold={() => setColumn(narrow ? undefined : false)}
        />
      )}
      {columned && narrow && (
        <div className="shade" onClick={() => setColumn(undefined)} />
      )}
      <div className="stage">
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
        {(page || (resting && !fresh)) && nav && (
          <div className="top">{nav}</div>
        )}
        {page === "settings" && (
          <Settings
            lib={lib}
            busy={!!busy}
            scale={scale}
            setScale={setScale}
            look={look}
            setLook={setLook}
            logout={logout}
            forget={drafts.clearTrackDrafts}
            run={task}
            report={report}
            close={() => open("")}
          />
        )}
        {page === "library" && (
          <Library
            lib={lib}
            busy={!!busy}
            run={task}
            forget={drafts.clearTrackDrafts}
            go={go}
            importFiles={importFiles}
          />
        )}
        <div className="workspace" hidden={!!page}>
          {place ? (
            <Reader
              key={place.key}
              start={place}
              go={go}
              lib={lib}
              nav={nav}
              drafts={drafts}
              report={report}
            />
          ) : returning ? (
            <main className="rest" role="status">
              <h1>Coming back</h1>
              <p>Connecting to {lib.Profiles?.[0]?.Origin}</p>
            </main>
          ) : signedIn && lib.Status.State === "Connected" ? (
            <Rest name={errand?.Name} preparing={!!preparing} out={out} />
          ) : (
            <Connect
              key={lib.Status.Origin}
              lib={lib}
              first={fresh}
              busy={!!busy}
              run={task}
              signedIn={() => drafts.clearTrackDrafts("live:")}
              sample={() => void task("Opening the sample", () => demo())}
            />
          )}
        </div>
      </div>
      {(barred || told) && (
        <footer className="prompt" aria-label="Your character">
          {told && !question && (
            <p className="told" role="status">
              {told}
            </p>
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
            barred &&
            errand && (
              <Errand
                key={errand.Name}
                outing={errand}
                home={resting}
                preparing={preparing === errand.Name}
                start={(goal) => void send(errand.Name, goal)}
                stop={() => api.Stop(errand.Name).catch(report)}
                watch={
                  errand.Track && errand.Track !== place?.key
                    ? () => go(errand.Track, 0, true)
                    : undefined
                }
              />
            )
          )}
        </footer>
      )}
    </div>
  );
}
function Rest({
  name,
  preparing,
  out,
}: {
  name?: string;
  preparing: boolean;
  out: boolean;
}) {
  return (
    <main className="rest">
      <h1>
        {!name
          ? "Nobody is playing"
          : preparing || out
            ? `${name} is setting out`
            : `${name} is home`}
      </h1>
      <p>
        {!name
          ? "The game opens here when someone you may watch signs in."
          : preparing || out
            ? "The game opens here with the first choice."
            : "Say what to do below, and watch it happen here."}
      </p>
    </main>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
