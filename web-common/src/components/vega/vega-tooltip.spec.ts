import type { View } from "svelte-vega";
import { afterEach, describe, expect, it } from "vitest";
import { VegaLiteTooltipHandler } from "./vega-tooltip";

describe("VegaLiteTooltipHandler", () => {
  const handler = new VegaLiteTooltipHandler((value) => `Publisher: ${value}`);

  afterEach(() => handler.destroy());

  it("shows the formatted value as text, not markup", () => {
    const value = `<img src="x" onerror="window.tooltipInjected = true">`;
    handler.handleTooltip(
      {} as View,
      new MouseEvent("mousemove", { clientX: 10, clientY: 10 }),
      {},
      value,
    );

    const tooltip = document.getElementById("rill-vg-tooltip")!;
    expect(tooltip.querySelector("img")).toBeNull();
    expect(tooltip.textContent).toBe(`Publisher: ${value}`);
  });
});
