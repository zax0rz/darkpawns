import { useState } from "react";
import { Minus, Plus } from "lucide-react";
import { api, type Library } from "./api";
import type { Look, Runner } from "./App";
import Models from "./Models";

export default function Settings({
  lib,
  busy,
  scale,
  setScale,
  look,
  setLook,
  logout,
  forget,
  run,
  report,
  close,
}: {
  lib: Library;
  busy: boolean;
  scale: number;
  setScale: (n: number) => void;
  look: Look;
  setLook: (look: Look) => void;
  logout: () => Promise<void>;
  forget: (key: string) => void;
  run: Runner;
  report: (e: unknown) => void;
  close: () => void;
}) {
  const [days, setDays] = useState(lib.Days);
  const [confirmRecord, setConfirmRecord] = useState(false);
  return (
    <main className="settings">
      <h1>Settings</h1>
      <Models report={report} />
      <h2 id="look">Appearance</h2>
      <div className="looks" role="group" aria-labelledby="look">
        {(
          [
            ["", "Match the desktop"],
            ["light", "Light"],
            ["dark", "Dark"],
          ] as const
        ).map(([value, name]) => (
          <button
            key={name}
            aria-pressed={look === value}
            onClick={() => setLook(value)}
          >
            {name}
          </button>
        ))}
      </div>
      <h2>Text size</h2>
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
          title="Normal text size"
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
      {lib.Status.Origin && (
        <section>
          <h2>Game server</h2>
          <p className="mono">{lib.Status.Origin}</p>
          <p>
            {lib.Status.Recording
              ? "Runs you may keep are saved on this computer."
              : "Runs are gone when you sign out."}
          </p>
          {confirmRecord ? (
            <div className="recordchoice">
              <p>
                {lib.Status.Recording
                  ? "Keep existing recordings and switch to temporary viewing?"
                  : "Save available history and new events for all permitted sessions? Temporary notes will close."}
              </p>
              <div className="actions">
                <button onClick={() => setConfirmRecord(false)}>Cancel</button>
                <button
                  disabled={busy}
                  className="primary"
                  onClick={() =>
                    run("Updating recording", async () => {
                      await api.Recording(!lib.Status.Recording);
                      forget("live:");
                      setConfirmRecord(false);
                    })
                  }
                >
                  {lib.Status.Recording ? "Stop recording" : "Start recording"}
                </button>
              </div>
            </div>
          ) : (
            <button
              disabled={busy}
              className="text"
              onClick={() => setConfirmRecord(true)}
            >
              {lib.Status.Recording ? "Stop keeping runs…" : "Keep runs…"}
            </button>
          )}
          <button disabled={busy} onClick={() => run("Signing out", logout)}>
            Sign out
          </button>
        </section>
      )}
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
        jumps to the latest event. Ctrl+F searches. Ctrl+B opens a bookmark. In
        All runs, Ctrl+Shift+F searches saved transcripts. The View menu lists
        the rest. Use Command on Mac.
      </p>
      <small>Observer · {lib.Build}</small>
      <button onClick={close}>Done</button>
    </main>
  );
}
