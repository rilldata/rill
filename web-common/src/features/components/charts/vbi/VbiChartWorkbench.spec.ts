import { fireEvent, render, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { VbiMountedSurface } from "./types";

const mockRelease = vi.fn();
const mockUpdate = vi.fn();
const mockMountSurface = vi.fn();

vi.mock("./render", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./render")>();
  return {
    ...actual,
    mountVbiSurface: async (
      ...args: Parameters<typeof actual.mountVbiSurface>
    ) => {
      mockMountSurface(...args);
      const surface: VbiMountedSurface = {
        kind: args[1].kind,
        update: mockUpdate,
        resize: vi.fn(),
        exportPng: vi.fn().mockResolvedValue(undefined),
        release: mockRelease,
      };
      return surface;
    },
  };
});

import VbiChartWorkbench from "./VbiChartWorkbench.svelte";

const SAMPLE_ROWS = [
  {
    month: "2026-01",
    region: "North America",
    revenue: 125000,
    clicks: 4100,
  },
  {
    month: "2026-01",
    region: "Europe",
    revenue: 91000,
    clicks: 3050,
  },
  {
    month: "2026-02",
    region: "North America",
    revenue: 142000,
    clicks: 4650,
  },
  {
    month: "2026-02",
    region: "Europe",
    revenue: 98000,
    clicks: 3400,
  },
];

describe("VbiChartWorkbench.svelte", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("switches between Chart, PivotTable, and Table with Yjs Undo/Redo and live DuckDB SQL", async () => {
    const onDslChange = vi.fn();
    const { getByTestId, findByTestId, unmount } = render(VbiChartWorkbench, {
      props: {
        rows: SAMPLE_ROWS,
        tableName: "ad_bids_metrics",
        title: "Ad Auction Explorer",
        onDslChange,
      },
    });

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    // Switch to PivotTable mode -> releases chart surface and mounts pivotTable surface
    await fireEvent.click(getByTestId("vbi-mode-pivot"));

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenLastCalledWith(
        expect.any(HTMLElement),
        expect.objectContaining({ kind: "pivotTable" }),
      );
    });
    expect(mockRelease).toHaveBeenCalledTimes(1);

    // Undo restores previous chart type via Yjs UndoManager
    const undoBtn = getByTestId("vbi-undo-button") as HTMLButtonElement;
    expect(undoBtn.disabled).toBe(false);
    await fireEvent.click(undoBtn);

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenLastCalledWith(
        expect.any(HTMLElement),
        expect.objectContaining({ kind: "chart" }),
      );
    });

    // Open DuckDB SQL / DSL inspector drawer
    await fireEvent.click(getByTestId("vbi-inspector-toggle"));
    const sqlEl = await findByTestId("vbi-duckdb-sql");
    expect(sqlEl.textContent).toContain("ad_bids_metrics");
    expect(sqlEl.textContent?.toLowerCase()).toContain("select");

    // Apply quick filter and verify DuckDB SQL updates with WHERE clause
    const filterSelect = getByTestId("vbi-filter-select") as HTMLSelectElement;
    await fireEvent.change(filterSelect, { target: { value: "Europe" } });

    await waitFor(() => {
      expect(
        getByTestId("vbi-duckdb-sql").textContent?.toLowerCase(),
      ).toContain("where");
    });

    // Switch inspector to Zod-validated VBIChartDSL JSON view
    await fireEvent.click(getByTestId("vbi-inspector-tab-dsl"));
    const dslEl = await findByTestId("vbi-dsl-json");
    expect(dslEl.textContent).toContain('"whereFilter"');

    // Open 36-chart picker menu and select Donut
    await fireEvent.click(getByTestId("vbi-chart-picker-trigger"));
    await fireEvent.click(await findByTestId("vbi-chart-option-donut"));
    expect(onDslChange).toHaveBeenCalledWith(
      expect.objectContaining({ chartType: "donut" }),
    );

    unmount();
    expect(mockRelease.mock.calls.length).toBeGreaterThanOrEqual(2);
  });
});
