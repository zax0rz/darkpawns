import type { Decision, Decisions } from "./api";
import { clock, said } from "./text";

const percent = (n: number) =>
  n >= 0.995 ? "99%+" : n < 0.01 ? "<1%" : Math.round(n * 100) + "%";
const time = (d: Decision) => Date.parse(String(d.at));

// What came of a choice, in the game's own words wherever it said something.
// A move that worked prints the whole next room, so only its name is shown.
function outcome(d: Decision) {
  if (d.blocked) return { label: "Not sent", text: d.blocked };
  if (d.result === "moved") return { label: "Now in", text: d.after };
  if (d.reply) return { label: "The game said", text: d.reply, game: true };
  return d.result ? { label: "Result", text: d.result } : null;
}

export default function Deciding({
  log,
  error,
  at,
  jump,
}: {
  log: Decisions | null;
  error: string;
  at: number;
  jump: (at: number) => void;
}) {
  const past = (log?.decisions || []).filter((d) => time(d) <= at).reverse();
  if (error) return <p role="status">{error}</p>;
  if (!past.length)
    return <p>No decision had been made by this point in the recording.</p>;
  const now = past[0];
  const options = [...(now.options || [])].sort(
    (a, b) =>
      Number(b.option === now.choice) - Number(a.option === now.choice) ||
      (b.odds ?? 0) - (a.odds ?? 0),
  );
  // The choice comes first, then the likeliest others.
  const likely = options.filter((o, i) => i < 5 || o.odds == null);
  const rest = options.filter((o) => !likely.includes(o));
  const came = outcome(now);
  const claim = now.choice === "finish";
  const last = now.step === log!.decisions?.at(-1)?.step;
  const silence =
    last && log!.needs_help
      ? "Waiting for an answer"
      : !claim
        ? "None. Carried on without help."
        : last && log!.state === "completed"
          ? "Yes, it’s done."
          : "Not yet.";
  return (
    <section className="deciding">
      <small>
        Step {now.step} · {clock(time(now))}
        {now.model && " · " + now.model}
        <br />
        {said(log!.goal)}
      </small>
      <h2 className="voice" key={now.step}>
        {now.choice || "No choice"}
      </h2>
      {came && (
        <>
          <h3>{came.label}</h3>
          {came.game ? (
            <blockquote className="said">{came.text}</blockquote>
          ) : (
            <p className="came">{came.text}</p>
          )}
        </>
      )}
      {now.question && (
        <>
          <h3>{claim ? "Asked if it is done" : "Asked for help"}</h3>
          <p className="came">{now.question}</p>
          <h3>Answer</h3>
          <p className="came">{now.answer || silence}</p>
        </>
      )}
      <h3>Odds</h3>
      <ul className="odds" aria-label="Options and odds">
        {likely.map((o, i) => (
          <li key={i} aria-current={o.option === now.choice || undefined}>
            <span>{o.option}</span>
            <code>{o.odds == null ? "" : percent(o.odds)}</code>
            {o.odds != null && (
              <span className="bar" aria-hidden="true">
                <span style={{ width: o.odds * 100 + "%" }} />
              </span>
            )}
          </li>
        ))}
      </ul>
      {rest.length > 0 && (
        <p className="hint">
          Less likely: {rest.map((o) => o.option).join(", ")}
        </p>
      )}
      {past.length > 1 && (
        <>
          <h3>Earlier</h3>
          {past.slice(1).map((d) => {
            const c = outcome(d);
            return (
              <button
                className="hit"
                key={d.step}
                onClick={() => {
                  document.querySelector(".dock")?.scrollTo(0, 0);
                  jump(time(d));
                }}
              >
                <small>
                  Step {d.step} · {d.room}
                </small>
                <strong>{d.choice || "No choice"}</strong>
                {(c || d.answer) && (
                  <span className="brief">{d.answer || c!.text}</span>
                )}
              </button>
            );
          })}
        </>
      )}
    </section>
  );
}
