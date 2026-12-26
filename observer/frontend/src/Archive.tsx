import { useEffect, useState } from "react";
import { Search } from "lucide-react";
import { api, type Filter, type Hit, type Track } from "./api";
import { stamp, matchRange } from "./text";

export const emptyFilter: Filter = {
  Text: "",
  Name: "",
  Key: "",
  Category: "",
  From: 0,
  Until: 0,
  Bookmarks: false,
  Before: 0,
};

export function highlight(text: string, match: string) {
  const term = match.trim();
  if (!term) return text;
  const at = matchRange(text, term);
  return !at ? (
    text
  ) : (
    <>
      {text.slice(0, at[0])}
      <mark>{text.slice(at[0], at[1])}</mark>
      {text.slice(at[1])}
    </>
  );
}

export function ArchiveSearch({
  tracks,
  open,
}: {
  tracks: Track[];
  open: (track: string, id: number, term: string) => void;
}) {
  const [query, setQuery] = useState(emptyFilter);
  const [hits, setHits] = useState<Hit[]>();
  const [error, setError] = useState("");
  const names = Array.from(new Set(tracks.map((t) => t.Name))).sort();
  const term = query.Text.trim();
  useEffect(() => {
    let active = true;
    let request: ReturnType<typeof api.Find> | undefined;
    setHits(undefined);
    setError("");
    if (!term) return;
    const timer = window.setTimeout(() => {
      request = api.Find(query);
      request
        .then((data) => {
          if (active) setHits(data || []);
        })
        .catch((e) => {
          if (active) setError(e instanceof Error ? e.message : String(e));
        });
    }, 140);
    return () => {
      active = false;
      clearTimeout(timer);
      request?.cancel();
    };
  }, [query, term]);
  const jump = (h: Hit) => open(h.Key, h.ID, term);
  return (
    <section className="archive" aria-label="Find in recordings">
      <div className="filters">
        <label className="search">
          <Search />
          <input
            autoFocus
            type="search"
            maxLength={200}
            aria-label="Search saved transcripts"
            placeholder="Search saved transcripts"
            value={query.Text}
            onChange={(e) =>
              setQuery({ ...query, Text: e.target.value, Before: 0 })
            }
            onKeyDown={(e) => {
              if (e.key === "Enter" && hits?.[0]) jump(hits[0]);
            }}
          />
        </label>
        <select
          aria-label="Recorded character"
          value={query.Name}
          onChange={(e) =>
            setQuery({ ...query, Name: e.target.value, Before: 0 })
          }
        >
          <option value="">All characters</option>
          {names.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </select>
      </div>
      {error ? (
        <p role="alert">{error}</p>
      ) : !term ? (
        <p className="hint">
          Enter a command or a phrase from the game. Searches saved transcripts
          only.
        </p>
      ) : !hits ? (
        <p role="status">Searching…</p>
      ) : !hits.length ? (
        <p role="status">No matching events.</p>
      ) : (
        hits.map((h) => (
          <button className="hit" onClick={() => jump(h)} key={h.Row}>
            <strong>{h.Name}</strong>
            <small>
              {h.Origin} · {stamp(h.At)} · #{h.ID} · {h.Kind}
            </small>
            <span>{highlight(h.Text, term)}</span>
          </button>
        ))
      )}
      <div className="actions">
        {hits?.length === 50 && (
          <button
            onClick={() => {
              setQuery({ ...query, Before: hits[49].Row });
              window.scrollTo(0, 0);
            }}
          >
            Earlier results
          </button>
        )}
        {query.Before > 0 && (
          <button onClick={() => setQuery({ ...query, Before: 0 })}>
            Newest results
          </button>
        )}
      </div>
    </section>
  );
}
