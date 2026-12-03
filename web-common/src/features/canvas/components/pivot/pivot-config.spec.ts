import type { PivotState } from "@rilldata/web-common/features/dashboards/pivot/types";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { get, readable, writable } from "svelte/store";
import { describe, expect, it, onTestFinished } from "vitest";
import type { CanvasEntity } from "../../stores/canvas-entity";
import type { TableSpec } from "./";
import { createPivotConfig } from "./util";

const METRICS_VIEW = "mv1";

describe("createPivotConfig", () => {
  // The canvas parts the config reads, and its spec store, which emits again
  // whenever the canvas refreshes (as after every save in the editor).
  const canvasSpec = writable({
    data: {
      metricsViews: {
        [METRICS_VIEW]: {
          state: {
            validSpec: {
              measures: [{ name: "total" }],
              dimensions: [{ name: "country" }, { name: "city" }],
            },
          },
        },
      },
    },
  });
  const canvas = {
    specStore: canvasSpec,
    exactMeasures: writable(new Map()),
    currentExactMeasures: () => new Set<string>(),
  } as unknown as CanvasEntity;
  const timeAndFilter = readable<TimeAndFilterStore>({
    timeRange: { start: "2024-01-01T00:00:00Z", end: "2024-02-01T00:00:00Z" },
    comparisonTimeRange: undefined,
    where: undefined,
    timeGrain: undefined,
    showTimeComparison: false,
    timeRangeState: undefined,
    comparisonTimeRangeState: undefined,
    hasTimeSeries: false,
  });

  function createTable(columns: string[]) {
    const pivotState = writable<PivotState>({
      columns: [],
      rows: [],
      expanded: {},
      sorting: [],
      columnPage: 1,
      rowPage: 1,
      enableComparison: false,
      tableMode: "flat",
      activeCell: null,
      showTotalsColumn: true,
      showTotalsRow: true,
    });
    const spec = writable<TableSpec>({ metrics_view: METRICS_VIEW, columns });
    const config = createPivotConfig(
      canvas,
      columns.join(","),
      spec,
      pivotState,
      timeAndFilter,
    );
    onTestFinished(config.subscribe(() => {}));
    return { pivotState, config };
  }

  it("keeps a scrolled table's rows when the other tables on the canvas rebuild their configs", () => {
    const scrolled = createTable(["country", "total"]);
    createTable(["city", "total"]);

    // Infinite scroll loads the second page of the first table.
    scrolled.pivotState.update((state) => ({ ...state, rowPage: 2 }));
    canvasSpec.update((spec) => ({ ...spec }));

    expect(get(scrolled.pivotState).rowPage).toBe(2);
    expect(get(scrolled.config).pivot.rowPage).toBe(2);
  });

  it("starts a table from the first page when its own config changes", () => {
    const table = createTable(["country", "total"]);
    table.pivotState.update((state) => ({ ...state, rowPage: 3 }));

    table.pivotState.update((state) => ({
      ...state,
      sorting: [{ id: "total", desc: false }],
    }));

    expect(get(table.pivotState).rowPage).toBe(1);
    expect(get(table.config).pivot.rowPage).toBe(1);
  });
});
