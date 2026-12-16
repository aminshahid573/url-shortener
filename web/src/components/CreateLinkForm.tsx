import { useState, type SubmitEvent } from "react";
import { Link as RouterLink } from "react-router";
import { api } from "../api/client";
import type { CreateLinkInput, Link, RateLimit } from "../api/types";
import { useIdempotencyKey } from "../hooks/useIdempotencyKey";
import { fromLocalInput } from "../lib/format";
import { CopyButton } from "./CopyButton";
import { ErrorMessage } from "./ErrorMessage";
import {
  newVariant,
  toVariantInputs,
  VariantsEditor,
  type VariantDraft,
} from "./VariantsEditor";

interface Created {
  link: Link;
  rateLimit: RateLimit | undefined;
}

export function CreateLinkForm({
  onCreated,
}: {
  onCreated: (link: Link) => void;
}) {
  const [url, setUrl] = useState("");
  const [alias, setAlias] = useState("");
  const [expires, setExpires] = useState("");
  const [split, setSplit] = useState(false);
  const [variants, setVariants] = useState<VariantDraft[]>(() => [
    newVariant(),
    newVariant(),
  ]);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [created, setCreated] = useState<Created | null>(null);
  const idempotency = useIdempotencyKey();

  // Any change makes it a different request, which needs its own key.
  function changed<T>(set: (value: T) => void) {
    return (value: T) => {
      set(value);
      idempotency.reset();
    };
  }

  async function submit(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    const input: CreateLinkInput = split
      ? { variants: toVariantInputs(variants) }
      : { url: url.trim() };
    if (alias.trim()) input.alias = alias.trim();
    if (expires) input.expires_at = fromLocalInput(expires);

    setPending(true);
    setError(null);
    try {
      const result = await api.createLink(input, idempotency.get());
      idempotency.reset();
      setCreated(result);
      setUrl("");
      setAlias("");
      setExpires("");
      setVariants([newVariant(), newVariant()]);
      onCreated(result.link);
    } catch (err) {
      setError(err);
    } finally {
      setPending(false);
    }
  }

  return (
    <form className="create" onSubmit={(e) => void submit(e)}>
      {split ? (
        <VariantsEditor value={variants} onChange={changed(setVariants)} />
      ) : (
        <input
          type="url"
          required
          aria-label="URL to shorten"
          placeholder="https://example.com/a/very/long/address"
          value={url}
          onChange={(e) => {
            changed(setUrl)(e.target.value);
          }}
        />
      )}

      <details>
        <summary>Options</summary>
        <div className="options">
          <label>
            Alias
            <input
              placeholder="optional, e.g. launch"
              pattern="[A-Za-z0-9_\-]{3,32}"
              title="3 to 32 letters, digits, - or _"
              value={alias}
              onChange={(e) => {
                changed(setAlias)(e.target.value);
              }}
            />
          </label>
          <label>
            Expires
            <input
              type="datetime-local"
              value={expires}
              onChange={(e) => {
                changed(setExpires)(e.target.value);
              }}
            />
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={split}
              onChange={(e) => {
                changed(setSplit)(e.target.checked);
              }}
            />
            Split traffic between several URLs (A/B test)
          </label>
        </div>
      </details>

      <div className="actions">
        <button type="submit" disabled={pending}>
          {pending ? "Shortening…" : "Shorten"}
        </button>
      </div>

      {error !== null && <ErrorMessage error={error} />}
      <div aria-live="polite">
        {created && (
          <p className="created">
            <a href={created.link.short_url}>{created.link.short_url}</a>{" "}
            <CopyButton text={created.link.short_url} />{" "}
            <RouterLink to={`/links/${created.link.code}`}>Details</RouterLink>
            {created.rateLimit && (
              <span className="muted">
                {" "}
                · {created.rateLimit.remaining} of {created.rateLimit.limit}{" "}
                creates left
              </span>
            )}
          </p>
        )}
      </div>
    </form>
  );
}
