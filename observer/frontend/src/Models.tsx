import { useEffect, useState } from "react";
import { api, type Model } from "./api";

const answered = (ms: number) => (Math.max(ms, 100) / 1000).toFixed(1);

function state(m: Model) {
  if (!m.has_key) return `Needs a key: ${m.key_name}`;
  if (m.problem) return m.problem;
  return m.works ? `Answered in ${answered(m.latency_ms)} seconds` : "";
}

// Which model plays the characters the owner sends out. It shows nothing when
// no harness offers a choice.
export default function Models({ report }: { report: (e: unknown) => void }) {
  const [models, setModels] = useState<Model[]>([]);
  const [checking, setChecking] = useState("");
  useEffect(() => {
    let here = true;
    api.Models("").then(
      (all) => here && setModels(all || []),
      (e) => here && report(e),
    );
    return () => {
      here = false;
    };
  }, [report]);
  if (!models.length) return null;
  const check = async (id: string) => {
    setChecking(id);
    try {
      const all = (await api.Models(id)) || [];
      const now = all.find((m) => m.id === id);
      // Only this model was asked, so keep what is known about the others.
      if (now)
        setModels((before) =>
          before.map((m) => (m.id === id ? { ...now, Chosen: m.Chosen } : m)),
        );
    } catch (e) {
      report(e);
    } finally {
      setChecking("");
    }
  };
  const choose = async (id: string) => {
    const pick = (id?: string) =>
      setModels((all) => all.map((m) => ({ ...m, Chosen: m.id === id })));
    const before = models.find((m) => m.Chosen)?.id;
    pick(id);
    try {
      await api.UseModel(id);
    } catch (e) {
      pick(before);
      report(e);
    }
  };
  return (
    <>
      <h2 id="models">Who makes the choices</h2>
      <p>
        This model plays the characters you send out, from the next time you
        press Start. Check asks it one small question.
      </p>
      <div className="models" role="radiogroup" aria-labelledby="models">
        {models.map((m) => (
          <div className="model" key={m.id}>
            <label>
              <input
                type="radio"
                name="model"
                checked={m.Chosen}
                disabled={!m.has_key && !m.Chosen}
                onChange={() => void choose(m.id)}
              />
              {m.name}
            </label>
            <span role="status" className={m.problem ? "problem" : ""}>
              {checking === m.id ? "Checking" : state(m)}
            </span>
            <button
              aria-label={"Check " + m.name}
              disabled={!m.has_key || !!checking}
              onClick={() => void check(m.id)}
            >
              Check
            </button>
          </div>
        ))}
      </div>
    </>
  );
}
