import { ApiError } from "../api/client";

export interface Problem {
  message: string;
  /** The request needs an API key, or a different one. */
  needsKey: boolean;
}

/** Turns anything thrown by the API client into a sentence for people. */
export function describeError(error: unknown): Problem {
  if (error instanceof ApiError) {
    switch (error.status) {
      case 401:
        return { message: "This server needs an API key.", needsKey: true };
      case 429:
        return {
          message: error.retryAfter
            ? `Too many requests. Try again in ${error.retryAfter} seconds.`
            : "Too many requests. Try again in a moment.",
          needsKey: false,
        };
    }
    const prefix = error.field ? `${fieldLabel(error.field)}: ` : "";
    return { message: prefix + capitalize(error.message), needsKey: false };
  }
  if (error instanceof TypeError) {
    return {
      message: "Could not reach the API. Is the server running?",
      needsKey: false,
    };
  }
  return { message: "Something went wrong.", needsKey: false };
}

export function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

function fieldLabel(field: string): string {
  const variant = /^variants\[(\d+)\]\.(\w+)$/.exec(field);
  if (variant) return `Variant ${Number(variant[1]) + 1} ${variant[2]}`;
  return capitalize(field.replace("_", " "));
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}
