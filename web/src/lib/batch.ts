import type { CreateLinkInput } from "../api/types";

export const maxBatchSize = 100;

export interface ParsedBatch {
  items: CreateLinkInput[];
  /** Line number of each item, for showing results next to the input. */
  lines: number[];
  errors: string[];
}

/**
 * Reads one link per line: a URL, optionally followed by an alias. Blank
 * lines and lines starting with # are skipped.
 */
export function parseBatch(text: string): ParsedBatch {
  const result: ParsedBatch = { items: [], lines: [], errors: [] };
  text.split("\n").forEach((raw, i) => {
    const line = raw.trim();
    if (!line || line.startsWith("#")) return;
    const parts = line.split(/\s+/);
    const [url, alias] = parts;
    if (!url || parts.length > 2) {
      result.errors.push(
        `Line ${i + 1}: expected a URL and an optional alias.`,
      );
      return;
    }
    result.items.push(alias ? { url, alias } : { url });
    result.lines.push(i + 1);
  });
  if (result.items.length > maxBatchSize) {
    result.errors.push(
      `At most ${maxBatchSize} links at a time; this has ${result.items.length}.`,
    );
  }
  return result;
}
