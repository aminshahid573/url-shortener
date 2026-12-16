import { useState, type SubmitEvent } from "react";
import { ApiError, api } from "../api/client";
import { ErrorMessage } from "../components/ErrorMessage";
import { useResource } from "../hooks/useResource";
import { setApiKey, useApiKey } from "../lib/apiKey";

type Check =
  { kind: "ok"; message: string } | { kind: "error"; error: unknown };

/** Asks for one link to find out whether the saved key is accepted. */
async function checkKey(hasKey: boolean): Promise<Check> {
  try {
    await api.listLinks(undefined);
    return {
      kind: "ok",
      message: hasKey ? "The key works." : "This server does not need a key.",
    };
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      const message = hasKey
        ? "The server rejected this key."
        : "This server needs a key.";
      return {
        kind: "error",
        error: new ApiError(401, { code: "unauthorized", message }),
      };
    }
    return { kind: "error", error };
  }
}

export function SettingsPage() {
  const saved = useApiKey();
  const [draft, setDraft] = useState(saved);
  const [check, setCheck] = useState<Check | null>(null);
  const ready = useResource("settings:readyz", (signal) =>
    api.readiness(signal),
  );

  async function save(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    const key = draft.trim();
    setApiKey(key);
    setCheck(await checkKey(key !== ""));
  }

  return (
    <>
      <title>Settings · url-shortener</title>
      <h1>Settings</h1>

      <section>
        <h2>API key</h2>
        <p>
          Needed when the server runs with authentication on. Create one with{" "}
          <code>keyctl create -name laptop</code>. It is kept in this browser
          only.
        </p>
        <form className="inline" onSubmit={(e) => void save(e)}>
          <input
            type="password"
            aria-label="API key"
            placeholder="usk_…"
            autoComplete="off"
            spellCheck={false}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
            }}
          />
          <button type="submit">Save</button>
          {saved && (
            <button
              type="button"
              className="quiet"
              onClick={() => {
                setApiKey("");
                setDraft("");
                setCheck(null);
              }}
            >
              Forget
            </button>
          )}
        </form>
        {check?.kind === "ok" && <p className="ok">{check.message}</p>}
        {check?.kind === "error" && <ErrorMessage error={check.error} />}
      </section>

      <section>
        <h2>Server</h2>
        {ready.error !== undefined && <ErrorMessage error={ready.error} />}
        {ready.data && (
          <table className="narrow">
            <tbody>
              {Object.entries(ready.data.checks).map(([name, status]) => (
                <tr key={name}>
                  <td>{name}</td>
                  <td className={status === "ok" ? "ok" : "error"}>{status}</td>
                </tr>
              ))}
              {Object.keys(ready.data.checks).length === 0 && (
                <tr>
                  <td className="muted">
                    Running without a database or Redis; data lives in memory.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        )}
        <p>
          The full API is described in{" "}
          <a href="/api/v1/openapi.yaml">openapi.yaml</a>.
        </p>
      </section>
    </>
  );
}
