import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { DailyChart } from "./DailyChart";
import { buildUpdate } from "./EditLink";
import {
  newVariant,
  toVariantInputs,
  VariantsEditor,
  type VariantDraft,
} from "./VariantsEditor";

describe("DailyChart", () => {
  it("draws a bar per day and labels the ends", () => {
    const { container } = render(
      <DailyChart
        days={[
          { date: "2026-12-14", clicks: 0, visitors: 0 },
          { date: "2026-12-15", clicks: 4, visitors: 3 },
          { date: "2026-12-16", clicks: 2, visitors: 2 },
        ]}
      />,
    );
    expect(container.querySelectorAll("rect.clicks")).toHaveLength(3);
    expect(container.querySelectorAll("rect.visitors")).toHaveLength(2);
    expect(screen.getByRole("img")).toHaveAccessibleName(
      "6 clicks over 3 days",
    );
    expect(screen.getByText(/unique visitors/)).toBeInTheDocument();
  });

  it("leaves out the visitors legend when they are not counted", () => {
    render(<DailyChart days={[{ date: "2026-12-16", clicks: 1 }]} />);
    expect(screen.queryByText(/unique visitors/)).not.toBeInTheDocument();
  });
});

function Editor() {
  const [value, setValue] = useState<VariantDraft[]>(() => [
    newVariant("https://a.example"),
    newVariant(),
  ]);
  return <VariantsEditor value={value} onChange={setValue} />;
}

describe("VariantsEditor", () => {
  it("shows each share and keeps between 2 and 10 rows", async () => {
    const user = userEvent.setup();
    render(<Editor />);

    expect(screen.getAllByText("50%")).toHaveLength(2);
    const removeButtons = screen.getAllByRole("button", { name: "Remove" });
    expect(removeButtons[0]).toBeDisabled();

    const weight = screen.getByLabelText("Variant 1 weight");
    await user.clear(weight);
    await user.type(weight, "3");
    expect(screen.getByText("75%")).toBeInTheDocument();

    const add = screen.getByRole("button", { name: "Add destination" });
    for (let i = 0; i < 8; i++) await user.click(add);
    expect(screen.getAllByRole("button", { name: "Remove" })).toHaveLength(10);
    expect(add).toBeDisabled();
  });

  it("omits empty names and defaults bad weights to 1", () => {
    expect(
      toVariantInputs([
        { id: "1", name: " control ", url: " https://a.example ", weight: "3" },
        { id: "2", name: "", url: "https://b.example", weight: "" },
      ]),
    ).toEqual([
      { name: "control", url: "https://a.example", weight: 3 },
      { url: "https://b.example", weight: 1 },
    ]);
  });
});

describe("buildUpdate", () => {
  const link = {
    code: "x",
    short_url: "",
    url: "https://a.example",
    created_at: "2026-01-01T00:00:00Z",
    expires_at: "2027-01-01T00:00:00Z",
  };
  const variants = [
    newVariant("https://a.example"),
    newVariant("https://b.example"),
  ];

  it("sends the URL, and the expiry only when it changed", () => {
    const expires = new Date(link.expires_at);
    const pad = (n: number) => String(n).padStart(2, "0");
    const local = `${expires.getFullYear()}-${pad(expires.getMonth() + 1)}-${pad(expires.getDate())}T${pad(expires.getHours())}:${pad(expires.getMinutes())}`;
    expect(
      buildUpdate(link, {
        split: false,
        url: " https://b.example ",
        variants,
        expires: local,
      }),
    ).toEqual({
      url: "https://b.example",
    });
  });

  it("clears the expiry with null and sends variants instead of a URL", () => {
    expect(
      buildUpdate(link, { split: true, url: "ignored", variants, expires: "" }),
    ).toEqual({
      variants: [
        { url: "https://a.example", weight: 1 },
        { url: "https://b.example", weight: 1 },
      ],
      expires_at: null,
    });
  });
});
