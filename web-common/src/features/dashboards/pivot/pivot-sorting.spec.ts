import {
  canSortPivotBy,
  fromTableSorting,
  isMinimizedAccessor,
  parseNestedAccessor,
  pivotHasSortField,
  toTableSorting,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-sorting";
import {
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_TOTAL_KEY,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotChipData,
  PivotChipType,
  type PivotTableMode,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";

const chip = (type: PivotChipType, id: string): PivotChipData => ({
  id,
  title: id,
  type,
});

describe("parseNestedAccessor", () => {
  it("reads leaf-column indexes and the measure index", () => {
    expect(parseNestedAccessor("c0v21_c1v3m12")).toEqual({
      columns: [
        { dimensionIndex: 0, valueIndex: 21 },
        { dimensionIndex: 1, valueIndex: 3 },
      ],
      measureIndex: 12,
    });
  });

  it("accepts a pivot with no column dimensions", () => {
    expect(parseNestedAccessor("m0")).toEqual({ columns: [], measureIndex: 0 });
  });

  it("rejects a malformed leaf id", () => {
    expect(parseNestedAccessor("c0v1_c1m0")).toBeUndefined();
  });
});

describe("isMinimizedAccessor", () => {
  it("recognizes a measure under column values by its shape", () => {
    expect(isMinimizedAccessor("m0")).toBe(true);
    expect(isMinimizedAccessor("c0v2m0")).toBe(true);
    expect(isMinimizedAccessor("c0v2_c1v0m1")).toBe(true);
    expect(isMinimizedAccessor("impressions")).toBe(false);
    expect(isMinimizedAccessor("c0m0")).toBe(false);
    expect(isMinimizedAccessor("c0v2m0x")).toBe(false);
  });
});

describe("pivotHasSortField", () => {
  const pivot = (tableMode: PivotTableMode) => ({
    tableMode,
    rows: [chip(PivotChipType.Dimension, "publisher")],
    columns: [
      chip(PivotChipType.Dimension, "domain"),
      chip(PivotChipType.Time, V1TimeGrain.TIME_GRAIN_DAY),
      chip(PivotChipType.Measure, "impressions"),
    ],
  });

  it("accepts a dimension or measure chip in rows or columns", () => {
    expect(pivotHasSortField("publisher", pivot("nest"))).toBe(true);
    expect(pivotHasSortField("domain", pivot("flat"))).toBe(true);
    expect(pivotHasSortField("impressions", pivot("nest"))).toBe(true);
  });

  it("accepts a measure's comparison columns", () => {
    expect(pivotHasSortField("impressions__delta_abs", pivot("nest"))).toBe(
      true,
    );
    expect(pivotHasSortField("impressions__delta_rel", pivot("flat"))).toBe(
      true,
    );
  });

  it("accepts a time column by its grain", () => {
    expect(
      pivotHasSortField("timestamp_rill_TIME_GRAIN_DAY", pivot("nest")),
    ).toBe(true);
    expect(pivotHasSortField(V1TimeGrain.TIME_GRAIN_DAY, pivot("nest"))).toBe(
      true,
    );
    expect(
      pivotHasSortField("timestamp_rill_TIME_GRAIN_WEEK", pivot("nest")),
    ).toBe(false);
  });

  it("accepts a measure under one column value only in a nested table", () => {
    expect(pivotHasSortField("c0v2m0", pivot("nest"))).toBe(true);
    expect(pivotHasSortField("c0v2_c1v0m1", pivot("nest"))).toBe(true);
    expect(pivotHasSortField("m0", pivot("nest"))).toBe(true);
    expect(pivotHasSortField("c0v2m0", pivot("flat"))).toBe(false);
  });

  it("accepts the row header and totals keys only with measures on rows", () => {
    const measuresOnRows = (tableMode: PivotTableMode) => ({
      tableMode,
      rows: [
        chip(PivotChipType.Measure, "impressions"),
        chip(PivotChipType.Dimension, "publisher"),
      ],
      columns: [chip(PivotChipType.Dimension, "domain")],
    });
    const totalsDelta = `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`;
    expect(
      pivotHasSortField(PIVOT_ROW_HEADER_KEY, measuresOnRows("nest")),
    ).toBe(true);
    expect(pivotHasSortField(PIVOT_ROW_TOTAL_KEY, measuresOnRows("nest"))).toBe(
      true,
    );
    expect(pivotHasSortField(totalsDelta, measuresOnRows("nest"))).toBe(true);
    expect(pivotHasSortField("impressions", measuresOnRows("nest"))).toBe(true);

    expect(pivotHasSortField(PIVOT_ROW_HEADER_KEY, pivot("nest"))).toBe(false);
    expect(pivotHasSortField(PIVOT_ROW_TOTAL_KEY, pivot("nest"))).toBe(false);
    expect(pivotHasSortField(totalsDelta, pivot("nest"))).toBe(false);
  });

  it("rejects a field that is not in the pivot", () => {
    expect(pivotHasSortField("bid_price", pivot("nest"))).toBe(false);
    expect(pivotHasSortField("timestamp", pivot("flat"))).toBe(false);
    expect(pivotHasSortField("impressions__previous", pivot("nest"))).toBe(
      false,
    );
    expect(pivotHasSortField("c0v2m0x", pivot("nest"))).toBe(false);
  });
});

describe("canSortPivotBy", () => {
  it("accepts any dimension or measure column of a flat table", () => {
    const config = {
      isFlat: true,
      rowDimensionNames: ["domain", "timestamp_rill_TIME_GRAIN_DAY"],
      colDimensionNames: [],
      measureNames: ["impressions", "impressions__delta_abs"],
    };
    expect(canSortPivotBy("domain", config)).toBe(true);
    expect(canSortPivotBy("timestamp_rill_TIME_GRAIN_DAY", config)).toBe(true);
    expect(canSortPivotBy("impressions__delta_abs", config)).toBe(true);
    expect(canSortPivotBy("timestamp", config)).toBe(false);
    expect(canSortPivotBy("bid_price", config)).toBe(false);
  });

  it("accepts the row axis, a measure or a measure under one column value of a nested table", () => {
    const config = {
      isFlat: false,
      rowDimensionNames: ["publisher", "domain"],
      colDimensionNames: ["country", "timestamp_rill_TIME_GRAIN_DAY"],
      measureNames: ["impressions", "bid_price"],
    };
    expect(canSortPivotBy("publisher", config)).toBe(true);
    expect(canSortPivotBy("bid_price", config)).toBe(true);
    expect(canSortPivotBy("c0v2_c1v0m1", config)).toBe(true);
    expect(canSortPivotBy("c1v3m0", config)).toBe(true);
    // Only the first row dimension keys the row axis column.
    expect(canSortPivotBy("domain", config)).toBe(false);
    // Column dimensions are group headers, which cannot be sorted.
    expect(canSortPivotBy("country", config)).toBe(false);
    // Beyond the pivot's column dimensions or measures.
    expect(canSortPivotBy("c2v0m0", config)).toBe(false);
    expect(canSortPivotBy("c0v0m2", config)).toBe(false);
    // Comparison columns are in measureNames only while comparing.
    expect(canSortPivotBy("impressions__delta_abs", config)).toBe(false);
  });

  it("accepts the measure columns of a nested table without column dimensions", () => {
    const config = {
      isFlat: false,
      rowDimensionNames: ["publisher"],
      colDimensionNames: [],
      measureNames: ["impressions"],
    };
    expect(canSortPivotBy("m0", config)).toBe(true);
    expect(canSortPivotBy("m1", config)).toBe(false);
  });

  it("accepts the row header, the totals column and a value column with measures on rows", () => {
    const config = {
      isFlat: false,
      measuresOnRows: true,
      rowDimensionNames: ["publisher"],
      colDimensionNames: ["country"],
      measureNames: ["impressions", "bid_price"],
    };
    expect(canSortPivotBy(PIVOT_ROW_HEADER_KEY, config)).toBe(true);
    expect(canSortPivotBy(PIVOT_ROW_TOTAL_KEY, config)).toBe(true);
    expect(canSortPivotBy("c0v2m0", config)).toBe(true);
    // The rows of a measure sort by that measure.
    expect(canSortPivotBy("bid_price", config)).toBe(true);
    // The first row dimension's column is the row header, so canvas YAML and
    // Explore links that name it sort the header.
    expect(canSortPivotBy("publisher", config)).toBe(true);
    // Every measure row shares the one value slot, whatever the number of measures.
    expect(canSortPivotBy("c0v2m1", config)).toBe(false);
    // The comparison slots exist only while comparing.
    expect(
      canSortPivotBy(`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`, config),
    ).toBe(false);

    const comparing = {
      ...config,
      measureNames: [
        "impressions",
        `impressions${COMPARISON_DELTA}`,
        `impressions${COMPARISON_PERCENT}`,
      ],
    };
    expect(
      canSortPivotBy(`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`, comparing),
    ).toBe(true);
    expect(canSortPivotBy("c0v2m2", comparing)).toBe(true);
    expect(canSortPivotBy("c0v2m3", comparing)).toBe(false);
  });

  it("rejects the measures-on-rows column keys in the default layout", () => {
    const config = {
      isFlat: false,
      rowDimensionNames: ["publisher"],
      colDimensionNames: ["country"],
      measureNames: ["impressions"],
    };
    expect(canSortPivotBy(PIVOT_ROW_HEADER_KEY, config)).toBe(false);
    expect(canSortPivotBy(PIVOT_ROW_TOTAL_KEY, config)).toBe(false);
  });
});

describe("table sorting", () => {
  const measuresOnRows = {
    isFlat: false,
    measuresOnRows: true,
    rowDimensionNames: ["publisher", "domain"],
  };

  it("shows a sort on the first row dimension on the row header with measures on rows", () => {
    expect(
      toTableSorting([{ id: "publisher", desc: false }], measuresOnRows),
    ).toEqual([{ id: PIVOT_ROW_HEADER_KEY, desc: false }]);
    // A click on the header is kept as a sort on the dimension
    expect(
      fromTableSorting(
        [{ id: PIVOT_ROW_HEADER_KEY, desc: true }],
        measuresOnRows,
      ),
    ).toEqual([{ id: "publisher", desc: true }]);
    // Other columns keep their ids
    expect(
      toTableSorting([{ id: PIVOT_ROW_TOTAL_KEY, desc: true }], measuresOnRows),
    ).toEqual([{ id: PIVOT_ROW_TOTAL_KEY, desc: true }]);
  });

  it("leaves the sorting alone in the other layouts", () => {
    const sorting = [{ id: "publisher", desc: false }];
    expect(
      toTableSorting(sorting, { ...measuresOnRows, measuresOnRows: false }),
    ).toEqual(sorting);
    expect(
      toTableSorting(sorting, { ...measuresOnRows, isFlat: true }),
    ).toEqual(sorting);
    // Without row dimensions the row header lists the measures and keeps its key
    const header = [{ id: PIVOT_ROW_HEADER_KEY, desc: false }];
    expect(
      fromTableSorting(header, { ...measuresOnRows, rowDimensionNames: [] }),
    ).toEqual(header);
  });
});
