import { describe, expect, it } from "vitest";
import { precisionChipHTML } from "./precision-chip-html";

describe("precisionChipHTML", () => {
  it("keeps an error message with quotes and markup inside the tooltip", () => {
    const error = `column "x" <img src=x onerror="window.chipInjected = true">`;
    const element = document.createElement("div");
    element.innerHTML = precisionChipHTML({
      state: "exact",
      measureLabel: "Impressions",
      error,
    });

    expect(element.querySelector("img")).toBeNull();
    expect(element.querySelector("span")?.getAttribute("title")).toContain(
      error,
    );
  });
});
