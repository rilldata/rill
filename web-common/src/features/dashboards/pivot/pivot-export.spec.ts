import { PIVOT_ROW_HEADER_KEY } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  canExportPivot,
  getPivotAggregationRequest,
  getPivotExportConditionalFormats,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-export";
import {
  type PivotChipData,
  PivotChipType,
  type PivotState,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import type { SortingState } from "tanstack-table-8-svelte-5";
import { describe, expect, it } from "vitest";

const chip = (type: PivotChipType, id: string): PivotChipData => ({
  id,
  title: id,
  type,
});

describe("getPivotAggregationRequest", () => {
  function flatRequestSort(
    sorting: SortingState,
    enableComparison = false,
    columns: PivotState["columns"] = [
      chip(PivotChipType.Dimension, "domain"),
      chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY),
      chip(PivotChipType.Measure, "impressions"),
    ],
  ) {
    const pivotState: PivotState = {
      rows: [],
      columns: [],
      sorting,
      expanded: {},
      columnPage: 1,
      rowPage: 1,
      enableComparison: true,
      tableMode: "flat",
      activeCell: null,
      showTotalsColumn: true,
      showTotalsRow: true,
    };
    return getPivotAggregationRequest({
      instanceId: "default",
      metricsViewName: "AdBids_metrics",
      timeDimension: "timestamp",
      exploreState: {
        selectedTimezone: "UTC",
        whereFilter: createAndExpression([]),
      } as ExploreState,
      timeRange: { start: "2024-01-01T00:00:00Z", end: "2024-02-01T00:00:00Z" },
      rows: [],
      columns: {
        dimension: columns.filter((c) => c.type !== PivotChipType.Measure),
        measure: columns.filter((c) => c.type === PivotChipType.Measure),
      },
      enableComparison,
      comparisonTime: enableComparison
        ? { start: "2023-12-01T00:00:00Z", end: "2024-01-01T00:00:00Z" }
        : undefined,
      isFlat: true,
      pivotState,
    })?.sort;
  }

  it("sorts a flat export by a dimension or measure column", () => {
    expect(flatRequestSort([{ id: "domain", desc: false }])).toEqual([
      { name: "domain", desc: false },
    ]);
    expect(
      flatRequestSort([{ id: "timestamp_rill_TIME_GRAIN_DAY", desc: true }]),
    ).toEqual([{ name: "timestamp_rill_TIME_GRAIN_DAY", desc: true }]);
    expect(flatRequestSort([{ id: "impressions", desc: false }])).toEqual([
      { name: "impressions", desc: false },
    ]);
  });

  it("sorts by a comparison column only while comparing", () => {
    expect(
      flatRequestSort([{ id: "impressions__delta_abs", desc: true }], true),
    ).toEqual([{ name: "impressions__delta_abs", desc: true }]);
    // Without a comparison the request carries no comparison measures, so the
    // sort falls back to the default instead of naming a field the runtime
    // cannot resolve.
    expect(
      flatRequestSort([{ id: "impressions__delta_abs", desc: true }], false),
    ).toEqual([{ name: "impressions", desc: true }]);
  });

  it("falls back to the default sort for a field that is not in the request", () => {
    expect(flatRequestSort([{ id: "bid_price", desc: true }])).toEqual([
      { name: "impressions", desc: true },
    ]);
    expect(flatRequestSort([])).toEqual([{ name: "impressions", desc: true }]);
  });

  it("falls back to the time column's request alias when there are no measures", () => {
    const timeOnly = [chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY)];
    expect(
      flatRequestSort([{ id: "bid_price", desc: true }], false, timeOnly),
    ).toEqual([{ name: "timestamp_rill_TIME_GRAIN_DAY", desc: false }]);
  });

  it("sorts the first row dimension by the row header when measures are on rows", () => {
    const rows = [
      chip(PivotChipType.Dimension, "publisher"),
      chip(PivotChipType.Dimension, "domain"),
      chip(PivotChipType.Measure, "impressions"),
    ];
    const request = getPivotAggregationRequest({
      instanceId: "default",
      metricsViewName: "AdBids_metrics",
      timeDimension: "timestamp",
      exploreState: {
        selectedTimezone: "UTC",
        whereFilter: createAndExpression([]),
      } as ExploreState,
      timeRange: { start: "2024-01-01T00:00:00Z", end: "2024-02-01T00:00:00Z" },
      rows,
      columns: {
        dimension: [chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY)],
        measure: [],
      },
      enableComparison: false,
      comparisonTime: undefined,
      isFlat: false,
      pivotState: {
        rows,
        columns: [],
        sorting: [{ id: PIVOT_ROW_HEADER_KEY, desc: true }],
        expanded: {},
        columnPage: 1,
        rowPage: 1,
        enableComparison: false,
        tableMode: "nest",
        activeCell: null,
        showTotalsColumn: true,
        showTotalsRow: true,
      },
    });
    expect(request?.pivotMeasuresOnRows).toBe(true);
    expect(request?.sort).toEqual([
      { name: "publisher", desc: true },
      { name: "domain", desc: false },
    ]);
  });

  it.each([
    ["the time column", "timestamp_rill_TIME_GRAIN_DAY"],
    ["the row header", PIVOT_ROW_HEADER_KEY],
  ])(
    "keeps a descending time row sort stored on %s with measures on rows",
    (_, sortId) => {
      const day = chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY);
      const rows = [day, chip(PivotChipType.Measure, "impressions")];
      const request = getPivotAggregationRequest({
        instanceId: "default",
        metricsViewName: "AdBids_metrics",
        timeDimension: "timestamp",
        exploreState: {
          selectedTimezone: "UTC",
          whereFilter: createAndExpression([]),
        } as ExploreState,
        timeRange: {
          start: "2024-01-01T00:00:00Z",
          end: "2024-02-01T00:00:00Z",
        },
        rows,
        columns: {
          dimension: [chip(PivotChipType.Dimension, "publisher")],
          measure: [],
        },
        enableComparison: false,
        comparisonTime: undefined,
        isFlat: false,
        pivotState: {
          rows,
          columns: [],
          sorting: [{ id: sortId, desc: true }],
          expanded: {},
          columnPage: 1,
          rowPage: 1,
          enableComparison: false,
          tableMode: "nest",
          activeCell: null,
          showTotalsColumn: true,
          showTotalsRow: true,
        },
      });
      // The request sorts by the time column's export alias
      expect(request?.sort).toEqual([
        { name: "Time TIME_GRAIN_DAY", desc: true },
      ]);
    },
  );
});

