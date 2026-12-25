import { useRef, useState, type FormEvent } from "react";
import { ArrowRight } from "lucide-react";
import { api, type Library } from "./api";
import { Brand, errorText, type Runner } from "./App";

// What Observer shows until it is watching a game.
export default function Connect({
  lib,
  first,
  busy,
  run,
  signedIn,
  sample,
}: {
  lib: Library;
  first: boolean;
  busy: boolean;
  run: Runner;
  signedIn: () => void;
  sample: () => void;
}) {
  const last = lib.Profiles?.[0];
  const [address, setAddress] = useState(last?.Origin || "");
  const [remember, setRemember] = useState(last?.Remember ?? true);
  const [record, setRecord] = useState(last?.Record ?? true);
  const [tested, setTested] = useState("");
  const token = useRef<HTMLInputElement>(null);
  const profile = lib.Profiles?.find((p) => p.Origin === address);
  function signIn(e: FormEvent) {
    e.preventDefault();
    void run("Connecting", async () => {
      await api
        .Connect(address, token.current?.value || "", remember, record)
        .finally(() => {
          if (token.current) token.current.value = "";
        });
      signedIn();
    });
  }
  return (
    <main className="connect">
      {first && <Brand />}
      <h1>
        {lib.Status.Origin ? errorText(lib.Status.State) : "Connect to a game"}
      </h1>
      <form onSubmit={signIn}>
        {lib.Profiles?.length ? (
          <label>
            Saved server
            <select
              value={profile?.Origin || ""}
              onChange={(e) => {
                const addr = e.target.value;
                setAddress(addr);
                const saved = lib.Profiles?.find((p) => p.Origin === addr);
                setRemember(saved?.Remember ?? true);
                setRecord(saved?.Record ?? true);
                setTested("");
                if (token.current) token.current.value = "";
              }}
            >
              <option value="">New address</option>
              {lib.Profiles.map((p) => (
                <option key={p.Origin}>{p.Origin}</option>
              ))}
            </select>
          </label>
        ) : null}
        <label>
          Server address
          <input
            required
            type="url"
            value={address}
            placeholder="https://game.example.org"
            spellCheck="false"
            autoComplete="off"
            onChange={(e) => {
              setAddress(e.target.value);
              setTested("");
              if (token.current) token.current.value = "";
            }}
          />
        </label>
        <button
          type="button"
          className="text"
          disabled={!address || busy}
          onClick={() =>
            run("Checking server", async () => {
              const h = await api.Check(address);
              setTested("Observer v" + h.Version + " · " + h.Build);
            })
          }
        >
          Check compatibility
        </button>
        {tested && <small role="status">{tested}</small>}
        <label>
          Observer token
          <input
            type="password"
            key={lib.Status.Origin}
            ref={token}
            required={!profile?.Remember}
            placeholder={
              profile?.Remember ? "Saved in keyring" : "Issued by the operator"
            }
            autoComplete="off"
            maxLength={64}
          />
        </label>
        <label className="choice">
          <input
            type="checkbox"
            checked={remember}
            onChange={(e) => setRemember(e.target.checked)}
          />
          Stay signed in on this computer
        </label>
        <label className="choice">
          <input
            type="checkbox"
            checked={record}
            onChange={(e) => setRecord(e.target.checked)}
          />
          Keep runs on this computer
        </label>
        <button className="primary full" disabled={busy}>
          Connect <ArrowRight />
        </button>
        <p className="hint">
          Use the game’s HTTP address and a separate observer token. Keep your
          player password private.
        </p>
      </form>
      <p className="sample">
        No game yet?{" "}
        <button className="text" disabled={busy} onClick={sample}>
          Watch a sample
        </button>
      </p>
    </main>
  );
}
