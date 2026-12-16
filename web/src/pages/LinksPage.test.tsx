import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { describe, expect, it } from "vitest";
import { routes } from "../routes";
import { json, mockFetch, requestAt } from "../test/fetch";

function renderAt(path: string) {
  return render(
    <RouterProvider
      router={createMemoryRouter(routes, { initialEntries: [path] })}
    />,
  );
}

const existing = {
  code: "golang",
  short_url: "http://localhost:8080/golang",
  url: "https://go.dev",
  created_at: "2026-12-16T06:00:00Z",
};

describe("links page", () => {
  it("lists links and creates a new one", async () => {
    const user = userEvent.setup();
    const created = {
      ...existing,
      code: "docs",
      short_url: "http://localhost:8080/docs",
      url: "https://go.dev/doc",
    };
    let links = [existing];
    const fetch = mockFetch((req) => {
      const path = new URL(req.url).pathname;
      if (path === "/readyz") return json({ status: "ok", checks: {} });
      if (req.method === "POST") {
        links = [created, ...links];
        return json(created, { status: 201 });
      }
      return json({ links });
    });

    renderAt("/");
    expect(await screen.findByRole("link", { name: "golang" })).toHaveAttribute(
      "href",
      "/links/golang",
    );

    await user.type(
      screen.getByLabelText("URL to shorten"),
      "https://go.dev/doc",
    );
    await user.click(screen.getByRole("button", { name: "Shorten" }));

    expect(
      await screen.findByRole("link", { name: "http://localhost:8080/docs" }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("link", { name: "docs" }),
    ).toBeInTheDocument();

    const post = fetch.mock.calls.findIndex(
      ([, init]) => init?.method === "POST",
    );
    const req = requestAt(fetch, post);
    expect(await req.json()).toEqual({ url: "https://go.dev/doc" });
    expect(req.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("points to Settings when the server wants an API key", async () => {
    mockFetch((req) =>
      new URL(req.url).pathname === "/readyz"
        ? json({ status: "ok", checks: {} })
        : json(
            { error: { code: "unauthorized", message: "missing API key" } },
            { status: 401 },
          ),
    );

    renderAt("/");
    expect(
      await screen.findByText(/This server needs an API key/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Add one in Settings" }),
    ).toHaveAttribute("href", "/settings");
  });

  it("shows a not found message for unknown links", async () => {
    mockFetch((req) =>
      new URL(req.url).pathname === "/readyz"
        ? json({ status: "ok", checks: {} })
        : json(
            { error: { code: "not_found", message: "link not found" } },
            { status: 404 },
          ),
    );

    renderAt("/links/nope");
    expect(
      await screen.findByRole("heading", { name: "Link not found" }),
    ).toBeInTheDocument();
  });
});
