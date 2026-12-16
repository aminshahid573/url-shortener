import { getApiKey } from "../lib/apiKey";
import type {
  BatchResult,
  CreateLinkInput,
  ErrorDetail,
  Link,
  LinkPage,
  RateLimit,
  Readiness,
  Stats,
  UpdateLinkInput,
} from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field: string | undefined;
  /** Seconds to wait before retrying, from Retry-After. */
  readonly retryAfter: number | undefined;

  constructor(status: number, detail: ErrorDetail, retryAfter?: number) {
    super(detail.message);
    this.name = "ApiError";
    this.status = status;
    this.code = detail.code;
    this.field = detail.field;
    this.retryAfter = retryAfter;
  }
}

interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "DELETE";
  body?: unknown;
  idempotencyKey?: string;
  signal?: AbortSignal | undefined;
}

async function send(
  path: string,
  options: RequestOptions = {},
): Promise<Response> {
  const headers = new Headers({ Accept: "application/json" });
  const key = getApiKey();
  if (key) headers.set("Authorization", `Bearer ${key}`);
  if (options.idempotencyKey)
    headers.set("Idempotency-Key", options.idempotencyKey);

  let body: string | undefined;
  if (options.body !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(options.body);
  }

  const res = await fetch(path, {
    method: options.method ?? "GET",
    headers,
    body: body ?? null,
    signal: options.signal ?? null,
  });
  if (!res.ok) throw await toError(res);
  return res;
}

async function toError(res: Response): Promise<ApiError> {
  const retryAfter = Number(res.headers.get("Retry-After")) || undefined;
  let detail: ErrorDetail = {
    code: "http_error",
    message: `The server answered ${res.status}.`,
  };
  try {
    const body = (await res.json()) as { error?: ErrorDetail };
    if (body.error) detail = body.error;
  } catch {
    // Not JSON, for example an error page from a proxy.
  }
  return new ApiError(res.status, detail, retryAfter);
}

async function json<T>(path: string, options?: RequestOptions): Promise<T> {
  const res = await send(path, options);
  return (await res.json()) as T;
}

function rateLimit(headers: Headers): RateLimit | undefined {
  const limit = headers.get("RateLimit-Limit");
  const remaining = headers.get("RateLimit-Remaining");
  if (limit === null || remaining === null) return undefined;
  return {
    limit: Number(limit),
    remaining: Number(remaining),
    reset: Number(headers.get("RateLimit-Reset") ?? 0),
  };
}

const linkPath = (code: string) => `/api/v1/links/${encodeURIComponent(code)}`;

export const pageSize = 25;

export const api = {
  listLinks(
    cursor: string | undefined,
    signal?: AbortSignal,
  ): Promise<LinkPage> {
    const q = new URLSearchParams({ limit: String(pageSize) });
    if (cursor) q.set("cursor", cursor);
    return json(`/api/v1/links?${q.toString()}`, { signal });
  },

  getLink(code: string, signal?: AbortSignal): Promise<Link> {
    return json(linkPath(code), { signal });
  },

  /**
   * Creates a link. Sending the same idempotency key again returns the
   * first response instead of creating a second link, so a retry after a
   * network error is safe.
   */
  async createLink(
    input: CreateLinkInput,
    idempotencyKey: string,
  ): Promise<{ link: Link; rateLimit: RateLimit | undefined }> {
    const res = await send("/api/v1/links", {
      method: "POST",
      body: input,
      idempotencyKey,
    });
    return {
      link: (await res.json()) as Link,
      rateLimit: rateLimit(res.headers),
    };
  },

  createBatch(
    links: CreateLinkInput[],
    idempotencyKey: string,
  ): Promise<BatchResult> {
    return json("/api/v1/links/batch", {
      method: "POST",
      body: { links },
      idempotencyKey,
    });
  },

  updateLink(code: string, input: UpdateLinkInput): Promise<Link> {
    return json(linkPath(code), { method: "PATCH", body: input });
  },

  async deleteLink(code: string): Promise<void> {
    await send(linkPath(code), { method: "DELETE" });
  },

  getStats(code: string, days: number, signal?: AbortSignal): Promise<Stats> {
    return json(`${linkPath(code)}/stats?days=${days}`, { signal });
  },

  async getQR(
    code: string,
    format: "png" | "svg",
    size: number,
    signal?: AbortSignal,
  ): Promise<Blob> {
    const q = new URLSearchParams({ format, size: String(size) });
    const res = await send(`${linkPath(code)}/qr?${q.toString()}`, { signal });
    return res.blob();
  },

  /** Readiness answers 503 with the same body when a dependency is down. */
  async readiness(signal?: AbortSignal): Promise<Readiness> {
    const res = await fetch("/readyz", { signal: signal ?? null });
    if (res.status !== 200 && res.status !== 503) throw await toError(res);
    return (await res.json()) as Readiness;
  },
};
