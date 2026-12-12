import { PIVOT_ROW_HEADER_KEY } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { createPivotBaseQueryPlan } from "@rilldata/web-common/features/dashboards/pivot/pivot-query-plan";
import {
  fromTableSorting,
  toTableSorting,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-sorting";
import {
  PivotChipType,
  type PivotState,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import {
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
  AD_BIDS_TIMESTAMP_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { get, readable, writable } from "svelte/store";
import { describe, expect, it, onTestFinished } from "vitest";
import type { CanvasEntity } from "../../stores/canvas-entity";
import type { PivotSpec, TableSpec } from "./";
import { sortingFromSpec, sortingToSpec } from "./field-config";
import { createPivotConfig, pivotChipsFromSpec } from "./util";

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

  function createComponent(surface: string, spec: TableSpec | PivotSpec) {
    const pivotState = writable<PivotState>({
      columns: [],
      rows: [],
      expanded: {},
      sorting: [],
      columnPage: 1,
      rowPage: 1,
      enableComparison: false,
      tableMode: "columns" in spec ? "flat" : "nest",
      activeCell: null,
      showTotalsColumn: true,
      showTotalsRow: true,
    });
    const config = createPivotConfig(
      canvas,
      surface,
      writable(spec),
      pivotState,
      timeAndFilter,
    );
    onTestFinished(config.subscribe(() => {}));
    return { pivotState, config };
  }

  function createTable(columns: string[]) {
    return createComponent(columns.join(","), {
      metrics_view: METRICS_VIEW,
      columns,
    });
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

  it("puts a pivot's measures on rows with measures_on: rows", () => {
    const spec: PivotSpec = {
      metrics_view: METRICS_VIEW,
      measures: ["total"],
      row_dimensions: ["country"],
      col_dimensions: ["city"],
    };
    const onColumns = get(createComponent("columns", spec).config);
    expect(onColumns.measuresOnRows).toBe(false);

    const onRows = get(
      createComponent("rows", { ...spec, measures_on: "rows" }).config,
    );
    expect(onRows.measuresOnRows).toBe(true);
    // The measures and dimensions of the query are unchanged: only the layout moves
    expect(onRows.measureNames).toEqual(["total"]);
    expect(onRows.rowDimensionNames).toEqual(["country"]);
    expect(onRows.colDimensionNames).toEqual(["city"]);
  });

  it("sorts a measures_on: rows pivot by the row dimension its YAML names", () => {
    const spec: PivotSpec = {
      metrics_view: METRICS_VIEW,
      measures: ["total"],
      row_dimensions: ["country"],
      col_dimensions: ["city"],
      measures_on: "rows",
      sort_by: "country",
      sort_dir: "asc",
    };
    const { pivotState, config } = createComponent("sorted rows", spec);
    // Seeded from the YAML as CanvasPivotDisplay seeds it
    pivotState.update((state) => ({
      ...state,
      sorting: sortingFromSpec(spec, (name) => name === "total"),
    }));

    const pivotConfig = get(config);
    expect(
      createPivotBaseQueryPlan(pivotConfig, { city: ["Paris"] }).sortPivotBy,
    ).toEqual([{ desc: false, name: "country" }]);
    // The row header shows the sort, and a click on it writes the row
    // dimension back to the YAML
    expect(toTableSorting(pivotConfig.pivot.sorting, pivotConfig)).toEqual([
      { id: PIVOT_ROW_HEADER_KEY, desc: false },
    ]);
    expect(
      sortingToSpec(
        fromTableSorting(
          [{ id: PIVOT_ROW_HEADER_KEY, desc: true }],
          pivotConfig,
        ),
        spec,
      ),
    ).toEqual({
      sort_by: "country",
      sort_dir: "desc",
      sort_comparison: undefined,
    });
  });
});

describe("pivotChipsFromSpec", () => {
  it("orders each time column by its own order, else by time_column_order", () => {
    const time = (grain: V1TimeGrain) =>
      `${AD_BIDS_TIMESTAMP_DIMENSION}_rill_${grain}`;
    const spec: PivotSpec = {
      metrics_view: "AdBids_metrics",
      measures: ["impressions"],
      time_column_order: "desc",
      col_dimensions: [
        { name: time(V1TimeGrain.TIME_GRAIN_MONTH), order: "asc" },
        time(V1TimeGrain.TIME_GRAIN_WEEK),
        "domain",
      ],
    };

    const { columns } = pivotChipsFromSpec(
      spec,
      AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
    );
    expect(
      columns
        .filter((chip) => chip.type === PivotChipType.Time)
        .map((chip) => [chip.id, chip.timeOrder]),
    ).toEqual([
      [V1TimeGrain.TIME_GRAIN_MONTH, undefined],
      [V1TimeGrain.TIME_GRAIN_WEEK, "desc"],
    ]);
  });
});
