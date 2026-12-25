import { fireEvent, render, waitFor } from "@testing-library/svelte";
import type { VBIConnector } from "@visactor/vbi";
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
    event_date: "2026-01-15",
    region: "North America",
    channel: "Search",
    revenue: 125000,
    clicks: 4100,
  },
  {
    event_date: "2026-01-15",
    region: "Europe",
    channel: "Social",
    revenue: 91000,
    clicks: 3050,
  },
  {
    event_date: "2026-02-15",
    region: "North America",
    channel: "Search",
    revenue: 142000,
    clicks: 4650,
  },
  {
    event_date: "2026-02-15",
    region: "Europe",
    channel: "Social",
    revenue: 98000,
    clicks: 3400,
  },
];

describe("VbiChartWorkbench.svelte", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("supports Chart/PivotTable switching, Visual Channel Shelves, Nested AND/OR Filter Tree, Yjs Undo/Redo, and DuckDB SQL", async () => {
    const onDslChange = vi.fn();
    const { getByTestId, findByTestId, queryByTestId, unmount } = render(
      VbiChartWorkbench,
      {
        props: {
          rows: SAMPLE_ROWS,
          tableName: "ad_bids_metrics",
          title: "Ad Auction Explorer",
          onDslChange,
        },
      },
    );

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    // 1) Visual Channel Shelves: date granularity + measure aggregation + queryMode + limit
    const granularitySelect = getByTestId(
      "vbi-dim-granularity-event_date",
    ) as HTMLSelectElement;
    await fireEvent.change(granularitySelect, { target: { value: "toMonth" } });

    const aggSelect = getByTestId(
      "vbi-measure-agg-revenue",
    ) as HTMLSelectElement;
    await fireEvent.change(aggSelect, { target: { value: "median" } });

    await fireEvent.click(getByTestId("vbi-query-mode-detail"));
    await fireEvent.click(getByTestId("vbi-query-mode-aggregate"));

    const limitInput = getByTestId("vbi-limit-input") as HTMLInputElement;
    await fireEvent.change(limitInput, { target: { value: "50" } });

    // 2) Switch to PivotTable mode -> releases chart surface and mounts pivotTable surface
    await fireEvent.click(getByTestId("vbi-mode-pivot"));

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenLastCalledWith(
        expect.any(HTMLElement),
        expect.objectContaining({ kind: "pivotTable" }),
      );
    });
    expect(mockRelease).toHaveBeenCalledTimes(1);

    // 3) Undo restores previous chart type via Yjs UndoManager
    const undoBtn = getByTestId("vbi-undo-button") as HTMLButtonElement;
    expect(undoBtn.disabled).toBe(false);
    await fireEvent.click(undoBtn);

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenLastCalledWith(
        expect.any(HTMLElement),
        expect.objectContaining({ kind: "chart" }),
      );
    });

    // 4) Open Nested AND/OR Tree Filter panel, add condition + nested OR sub-group
    await fireEvent.click(getByTestId("vbi-filters-toggle"));
    await findByTestId("vbi-filter-tree");

    await fireEvent.click(getByTestId("vbi-filter-add-cond-root"));
    await fireEvent.click(getByTestId("vbi-filter-add-group-root"));

    const preview = await findByTestId("vbi-filter-expression-preview");
    expect(preview.textContent).toContain("AND");

    // Also switch to HAVING tab and add a post-aggregation filter
    await fireEvent.click(getByTestId("vbi-filter-tab-having"));
    await fireEvent.click(getByTestId("vbi-filter-add-cond-root"));
    expect(
      (await findByTestId("vbi-filter-expression-preview")).textContent,
    ).toContain("SUM(");

    // 5) Open SQL query drawer and verify WHERE + HAVING + LIMIT SQL (zero raw DSL JSON exposed)
    await fireEvent.click(getByTestId("vbi-inspector-toggle"));
    const sqlEl = await findByTestId("vbi-duckdb-sql");
    expect(sqlEl.textContent).toContain("ad_bids_metrics");
    expect(sqlEl.textContent?.toLowerCase()).toContain("where");
    expect(sqlEl.textContent?.toLowerCase()).toContain("having");
    expect(sqlEl.textContent?.toLowerCase()).toContain("limit");
    expect(queryByTestId("vbi-inspector-tab-dsl")).toBeNull();
    expect(queryByTestId("vbi-dsl-json")).toBeNull();

    // 6) Open 36-chart picker menu, verify Escape closes it, then reopen & select Donut
    await fireEvent.click(getByTestId("vbi-chart-picker-trigger"));
    expect(await findByTestId("vbi-chart-picker-menu")).toBeInTheDocument();
    await fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => {
      expect(queryByTestId("vbi-chart-picker-menu")).toBeNull();
    });

    await fireEvent.click(getByTestId("vbi-chart-picker-trigger"));
    await fireEvent.click(await findByTestId("vbi-chart-option-donut"));
    expect(onDslChange).toHaveBeenCalledWith(
      expect.objectContaining({ chartType: "donut" }),
    );

    unmount();
    expect(mockRelease.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it("never writes Svelte 5 Proxy objects into Yjs doc across nested filter toggle, Undo/Redo, PivotTable switch, and aggregation change", async () => {
    const onDslChange = vi.fn();
    const { getByTestId, findByTestId, unmount } = render(VbiChartWorkbench, {
      props: {
        rows: [
          ...SAMPLE_ROWS,
          {
            event_date: "2026-02-15",
            region: "APAC",
            channel: "Search",
            revenue: 160000,
            clicks: 5200,
          },
        ],
        tableName: "ad_bids_metrics",
        defaultShowFilters: true,
        initialDsl: {
          connectorId: "test-nested",
          chartType: "columnParallel",
          dimensions: [
            {
              id: "d-date",
              field: "event_date",
              alias: "Month",
              encoding: "xAxis",
              aggregate: { func: "toMonth" },
            },
            {
              id: "d-region",
              field: "region",
              alias: "Region",
              encoding: "color",
            },
          ],
          measures: [
            {
              id: "m-rev",
              field: "revenue",
              alias: "Revenue",
              encoding: "yAxis",
              aggregate: { func: "sum" },
            },
          ],
          whereFilter: {
            id: "root",
            op: "and",
            conditions: [
              {
                id: "wf-region",
                field: "region",
                op: "in",
                value: ["North America", "Europe"],
              },
              {
                id: "fg-or-branch",
                op: "or",
                conditions: [
                  {
                    id: "wf-channel",
                    field: "channel",
                    op: "=",
                    value: "Search",
                  },
                  { id: "wf-rev", field: "revenue", op: ">=", value: 120000 },
                ],
              },
            ],
          },
          theme: "light",
          locale: "en-US",
          version: 0,
        },
        onDslChange,
      },
    });

    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    // Exact repro flow from live browser QA:
    // 1) Toggle multi-select chip APAC
    await fireEvent.click(await findByTestId("vbi-filter-chip-wf-region-APAC"));
    // 2) Toggle nested OR sub-group -> AND
    await fireEvent.click(getByTestId("vbi-filter-op-toggle-fg-or-branch"));
    expect(
      getByTestId("vbi-filter-group-fg-or-branch").getAttribute(
        "data-logic-op",
      ),
    ).toBe("and");
    // 3) Verify dark/light Tailwind classes are on the nested group container (not broken class:dark: directives)
    expect(getByTestId("vbi-filter-group-fg-or-branch").className).toContain(
      "dark:bg-blue-950/40",
    );

    // 4) Undo & Redo must not throw DataCloneError
    await fireEvent.click(getByTestId("vbi-undo-button"));
    expect(
      getByTestId("vbi-filter-group-fg-or-branch").getAttribute(
        "data-logic-op",
      ),
    ).toBe("or");
    expect(getByTestId("vbi-filter-group-fg-or-branch").className).toContain(
      "dark:bg-amber-950/40",
    );

    await fireEvent.click(getByTestId("vbi-redo-button"));
    expect(
      getByTestId("vbi-filter-group-fg-or-branch").getAttribute(
        "data-logic-op",
      ),
    ).toBe("and");

    // 5) Switching to PivotTable & changing SUM -> AVG must work cleanly with zero DataCloneError
    await fireEvent.click(getByTestId("vbi-mode-pivot"));
    await waitFor(() => {
      expect(mockMountSurface).toHaveBeenLastCalledWith(
        expect.any(HTMLElement),
        expect.objectContaining({ kind: "pivotTable" }),
      );
    });

    await fireEvent.change(getByTestId("vbi-measure-agg-revenue"), {
      target: { value: "avg" },
    });

    // Every emitted DSL must be structuredClone-safe
    expect(onDslChange).toHaveBeenCalled();
    for (const [emittedDsl] of onDslChange.mock.calls) {
      expect(() => structuredClone(emittedDsl)).not.toThrow();
    }

    unmount();
  });

  it("wires seamlessly to a live VBIConnector (e.g. Rill MetricsView) without in-memory rows", async () => {
    const discoverSchema = vi.fn().mockResolvedValue([
      { name: "region", type: "string" },
      { name: "revenue", type: "number" },
    ]);
    const query = vi.fn().mockResolvedValue({
      dataset: [
        { dim_0_region: "North America", mea_0_revenue: 180000 },
        { dim_0_region: "Europe", mea_0_revenue: 112000 },
      ],
    });
    const liveConnector: VBIConnector = {
      discoverSchema,
      query,
    };

    const { unmount } = render(VbiChartWorkbench, {
      props: {
        connector: liveConnector,
        tableName: "ad_bids_metrics",
        title: "Live Rill MetricsView",
      },
    });

    await waitFor(() => {
      expect(discoverSchema).toHaveBeenCalledTimes(1);
      expect(query).toHaveBeenCalledTimes(1);
      expect(mockMountSurface).toHaveBeenCalledTimes(1);
    });

    unmount();
    expect(mockRelease).toHaveBeenCalledTimes(1);
  });
});
