import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { parseBatch } from "./batch";
import { describeError } from "./errors";
import { fromLocalInput, percent, timeAgo, toLocalInput } from "./format";
import { linkStatus } from "./status";

describe("parseBatch", () => {
  it("reads URLs with optional aliases and skips blanks and comments", () => {
    const parsed = parseBatch(
      "https://a.example\n\n# note\n  https://b.example  bee \n",
    );
    expect(parsed.items).toEqual([
      { url: "https://a.example" },
      { url: "https://b.example", alias: "bee" },
    ]);
    expect(parsed.lines).toEqual([1, 4]);
    expect(parsed.errors).toEqual([]);
  });

  it("reports lines with too many parts and batches that are too big", () => {
    expect(parseBatch("https://a.example x y").errors).toEqual([
      "Line 1: expected a URL and an optional alias.",
    ]);
    const big = Array.from(
      { length: 101 },
      (_, i) => `https://example.com/${i}`,
    ).join("\n");
    expect(parseBatch(big).errors[0]).toMatch(/At most 100/);
  });
});

describe("describeError", () => {
  it("explains common failures", () => {
    expect(
      describeError(new ApiError(401, { code: "unauthorized", message: "x" })),
    ).toEqual({
      message: "This server needs an API key.",
      needsKey: true,
    });
    expect(
      describeError(
        new ApiError(429, { code: "rate_limited", message: "x" }, 12),
      ).message,
    ).toBe("Too many requests. Try again in 12 seconds.");
    expect(describeError(new TypeError("Failed to fetch")).message).toMatch(
      /Could not reach the API/,
    );
  });

  it("names the field that failed validation", () => {
    const err = new ApiError(422, {
      code: "validation_failed",
      message: "is not a valid URL",
      field: "variants[1].url",
    });
    expect(describeError(err).message).toBe(
      "Variant 2 url: Is not a valid URL",
    );
    const alias = new ApiError(409, {
      code: "alias_taken",
      message: "alias already in use",
      field: "alias",
    });
    expect(describeError(alias).message).toBe("Alias: Alias already in use");
  });
});

describe("format", () => {
  it("describes how long ago something happened", () => {
    const now = Date.parse("2026-12-16T12:00:00Z");
    expect(timeAgo("2026-12-16T11:59:30Z", now)).toBe("just now");
    expect(timeAgo("2026-12-16T11:15:00Z", now)).toBe("45 min ago");
    expect(timeAgo("2026-12-16T07:00:00Z", now)).toBe("5 h ago");
    expect(timeAgo("2026-12-15T10:00:00Z", now)).toBe("yesterday");
    expect(timeAgo("2026-12-10T10:00:00Z", now)).toBe("6 days ago");
  });

  it("round-trips datetime-local values", () => {
    const iso = "2027-03-01T09:30:00.000Z";
    expect(fromLocalInput(toLocalInput(iso))).toBe(iso);
  });

  it("computes percentages without dividing by zero", () => {
    expect(percent(1, 3)).toBe(33);
    expect(percent(5, 0)).toBe(0);
  });
});

describe("linkStatus", () => {
  const base = {
    code: "x",
    short_url: "",
    url: "",
    created_at: "2026-01-01T00:00:00Z",
  };
  const now = Date.parse("2026-06-01T00:00:00Z");

  it("puts disabled before expired", () => {
    expect(linkStatus(base, now)).toBe("active");
    expect(
      linkStatus({ ...base, expires_at: "2026-05-01T00:00:00Z" }, now),
    ).toBe("expired");
    expect(
      linkStatus({ ...base, expires_at: "2026-07-01T00:00:00Z" }, now),
    ).toBe("active");
    expect(
      linkStatus(
        {
          ...base,
          expires_at: "2026-05-01T00:00:00Z",
          disabled_at: "2026-04-01T00:00:00Z",
        },
        now,
      ),
    ).toBe("disabled");
  });
});
