import { useState } from "react";
import type { Outing } from "./api";
import { goals, meant, said } from "./text";

const steps = (n: number) => n + (n === 1 ? " step" : " steps");
const endings: Record<string, string> = {
  completed: "finished the errand in",
  stopped: "was stopped after",
  exhausted: "ran out of steps or time after",
  escalated: "gave up after",
};

// One row for a character the owner can send out: before, during and after.
export default function Errand({
  outing: o,
  home,
  preparing,
  start,
  stop,
  watch,
}: {
  outing: Outing;
  home: boolean;
  preparing: boolean;
  start: (goal: string) => void;
  stop: () => Promise<void>;
  watch?: () => void;
}) {
  const [goal, setGoal] = useState(said(o.Goal));
  const [error, setError] = useState("");
  const [stopping, setStopping] = useState(false);
  const out = !!o.ID && !o.Terminal && !preparing;
  const over = !!o.ID && o.Terminal && !preparing;
  return (
    <section className="errand" aria-label={"Errand for " + o.Name}>
      <div role="status">
        <h2 className="voice">
          {preparing
            ? `Getting ${o.Name} ready`
            : out
              ? `${o.Name} is out`
              : over
                ? o.Silent
                  ? `${o.Name} stopped after ${steps(o.Step)}`
                  : `${o.Name} ${endings[o.State] || "stopped after"} ${steps(o.Step)}`
                : `Send ${o.Name} out`}
        </h2>
        {over && o.Silent && (
          <p>The model didn't answer. Check it in Settings.</p>
        )}
        {(preparing || out) && (
          <p>
            {preparing
              ? "A new morning takes about half a minute."
              : said(o.Goal).replace(/[.!?]*$/, ".")}
          </p>
        )}
      </div>
      {out ? (
        <div className="replies">
          {o.Step > 0 && (
            <small>
              Step {o.Step} · {o.Room}
            </small>
          )}
          <button
            className="flat"
            disabled={stopping}
            onClick={() => {
              setStopping(true);
              void stop().finally(() => setStopping(false));
            }}
          >
            Stop errand
          </button>
          {watch && (
            <button className="primary" onClick={watch}>
              Watch {o.Name}
            </button>
          )}
        </div>
      ) : (
        <form
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            const words = goal.trim().replace(/\s+/g, " ");
            // The harness refuses one word, so a slip is not taken for a goal.
            if (!words.includes(" "))
              return setError("Say it in two words or more.");
            setError("");
            start(meant(words));
          }}
        >
          <label htmlFor={"goal" + o.Name}>What should {o.Name} do?</label>
          <div className="replies">
            <input
              id={"goal" + o.Name}
              value={goal}
              maxLength={200}
              autoComplete="off"
              autoFocus={home}
              onFocus={(e) => e.target.select()}
              disabled={preparing}
              onChange={(e) => setGoal(e.target.value)}
              aria-invalid={!!error}
              aria-describedby={error ? "goalerror" + o.Name : undefined}
            />
            <button className="primary" disabled={preparing}>
              {over && goal.trim() === said(o.Goal) ? "Start again" : "Start"}
            </button>
          </div>
          {error && (
            <p id={"goalerror" + o.Name} role="alert">
              {error}
            </p>
          )}
          <div className="ideas" hidden={!!o.ID || preparing}>
            {Object.values(goals).map((v) => (
              <button
                key={v}
                type="button"
                disabled={preparing}
                onClick={() => {
                  setGoal(v);
                  setError("");
                }}
              >
                {v}
              </button>
            ))}
          </div>
        </form>
      )}
    </section>
  );
}