describe("canExportPivot", () => {
  const dim = chip(PivotChipType.Dimension, "domain");
  const time = chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY);
  const measure = chip(PivotChipType.Measure, "impressions");

  it.each([
    ["an empty pivot", [], [], [], false, false],
    ["an empty flat table", [], [], [], true, false],
    ["column dimensions without a measure", [], [dim], [], false, false],
    [
      "row and column dimensions without a measure",
      [dim],
      [time],
      [],
      false,
      false,
    ],
    ["row dimensions without a measure", [dim], [], [], false, true],
    ["a flat table of dimensions", [], [dim, time], [], true, true],
    ["a measure alone", [], [], [measure], false, true],
    ["column dimensions with a measure", [], [dim], [measure], false, true],
    ["a measure on rows alone", [measure], [], [], false, true],
    [
      "a measure on rows with column dimensions",
      [measure],
      [time],
      [],
      false,
      true,
    ],
    [
      "measures on rows with row and column dimensions",
      [measure, dim],
      [time],
      [],
      false,
      true,
    ],
  ])("%s", (_, rows, dimensions, measures, isFlat, expected) => {
    expect(
      canExportPivot(
        rows,
        { dimension: dimensions, measure: measures },
        isFlat,
      ),
    ).toBe(expected);
  });
});

describe("getPivotExportConditionalFormats", () => {
  it("resolves the formatting of the pivot's measures for Excel", () => {
    const pivotState = {
      measureFormatting: {
        impressions: { mode: "heatmap", scheme: "greens" },
        // Formatting of a measure that is no longer in the pivot is left out.
        bid_price: { mode: "data_bar", scheme: "blues" },
      },
    } as unknown as PivotState;
    expect(
      getPivotExportConditionalFormats(
        pivotState,
        [
          chip(PivotChipType.Measure, "impressions"),
          chip(PivotChipType.Measure, "clicks"),
        ],
        [{ name: "impressions", lowerIsBetter: true }],
      ),
    ).toEqual([
      {
        measure: "impressions",
        format: {
          colorScale: {
            minColor: "#00441b",
            midColor: "#74c476",
            maxColor: "#f7fcf5",
          },
        },
      },
    ]);
  });
});
