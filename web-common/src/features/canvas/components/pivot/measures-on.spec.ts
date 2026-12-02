import { processPivot } from "@rilldata/web-common/features/canvas/components/pivot/util";
import type { PivotState } from "@rilldata/web-common/features/dashboards/pivot/types";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type { V1MetricsViewSpec } from "@rilldata/web-common/runtime-client";
import { writable } from "svelte/store";
import { describe, expect, it } from "vitest";
import type { PivotSpec } from "./index";

const metricsView: V1MetricsViewSpec = {
  measures: [
    { name: "revenue", displayName: "Revenue" },
    { name: "orders", displayName: "Orders" },
  ],
  dimensions: [{ name: "country", displayName: "Country" }],
  timeDimension: "ts",
};

const spec: PivotSpec = {
  metrics_view: "sales",
  measures: ["revenue", "orders"],
  row_dimensions: ["country"],
  col_dimensions: ["ts_rill_TIME_GRAIN_MONTH"],
};

const pivotState: PivotState = {
  columns: [],
  rows: [],
  expanded: {},
  sorting: [],
  columnPage: 1,
  rowPage: 1,
  enableComparison: false,
  tableMode: "nest",
  activeCell: null,
  showTotalsColumn: true,
  showTotalsRow: true,
};

const timeRange = {
  start: "2024-01-01T00:00:00Z",
  end: "2024-03-01T00:00:00Z",
  timeZone: "UTC",
};

function configFor(tableSpec: PivotSpec) {
  return processPivot(
    tableSpec,
    pivotState,
    undefined,
    metricsView,
    { showTimeComparison: false } as TimeAndFilterStore,
    undefined,
    writable(pivotState),
    timeRange,
    true,
  );
}

describe("canvas pivot measures_on", () => {
  it("keeps the measures on columns by default", () => {
    const config = configFor(spec);
    expect(config.measuresOnRows).toBe(false);
    expect(config.measureNames).toEqual(["revenue", "orders"]);
    expect(config.rowDimensionNames).toEqual(["country"]);
  });

  it("puts the measures on rows with measures_on: rows", () => {
    const config = configFor({ ...spec, measures_on: "rows" });
    expect(config.measuresOnRows).toBe(true);
    // The measures and dimensions of the query are unchanged: only the layout moves
    expect(config.measureNames).toEqual(["revenue", "orders"]);
    expect(config.rowDimensionNames).toEqual(["country"]);
    expect(config.colDimensionNames).toEqual(["ts_rill_TIME_GRAIN_MONTH"]);
  });

  it("puts the measures after the row dimensions with measures_position: last", () => {
    expect(configFor({ ...spec, measures_on: "rows" }).measuresLast).toBe(
      false,
    );
    expect(
      configFor({ ...spec, measures_on: "rows", measures_position: "last" })
        .measuresLast,
    ).toBe(true);
    // The position only applies to measures on rows
    expect(configFor({ ...spec, measures_position: "last" }).measuresLast).toBe(
      false,
    );
  });
});
