import { useState, type SubmitEvent } from "react";
import { api } from "../api/client";
import type { Link, UpdateLinkInput } from "../api/types";
import { fromLocalInput, toLocalInput } from "../lib/format";
import { ErrorMessage } from "./ErrorMessage";
import {
  fromVariant,
  newVariant,
  toVariantInputs,
  VariantsEditor,
  type VariantDraft,
} from "./VariantsEditor";

/** Builds the smallest PATCH body for the form's values. */
export function buildUpdate(
  link: Link,
  form: {
    split: boolean;
    url: string;
    variants: VariantDraft[];
    expires: string;
  },
): UpdateLinkInput {
  // url and variants cannot be sent together. Sending url also turns a
  // split link back into an ordinary one.
  const update: UpdateLinkInput = form.split
    ? { variants: toVariantInputs(form.variants) }
    : { url: form.url.trim() };

  const before = link.expires_at ? toLocalInput(link.expires_at) : "";
  if (form.expires !== before) {
    update.expires_at = form.expires ? fromLocalInput(form.expires) : null;
  }
  return update;
}

export function EditLink({
  link,
  onSaved,
}: {
  link: Link;
  onSaved: () => void;
}) {
  const [split, setSplit] = useState(Boolean(link.variants?.length));
  const [url, setUrl] = useState(link.url);
  const [variants, setVariants] = useState<VariantDraft[]>(() =>
    link.variants?.length
      ? link.variants.map(fromVariant)
      : [newVariant(link.url), newVariant()],
  );
  const [expires, setExpires] = useState(
    link.expires_at ? toLocalInput(link.expires_at) : "",
  );
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);

  async function submit(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    setPending(true);
    setError(null);
    try {
      await api.updateLink(
        link.code,
        buildUpdate(link, { split, url, variants, expires }),
      );
      onSaved();
    } catch (err) {
      setError(err);
    } finally {
      setPending(false);
    }
  }

  return (
    <form className="edit" onSubmit={(e) => void submit(e)}>
      <label className="check">
        <input
          type="checkbox"
          checked={split}
          onChange={(e) => {
            setSplit(e.target.checked);
          }}
        />
        Split traffic between several URLs
      </label>
      {split ? (
        <VariantsEditor value={variants} onChange={setVariants} />
      ) : (
        <label>
          Destination
          <input
            type="url"
            required
            value={url}
            onChange={(e) => {
              setUrl(e.target.value);
            }}
          />
        </label>
      )}
      <label>
        Expires
        <span className="inline">
          <input
            type="datetime-local"
            value={expires}
            onChange={(e) => {
              setExpires(e.target.value);
            }}
          />
          {expires && (
            <button
              type="button"
              className="quiet"
              onClick={() => {
                setExpires("");
              }}
            >
              Never expire
            </button>
          )}
        </span>
      </label>
      <div className="actions">
        <button type="submit" disabled={pending}>
          {pending ? "Saving…" : "Save"}
        </button>
      </div>
      {error !== null && <ErrorMessage error={error} />}
    </form>
  );
}
