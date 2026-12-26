import { useState } from "react";
import type { Outing } from "./api";
import { goals } from "./text";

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
  preparing,
  start,
  stop,
  watch,
}: {
  outing: Outing;
  preparing: boolean;
  start: (goal: string) => void;
  stop: () => Promise<void>;
  watch?: () => void;
}) {
  const [goal, setGoal] = useState(o.Goal || Object.keys(goals)[0]);
  const [stopping, setStopping] = useState(false);
  const out = !!o.ID && !o.Terminal && !preparing;
  const over = !!o.ID && o.Terminal && !preparing;
  return (
    <section className="errand" aria-label={"Errand for " + o.Name}>
      <div role="status">
        <h2>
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
              : (goals[o.Goal] || o.Goal) + "."}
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
          className="replies"
          onSubmit={(e) => {
            e.preventDefault();
            start(goal);
          }}
        >
          <select
            aria-label="Errand"
            value={goal}
            disabled={preparing}
            onChange={(e) => setGoal(e.target.value)}
          >
            {Object.entries(goals).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          <button className="primary" disabled={preparing}>
            {over ? "Start again" : "Start"}
          </button>
        </form>
      )}
    </section>
  );
}
