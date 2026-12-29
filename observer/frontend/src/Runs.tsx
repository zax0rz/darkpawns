import { useState, type CSSProperties } from "react";
import { PanelLeft, Settings2 } from "lucide-react";
import { type Library, type Outing, type Track } from "./api";
import { Brand, type Go, type Page, type Runner } from "./App";
import { Remove } from "./Library";
import { came, called, over, when } from "./text";

const shown = 40;

// The column of who is playing now and what has been played.
export default function Runs({
  lib,
  outings,
  preparing,
  at,
  page,
  removing,
  setRemoving,
  run,
  forget,
  go,
  replay,
  home,
  open,
  fold,
}: {
  lib: Library;
  outings: Outing[];
  preparing: string;
  at: string;
  page: Page;
  removing: string;
  setRemoving: (key: string) => void;
  run: Runner;
  forget: (key: string) => void;
  go: Go;
  replay: (key: string, id: number) => void;
  home: (name: string) => void;
  open: (page: Page) => void;
  fold: () => void;
}) {
  const [all, setAll] = useState(false);
  // A game can hold on to a character whose errand is over.
  const sessions = (lib.Status.Sessions || []).map((s) =>
    over(lib.Runs?.[s.Track.Key])
      ? { ...s, Track: { ...s.Track, Ended: true } }
      : s,
  );
  const playing = sessions.filter(
    (s) => !s.Track.Ended && !outings.some((o) => o.Name === s.Track.Name),
  );
  const live = new Set(
    sessions.filter((s) => !s.Track.Ended).map((s) => s.Track.Key),
  );
  const saved = lib.Archives || [];
  const past: Track[] = [
    ...sessions
      .map((s) => s.Track)
      .filter((t) => t.Ended && !saved.some((a) => a.Key === t.Key)),
    ...saved,
  ]
    // A run without an errand on the owner's own game is only a character
    // being got ready. It stays in All runs, and so does the old sample.
    .filter(
      (t) =>
        t.Last &&
        !live.has(t.Key) &&
        t.Format !== "Synthetic" &&
        lib.Runs?.[t.Key]?.Goal !== "",
    )
    .sort((a, b) => b.Updated - a.Updated);
  const here = (key: string) => (!page && at === key ? "page" : undefined);
  const state = (o: Outing) =>
    preparing === o.Name
      ? "Getting ready"
      : o.ID && !o.Terminal
        ? "Out, step " + o.Step
        : "Home";
  const connected = lib.Status.State === "Connected";
  return (
    <aside className="runs" aria-label="Runs">
      <header>
        <Brand />
        <button
          className="icon"
          title="Hide runs"
          aria-label="Hide runs"
          onClick={fold}
        >
          <PanelLeft />
        </button>
      </header>
      <div className="lists">
        <h2>Playing</h2>
        <ul>
          {outings.map((o) => {
            const out = !!o.ID && !o.Terminal && preparing !== o.Name;
            return (
              <li key={o.Name}>
                <button
                  className="run"
                  aria-current={
                    (out && o.Track ? here(o.Track) : here("")) || undefined
                  }
                  onClick={() =>
                    out && o.Track ? go(o.Track, 0, true) : home(o.Name)
                  }
                >
                  <strong>{o.Name}</strong>
                  <small className={out ? "online" : ""}>{state(o)}</small>
                </button>
              </li>
            );
          })}
          {playing.map(({ Track: t, Status }) => (
            <li key={t.Key}>
              <button
                className="run"
                disabled={!t.Last}
                aria-current={here(t.Key)}
                onClick={() => go(t.Key, 0, true)}
              >
                <strong>{t.Name}</strong>
                <small className={Status === "Following" ? "online" : ""}>
                  {Status === "Following" ? "Live" : Status}
                </small>
              </button>
            </li>
          ))}
          {(!connected || (!outings.length && !playing.length)) && (
            <li>
              <button
                className="run"
                aria-current={here("")}
                onClick={() => home("")}
              >
                <strong>
                  {connected ? "Nobody yet" : "Connect to a game"}
                </strong>
              </button>
            </li>
          )}
        </ul>
        <h2>Past runs</h2>
        {!past.length && (
          <p className="hint">Runs show up here once they end.</p>
        )}
        <ul>
          {past.slice(0, all ? undefined : shown).map((t) => {
            const held = lib.Runs?.[t.Key];
            const name = called(t, held);
            return (
              <li
                key={t.Key}
                style={
                  t.Key.startsWith("live:")
                    ? undefined
                    : ({
                        "--custom-contextmenu": "run",
                        "--custom-contextmenu-data": t.Key,
                      } as CSSProperties)
                }
              >
                <button
                  className="run"
                  aria-current={here(t.Key)}
                  onClick={() => replay(t.Key, t.First)}
                >
                  <strong>{name}</strong>
                  <small>
                    {[
                      came(held) || t.Origin.replace(/^https?:\/\//, ""),
                      when(t.Updated, true),
                    ].join(" · ")}
                  </small>
                </button>
                {removing === t.Key && (
                  <Remove
                    track={t}
                    name={name}
                    run={run}
                    forget={forget}
                    close={() => setRemoving("")}
                  />
                )}
              </li>
            );
          })}
        </ul>
        {past.length > shown && !all && (
          <button className="text" onClick={() => setAll(true)}>
            Show {past.length - shown} more
          </button>
        )}
      </div>
      <footer>
        <span
          role="status"
          className={connected ? "linkstate online" : "linkstate offline"}
          title={lib.Status.Origin}
        >
          {connected
            ? "Connected"
            : lib.Status.State === "Connecting"
              ? "Connecting"
              : lib.Status.Origin
                ? "Interrupted"
                : "Offline"}
        </span>
        <button
          className="flat"
          aria-pressed={page === "library"}
          onClick={() => open("library")}
        >
          All runs
        </button>
        <button
          className="icon"
          title="Settings"
          aria-label="Settings"
          aria-pressed={page === "settings"}
          onClick={() => open("settings")}
        >
          <Settings2 />
        </button>
      </footer>
    </aside>
  );
}
