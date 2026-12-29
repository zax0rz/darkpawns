import { useEffect, useRef, useState } from "react";
import { FolderOpen, Search, Star, Trash2 } from "lucide-react";
import { api, type Library as Shelf, type Track } from "./api";
import type { Go, Runner } from "./App";
import { ArchiveSearch } from "./Archive";
import { came, called, when } from "./text";

export function Remove({
  track,
  name,
  run,
  forget,
  close,
}: {
  track: Track;
  name: string;
  run: Runner;
  forget: (key: string) => void;
  close: () => void;
}) {
  return (
    <div className="remove" role="group" aria-label={"Delete " + name}>
      <span>Delete this run and its notes?</span>
      <button autoFocus onClick={close}>
        Cancel
      </button>
      <button
        className="primary"
        onClick={() =>
          run("Deleting", async () => {
            await api.Delete(track.Key);
            forget(track.Key);
            close();
          })
        }
      >
        Delete run
      </button>
    </div>
  );
}

// Every recording, with search inside them. The runs column shows the few that
// matter day to day.
export default function Library({
  lib,
  busy,
  run,
  forget,
  go,
  importFiles,
}: {
  lib: Shelf;
  busy: boolean;
  run: Runner;
  forget: (key: string) => void;
  go: Go;
  importFiles: () => void;
}) {
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("All");
  const [searchSaved, setSearchSaved] = useState(false);
  const [remove, setRemove] = useState("");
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
      [called(t, lib.Runs?.[t.Key]), t.Name, t.Origin, t.Format, t.ID]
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
  return (
    <main className="library">
      <div className="sectionhead">
        <h1>All runs</h1>
        <div className="actions">
          {!!lib.Archives?.length && (
            <button
              className="flat"
              aria-pressed={searchSaved}
              onClick={() => setSearchSaved(!searchSaved)}
            >
              <Search />
              {searchSaved ? "Show runs" : "Find in recordings"}
            </button>
          )}
          <button className="flat" disabled={busy} onClick={importFiles}>
            <FolderOpen />
            Import recording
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
                aria-label="Find a run"
                placeholder="Find a run"
                onKeyDown={(e) => {
                  if (e.key === "Enter" && results[0]?.Track.Last)
                    open(results[0].Track);
                }}
                onChange={(e) => setQuery(e.target.value)}
              />
            </label>
            <select
              aria-label="Run filter"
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
                No matching runs.{" "}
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
            {results.map(({ Track: t, Status, Recording }) => {
              const name = called(t, lib.Runs?.[t.Key]);
              return (
                <div className="session" key={t.Key}>
                  <button
                    className="icon"
                    aria-label={"Favorite " + name}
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
                      <strong>{name}</strong>
                      <small>
                        {[
                          name === t.Name ? "" : t.Name,
                          came(lib.Runs?.[t.Key]),
                          t.Origin,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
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
                      <small>{when(t.Updated)}</small>
                    </span>
                  </button>
                  {!liveKeys.has(t.Key) && (
                    <button
                      className="icon"
                      aria-label={"Delete " + name}
                      onClick={() => setRemove(t.Key)}
                    >
                      <Trash2 />
                    </button>
                  )}
                  {remove === t.Key && (
                    <Remove
                      track={t}
                      name={name}
                      run={run}
                      forget={forget}
                      close={() => setRemove("")}
                    />
                  )}
                </div>
              );
            })}
          </div>
        </>
      ) : (
        <p className="blank">
          No runs yet. Import a recording or connect to a game that lets you
          keep them.
        </p>
      )}
    </main>
  );
}
