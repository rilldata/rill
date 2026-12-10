import { describe, expect, it, vi } from "vitest";
import { buildTooltipHTML } from "./map-utils";

// mapbox-gl needs WebGL and browser APIs jsdom does not have; the tooltip does not use it.
vi.mock("mapbox-gl", () => ({ default: {} }));

describe("buildTooltipHTML", () => {
  it("shows dimension values and measure names as text, not markup", () => {
    const html = buildTooltipHTML(
      `<img src=x onerror="window.mapInjected = true">`,
      [{ label: `Sales & "Revenue" <b>`, value: "3" }],
    );
    const element = document.createElement("div");
    element.innerHTML = html!;

    expect(element.querySelector("img, b")).toBeNull();
    expect(element.querySelector("h2")?.textContent).toBe(
      `<img src=x onerror="window.mapInjected = true">`,
    );
    expect(element.querySelector("td.key")?.textContent).toBe(
      `Sales & "Revenue" <b>`,
    );
    expect(element.querySelector("td.value")?.textContent).toBe("3");
  });
});
