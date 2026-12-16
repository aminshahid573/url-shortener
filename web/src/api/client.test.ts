import { describe, expect, it } from "vitest";
import { setApiKey } from "../lib/apiKey";
import { json, mockFetch, requestAt } from "../test/fetch";
import { ApiError, api } from "./client";

const link = {
  code: "go",
  short_url: "http://localhost:8080/go",
  url: "https://go.dev",
  created_at: "2026-12-16T06:00:00Z",
};

describe("api client", () => {
  it("sends the saved API key and the idempotency key", async () => {
    setApiKey("usk_secret");
    const fetch = mockFetch(() =>
      json(link, {
        status: 201,
        headers: {
          "RateLimit-Limit": "100",
          "RateLimit-Remaining": "99",
          "RateLimit-Reset": "1",
        },
      }),
    );

    const result = await api.createLink(
      { url: "https://go.dev", alias: "go" },
      "key-1",
    );

    const req = requestAt(fetch, 0);
    expect(req.method).toBe("POST");
    expect(new URL(req.url).pathname).toBe("/api/v1/links");
    expect(req.headers.get("Authorization")).toBe("Bearer usk_secret");
    expect(req.headers.get("Idempotency-Key")).toBe("key-1");
    expect(req.headers.get("Content-Type")).toBe("application/json");
    expect(await req.json()).toEqual({ url: "https://go.dev", alias: "go" });
    expect(result.link).toEqual(link);
    expect(result.rateLimit).toEqual({ limit: 100, remaining: 99, reset: 1 });
  });

  it("sends no Authorization header without a key", async () => {
    const fetch = mockFetch(() => json({ links: [] }));
    await api.listLinks(undefined);
    expect(requestAt(fetch, 0).headers.has("Authorization")).toBe(false);
  });

  it("turns error responses into ApiError", async () => {
    mockFetch(() =>
      json(
        {
          error: {
            code: "validation_failed",
            message: "must use http or https",
            field: "url",
          },
        },
        { status: 422 },
      ),
    );
    const err = await api
      .createLink({ url: "ftp://x" }, "k")
      .catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      status: 422,
      code: "validation_failed",
      field: "url",
    });
  });

  it("reads Retry-After and copes with bodies that are not JSON", async () => {
    mockFetch(
      () =>
        new Response("<html>busy</html>", {
          status: 429,
          headers: { "Retry-After": "7" },
        }),
    );
    const err = await api.listLinks(undefined).catch((e: unknown) => e);
    expect(err).toMatchObject({
      status: 429,
      code: "http_error",
      retryAfter: 7,
    });
  });

  it("escapes codes in paths and builds query strings", async () => {
    const fetch = mockFetch(() => json({ links: [] }));
    await api.listLinks("abc==");
    await api.getStats("a/b", 7).catch(() => undefined);
    expect(requestAt(fetch, 0).url).toContain(
      "/api/v1/links?limit=25&cursor=abc%3D%3D",
    );
    expect(requestAt(fetch, 1).url).toContain(
      "/api/v1/links/a%2Fb/stats?days=7",
    );
  });

  it("returns the readiness body even when a dependency is down", async () => {
    mockFetch(() =>
      json(
        { status: "degraded", checks: { redis: "unavailable" } },
        { status: 503 },
      ),
    );
    await expect(api.readiness()).resolves.toEqual({
      status: "degraded",
      checks: { redis: "unavailable" },
    });
  });
});
