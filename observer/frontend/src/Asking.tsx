import { useState, type KeyboardEvent } from "react";
import type { Question } from "./api";
import { clock } from "./text";

const limit = 400;

// The harness writes a question as labelled sentences. Anything that does not
// fit that shape is shown whole.
function parts(text: string) {
  const label = /(?:^|\s)(In|Exits|Carrying|The game said|Last tried): /;
  const [lead, ...rest] = text.split(label);
  const facts: Record<string, string> = {};
  for (let i = 0; i + 1 < rest.length; i += 2)
    facts[rest[i]] = rest[i + 1].trim().replace(/^"|"$|\.$/g, "");
  return { lead: lead.trim().replace(/\.$/, ""), facts };
}

export default function Asking({
  question: q,
  watch,
  answer,
  agree,
}: {
  question: Question;
  watch?: () => void;
  answer: (text: string) => Promise<void>;
  agree: () => Promise<void>;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [sending, setSending] = useState(false);
  const { lead, facts } = parts(q.Text);
  const { "The game said": said, ...rest } = facts;
  const words = text.trim();
  async function send(say: () => Promise<void>) {
    if (sending) return;
    setSending(true);
    setError("");
    try {
      await say();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSending(false);
    }
  }
  function key(e: KeyboardEvent) {
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    if (words) void send(() => answer(words));
  }
  return (
    <section className="asking" aria-labelledby="asking">
      <div className="plight">
        <div className="who" role="alert">
          <h2 id="asking" className={q.Done ? "voice" : "voice trouble"}>
            {q.Name} {q.Done ? "may be done" : "is stuck"}
          </h2>
          <small>Waiting since {clock(Date.parse(String(q.At)))}</small>
        </div>
        <p>
          {lead
            .replace(/^Stuck t/, "T")
            .replace(/^I think this is done: (.)/, (_, c) => c.toUpperCase())}
          .
        </p>
        {said && <blockquote className="said">{said}</blockquote>}
        <dl>
          {Object.entries(rest).map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd>{v}</dd>
            </div>
          ))}
        </dl>
      </div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void send(() => answer(words));
        }}
      >
        <label htmlFor="answer">
          {q.Done
            ? "If not, what is missing?"
            : `What should ${q.Name} know or do next?`}
        </label>
        <textarea
          id="answer"
          rows={2}
          maxLength={limit}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={key}
          aria-describedby={error ? "answererror" : undefined}
        />
        {error && (
          <p id="answererror" role="alert">
            {error.charAt(0).toUpperCase() + error.slice(1)}.
          </p>
        )}
        <div className="replies">
          {q.Done ? (
            <>
              <button
                type="button"
                className="primary"
                disabled={sending}
                onClick={() => void send(agree)}
              >
                Yes, it’s done
              </button>
              <button className="flat" disabled={sending}>
                Not yet
              </button>
            </>
          ) : (
            <>
              <button className="primary" disabled={!words || sending}>
                {sending ? "Sending" : "Send answer"}
              </button>
              <button
                type="button"
                className="flat"
                disabled={sending}
                onClick={() => void send(() => answer(""))}
              >
                Carry on without help
              </button>
            </>
          )}
          {watch && (
            <button type="button" className="flat" onClick={watch}>
              Watch {q.Name}
            </button>
          )}
          {text.length > limit - 80 && (
            <small>{limit - text.length} characters left</small>
          )}
        </div>
      </form>
    </section>
  );
}
