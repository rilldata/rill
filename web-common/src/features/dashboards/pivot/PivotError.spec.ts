import { fireEvent, render } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";

const copyToClipboard = vi.hoisted(() => vi.fn());
vi.mock("@rilldata/web-common/lib/actions/copy-to-clipboard", () => ({
  copyToClipboard,
}));

import PivotError from "./PivotError.svelte";
import type { PivotQueryError } from "./types";

describe("PivotError", () => {
  beforeEach(() => copyToClipboard.mockClear());

  it.each<{
    title: string;
    error: PivotQueryError;
    row: string;
    copied: string;
  }>([
    {
      title: "with a status code and trace id",
      error: { statusCode: 500, traceId: "abc", message: "boom" },
      row: "500: boom",
      copied: "500 (Trace ID: abc): boom",
    },
    {
      title: "with a trace id alone",
      error: { statusCode: null, traceId: "abc", message: "boom" },
      row: "boom",
      copied: "(Trace ID: abc): boom",
    },
    {
      title: "without a status code or trace id",
      error: { statusCode: null, message: "boom" },
      row: "boom",
      copied: "boom",
    },
  ])("formats an error $title", async ({ error, row, copied }) => {
    const { container, getByRole } = render(PivotError, {
      errors: [error],
    });

    const rowText = container
      .querySelector(".error")
      ?.textContent?.replace(/\s+/g, " ")
      .trim();
    expect(rowText).toBe(row);

    await fireEvent.click(getByRole("button"));
    expect(copyToClipboard).toHaveBeenCalledWith(copied, expect.any(String));
  });
});
