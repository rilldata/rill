import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import ChipDragList from "./ChipDragList.svelte";
import type { FieldType } from "./types";

afterEach(cleanup);

const displayMap: Record<string, { label: string; type: FieldType }> = {
  device: { label: "Device", type: "dimension" },
  spend: { label: "Spend", type: "measure" },
  clicks: { label: "Clicks", type: "measure" },
};

describe("ChipDragList", () => {
  it("shows no toggles for a list of fixed fields", () => {
    render(ChipDragList, {
      items: ["device", "spend"],
      displayMap,
      onUpdate: vi.fn(),
    });
    expect(screen.queryByRole("button", { name: /at start/ })).toBeNull();
  });

  it("marks which of the fields viewers pick from show at the start, and toggles them", async () => {
    const onToggleShown = vi.fn();
    render(ChipDragList, {
      items: ["device", "spend", "clicks"],
      displayMap,
      onUpdate: vi.fn(),
      shownAtStart: ["device", "spend"],
      onToggleShown,
    });
    const shown = screen.getByRole("button", { name: "Show Spend at start" });
    const hidden = screen.getByRole("button", { name: "Show Clicks at start" });
    expect(shown).toHaveAttribute("aria-pressed", "true");
    expect(hidden).toHaveAttribute("aria-pressed", "false");

    await fireEvent.click(hidden);
    expect(onToggleShown).toHaveBeenLastCalledWith("clicks");
    await fireEvent.click(shown);
    expect(onToggleShown).toHaveBeenLastCalledWith("spend");
  });

  it("keeps the last field that shows at the start", () => {
    render(ChipDragList, {
      items: ["device", "spend"],
      displayMap,
      onUpdate: vi.fn(),
      shownAtStart: ["device"],
      onToggleShown: vi.fn(),
    });
    expect(
      screen.getByRole("button", { name: "Show Device at start" }),
    ).toBeDisabled();
    expect(
      screen.getByRole("button", { name: "Show Spend at start" }),
    ).toBeEnabled();
  });
});
