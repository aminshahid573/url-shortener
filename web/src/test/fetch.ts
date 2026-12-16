import { vi } from "vitest";

type Handler = (request: Request) => Response | Promise<Response>;

function toRequest(input: RequestInfo | URL, init?: RequestInit): Request {
  if (input instanceof Request) return new Request(input, init);
  const url =
    input instanceof URL ? input : new URL(input, window.location.origin);
  return new Request(url, init);
}

/**
 * Replaces fetch with a handler that receives real Request objects, and
 * returns the mock so tests can inspect the calls.
 */
export function mockFetch(handler: Handler) {
  const mock = vi.fn((input: RequestInfo | URL, init?: RequestInit) =>
    Promise.resolve(handler(toRequest(input, init))),
  );
  vi.stubGlobal("fetch", mock);
  return mock;
}

export function requestAt(
  mock: ReturnType<typeof mockFetch>,
  index: number,
): Request {
  const call = mock.mock.calls[index];
  if (!call)
    throw new Error(`fetch was called ${mock.mock.calls.length} times`);
  return toRequest(call[0], call[1]);
}

export function json(
  body: unknown,
  init: { status?: number; headers?: Record<string, string> } = {},
): Response {
  return new Response(JSON.stringify(body), {
    status: init.status ?? 200,
    headers: { "Content-Type": "application/json", ...init.headers },
  });
}
