import type { V1CanvasTab } from "@rilldata/web-common/runtime-client";
import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { tick } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import CanvasTabGroupView from "./CanvasTabGroupView.svelte";
import type { CanvasEntity } from "./stores/canvas-entity";
import { TabGroup } from "./stores/tab-group";

// TabGroup only stores the entity reference.
const canvas = null as unknown as CanvasEntity;

// A tab with one full-width item per row, at the given row heights.
function tab(name: string, rowHeights: number[]): V1CanvasTab {
  return {
    name,
    displayName: name,
    rows: rowHeights.map((height, row) => ({
      height,
      heightUnit: "px",
      items: [
        { component: `${name}-${row}`, definedInCanvas: true, width: 12 },
      ],
    })),
  };
}

const TABS = [
  tab("overview", [320]),
  tab("detail", [320, 300]),
  tab("notes", [40]),
];

function renderGroup(equalHeight: boolean) {
  const group = new TabGroup(canvas, "breakdowns");
  group.updateFromSpec("breakdowns", TABS, 0, equalHeight);
  const { container } = render(CanvasTabGroupView, {
    group,
    maxWidth: 1200,
    // No component instances: the active tab's items render their "missing" state.
    components: new Map(),
  });
  return { group, container };
}

// The row heights of each hidden stand-in, in tab order.
function placeholderRowHeights(container: HTMLElement) {
  return [
    ...container.querySelectorAll<HTMLElement>(".tab-panel.placeholder"),
  ].map((placeholder) =>
    [...placeholder.querySelectorAll<HTMLElement>("section.canvas-row")].map(
      (row) => row.style.getPropertyValue("--row-height"),
    ),
  );
}

// jsdom has no layout: report the size that `size` gives for whichever tab is on screen.
function reportPanelSize(size: () => { width: number; height: number }) {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private callback: ResizeObserverCallback) {}
      observe() {
        const contentRect = size();
        this.callback(
          [{ contentRect } as ResizeObserverEntry],
          this as unknown as ResizeObserver,
        );
      }
      disconnect() {}
    },
  );
}

function firstPlaceholderMinHeight(container: HTMLElement) {
  return container.querySelector<HTMLElement>(".tab-panel.placeholder")?.style
    .minHeight;
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("tab group with equal_height", () => {
  it("adds a hidden stand-in with the rows of every inactive tab", async () => {
    const { container } = renderGroup(true);

    expect(placeholderRowHeights(container)).toEqual([
      ["320px", "300px"],
      ["40px"],
    ]);
    for (const placeholder of container.querySelectorAll(".placeholder")) {
      expect(placeholder).toHaveAttribute("aria-hidden", "true");
      // Stand-ins hold the rows' wrappers only, so their widgets never mount or query.
      expect(
        placeholder.querySelector("section.canvas-row > div > *"),
      ).toBeNull();
    }

    // The stand-ins follow the active tab.
    await fireEvent.click(screen.getByRole("tab", { name: "detail" }));
    expect(placeholderRowHeights(container)).toEqual([["320px"], ["40px"]]);
  });

  it("renders only the active tab when the setting is off", async () => {
    const { group, container } = renderGroup(false);
    expect(container.querySelectorAll("section.canvas-row")).toHaveLength(2);
    expect(placeholderRowHeights(container)).toEqual([]);

    // The setting follows the spec.
    group.updateFromSpec("breakdowns", TABS, 0, true);
    await tick();
    expect(placeholderRowHeights(container)).toHaveLength(2);

    group.updateFromSpec("breakdowns", TABS, 0);
    await tick();
    expect(placeholderRowHeights(container)).toEqual([]);
  });

  it("drops the measured height of a tab whose rows changed", async () => {
    reportPanelSize(() => ({ width: 1000, height: 500 }));
    const { group, container } = renderGroup(true);

    await fireEvent.click(screen.getByRole("tab", { name: "detail" }));
    expect(firstPlaceholderMinHeight(container)).toBe("500px");

    // The overview tab loses its chart while another tab is open.
    group.updateFromSpec(
      "breakdowns",
      [tab("overview", [40]), ...TABS.slice(1)],
      0,
      true,
    );
    await tick();
    expect(placeholderRowHeights(container)[0]).toEqual(["40px"]);
    expect(firstPlaceholderMinHeight(container)).toBe("0px");
  });

  it("keeps the measured heights when a scrollbar narrows the canvas", async () => {
    let width = 1000;
    reportPanelSize(() => ({ width, height: 500 }));
    const { container } = renderGroup(true);

    // Opening the detail tab adds a scrollbar to the canvas.
    width = 985;
    await fireEvent.click(screen.getByRole("tab", { name: "detail" }));
    expect(firstPlaceholderMinHeight(container)).toBe("500px");
  });

  it("keeps the measured height of a tab whose rows changed while it was open", async () => {
    reportPanelSize(() => ({ width: 1000, height: 500 }));
    const { group, container } = renderGroup(true);

    // The overview tab is edited while it is open.
    group.updateFromSpec(
      "breakdowns",
      [tab("overview", [280]), ...TABS.slice(1)],
      0,
      true,
    );
    await tick();

    await fireEvent.click(screen.getByRole("tab", { name: "detail" }));
    expect(firstPlaceholderMinHeight(container)).toBe("500px");
  });
});
