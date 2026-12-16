import { useState, type SubmitEvent } from "react";
import { api } from "../api/client";
import type { BatchResult } from "../api/types";
import { CopyButton } from "../components/CopyButton";
import { ErrorMessage } from "../components/ErrorMessage";
import { useIdempotencyKey } from "../hooks/useIdempotencyKey";
import { maxBatchSize, parseBatch } from "../lib/batch";

const example = `https://go.dev
https://kubernetes.io/docs k8s-docs
# lines starting with # are skipped`;

export function BatchPage() {
  const [text, setText] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [result, setResult] = useState<{
    lines: number[];
    urls: string[];
    batch: BatchResult;
  } | null>(null);
  const idempotency = useIdempotencyKey();
  const parsed = parseBatch(text);

  async function submit(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (parsed.errors.length || parsed.items.length === 0) return;
    setPending(true);
    setError(null);
    try {
      const batch = await api.createBatch(parsed.items, idempotency.get());
      idempotency.reset();
      setResult({
        lines: parsed.lines,
        urls: parsed.items.map((i) => i.url ?? ""),
        batch,
      });
    } catch (err) {
      setError(err);
    } finally {
      setPending(false);
    }
  }

  return (
    <>
      <title>Batch · url-shortener</title>
      <h1>Shorten many links</h1>
      <p>
        One URL per line, up to {maxBatchSize}. Add an alias after a space if
        you want one. Each line succeeds or fails on its own.
      </p>
      <form onSubmit={(e) => void submit(e)}>
        <textarea
          aria-label="Links, one per line"
          rows={10}
          placeholder={example}
          value={text}
          spellCheck={false}
          onChange={(e) => {
            setText(e.target.value);
            idempotency.reset();
          }}
        />
        {parsed.errors.map((message) => (
          <p className="error" key={message}>
            {message}
          </p>
        ))}
        <div className="actions">
          <button
            type="submit"
            disabled={
              pending || parsed.items.length === 0 || parsed.errors.length > 0
            }
          >
            {pending
              ? "Creating…"
              : `Create ${parsed.items.length || ""} link${parsed.items.length === 1 ? "" : "s"}`}
          </button>
        </div>
        {error !== null && <ErrorMessage error={error} />}
      </form>

      {result && (
        <section aria-live="polite">
          <h2>
            {result.batch.created} created, {result.batch.failed} failed
          </h2>
          <table className="batch">
            <thead>
              <tr>
                <th className="num">Line</th>
                <th>URL</th>
                <th>Result</th>
              </tr>
            </thead>
            <tbody>
              {result.batch.results.map((item) => (
                <tr key={item.index}>
                  <td className="num muted">{result.lines[item.index]}</td>
                  <td className="truncate">{result.urls[item.index]}</td>
                  <td>
                    {item.link ? (
                      <>
                        <a href={item.link.short_url}>{item.link.short_url}</a>{" "}
                        <CopyButton text={item.link.short_url} />
                      </>
                    ) : (
                      <span className="error">
                        {item.error?.message ?? `failed with ${item.status}`}
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </>
  );
}
