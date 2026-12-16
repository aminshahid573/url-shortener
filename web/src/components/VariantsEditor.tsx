import type { Variant, VariantInput } from "../api/types";
import { percent } from "../lib/format";

export const maxVariants = 10;

/** A variant as typed into the form; weight stays a string while editing. */
export interface VariantDraft {
  id: string;
  name: string;
  url: string;
  weight: string;
}

export function newVariant(url = ""): VariantDraft {
  return { id: crypto.randomUUID(), name: "", url, weight: "1" };
}

export function fromVariant(v: Variant): VariantDraft {
  return {
    id: crypto.randomUUID(),
    name: v.name,
    url: v.url,
    weight: String(v.weight),
  };
}

export function toVariantInputs(drafts: VariantDraft[]): VariantInput[] {
  return drafts.map((d) => {
    const input: VariantInput = {
      url: d.url.trim(),
      weight: Number(d.weight) || 1,
    };
    if (d.name.trim()) input.name = d.name.trim();
    return input;
  });
}

interface Props {
  value: VariantDraft[];
  onChange: (value: VariantDraft[]) => void;
}

export function VariantsEditor({ value, onChange }: Props) {
  const total = value.reduce((sum, v) => sum + (Number(v.weight) || 0), 0);

  function update(id: string, patch: Partial<VariantDraft>) {
    onChange(value.map((v) => (v.id === id ? { ...v, ...patch } : v)));
  }

  return (
    <fieldset className="variants">
      <legend>Destinations</legend>
      <p className="hint">
        Each visitor goes to one of these, in proportion to the weights, and
        keeps getting the same one for the day.
      </p>
      <div className="variant-row head" aria-hidden="true">
        <span>Name</span>
        <span>URL</span>
        <span>Weight</span>
        <span />
        <span />
      </div>
      {value.map((v, i) => (
        <div className="variant-row" key={v.id}>
          <input
            aria-label={`Variant ${i + 1} name`}
            placeholder={String.fromCharCode(97 + i)}
            value={v.name}
            pattern="[a-z0-9][a-z0-9_\-]{0,31}"
            title="Lowercase letters, digits, - and _"
            onChange={(e) => {
              update(v.id, { name: e.target.value });
            }}
          />
          <input
            aria-label={`Variant ${i + 1} URL`}
            type="url"
            required
            placeholder="https://example.com/version-a"
            value={v.url}
            onChange={(e) => {
              update(v.id, { url: e.target.value });
            }}
          />
          <input
            aria-label={`Variant ${i + 1} weight`}
            type="number"
            min={1}
            max={1000}
            required
            value={v.weight}
            onChange={(e) => {
              update(v.id, { weight: e.target.value });
            }}
          />
          <span className="share">
            {percent(Number(v.weight) || 0, total)}%
          </span>
          <button
            type="button"
            className="quiet"
            disabled={value.length <= 2}
            onClick={() => {
              onChange(value.filter((x) => x.id !== v.id));
            }}
          >
            Remove
          </button>
        </div>
      ))}
      <button
        type="button"
        className="quiet"
        disabled={value.length >= maxVariants}
        onClick={() => {
          onChange([...value, newVariant()]);
        }}
      >
        Add destination
      </button>
    </fieldset>
  );
}
