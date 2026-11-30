import {
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  applyRowTotals,
  getBaseMeasureNames,
  getDimensionEntriesForPath,
  getMeasureGroup,
  getRowDimensionForDepth,
  getRowHeaderKey,
  getRowLevelKeys,
  getRowMeasure,
  getRowTotalKey,
  hasMeasuresOnRows,
  withMeasureGroup,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-row-levels";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotDataRow,
  type PivotDataStoreConfig,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { describe, expect, it } from "vitest";

function config(
  overrides: Partial<PivotDataStoreConfig> = {},
): PivotDataStoreConfig {
  return {
    measureNames: ["revenue", "orders"],
    rowDimensionNames: ["country", "city"],
    colDimensionNames: [],
    allMeasures: [],
    allDimensions: [],
    whereFilter: createAndExpression([]),
    pivot: {
      activeCell: null,
      columnPage: 1,
      columns: [],
      enableComparison: false,
      expanded: {},
      rowPage: 1,
      rows: [],
      sorting: [],
      tableMode: "nest",
      showTotalsColumn: true,
      showTotalsRow: true,
    },
    time: {
      timeStart: undefined,
      timeEnd: undefined,
      timeZone: "UTC",
      timeDimension: "",
    },
    comparisonTime: undefined,
    enableComparison: false,
    searchText: undefined,
    isFlat: false,
    measuresOnRows: true,
    ...overrides,
  };
}

const comparingConfig = config({
  measureNames: [
    "revenue",
    `revenue${COMPARISON_DELTA}`,
    `revenue${COMPARISON_PERCENT}`,
    "orders",
    `orders${COMPARISON_DELTA}`,
    `orders${COMPARISON_PERCENT}`,
  ],
  enableComparison: true,
});

describe("pivot row levels", () => {
  it("only nested tables put measures on rows", () => {
    expect(hasMeasuresOnRows(config())).toBe(true);
    expect(hasMeasuresOnRows(config({ isFlat: true }))).toBe(false);
    expect(hasMeasuresOnRows(config({ measuresOnRows: false }))).toBe(false);
  });

  it("lists the base measures without their comparison companions", () => {
    expect(getBaseMeasureNames(comparingConfig)).toEqual(["revenue", "orders"]);
  });

  it("groups a measure with the comparison companions the config requests", () => {
    expect(getMeasureGroup(config(), "revenue")).toEqual(["revenue"]);
    expect(getMeasureGroup(comparingConfig, "orders")).toEqual([
      "orders",
      `orders${COMPARISON_DELTA}`,
      `orders${COMPARISON_PERCENT}`,
    ]);
    // A measure whose name starts with another measure's name is not a companion
    expect(
      getMeasureGroup(
        config({
          measureNames: ["rev", "revenue", `revenue${COMPARISON_DELTA}`],
        }),
        "rev",
      ),
    ).toEqual(["rev"]);
  });

  it("reduces the config to one measure's group", () => {
    expect(withMeasureGroup(comparingConfig, "revenue").measureNames).toEqual([
      "revenue",
      `revenue${COMPARISON_DELTA}`,
      `revenue${COMPARISON_PERCENT}`,
    ]);
    // The rest of the config is kept
    expect(withMeasureGroup(comparingConfig, "revenue").rowDimensionNames).toBe(
      comparingConfig.rowDimensionNames,
    );
  });

  it("puts the measure level in front of the row dimensions", () => {
    expect(getRowLevelKeys(config())).toEqual([
      PIVOT_ROW_HEADER_KEY,
      "country",
      "city",
    ]);
    expect(getRowHeaderKey(config())).toBe(PIVOT_ROW_HEADER_KEY);
    expect(getRowDimensionForDepth(config(), 0)).toBeUndefined();
    expect(getRowDimensionForDepth(config(), 1)).toBe("country");
    expect(getRowDimensionForDepth(config(), 2)).toBe("city");
  });

  it("keeps the classic levels when measures are on columns", () => {
    const classic = config({ measuresOnRows: false });
    expect(getRowLevelKeys(classic)).toEqual(["country", "city"]);
    expect(getRowHeaderKey(classic)).toBe("country");
    expect(getRowDimensionForDepth(classic, 0)).toBe("country");
    expect(getRowDimensionForDepth(classic, 1)).toBe("city");
  });

  it("skips the measure level when mapping a row path to dimension entries", () => {
    expect(
      getDimensionEntriesForPath(config(), ["revenue", "US", "Austin"]),
    ).toEqual([
      { name: "country", value: "US" },
      { name: "city", value: "Austin" },
    ]);
    expect(
      getDimensionEntriesForPath(config({ measuresOnRows: false }), [
        "US",
        "Austin",
      ]),
    ).toEqual([
      { name: "country", value: "US" },
      { name: "city", value: "Austin" },
    ]);
  });

  it("reads a row's measure and keys its totals by comparison suffix", () => {
    expect(getRowMeasure({ [PIVOT_ROW_MEASURE_KEY]: "revenue" })).toBe(
      "revenue",
    );
    expect(getRowMeasure({ country: "US" })).toBeUndefined();
    expect(getRowTotalKey("revenue", "revenue")).toBe(PIVOT_ROW_TOTAL_KEY);
    expect(getRowTotalKey("revenue", `revenue${COMPARISON_PERCENT}`)).toBe(
      `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_PERCENT}`,
    );

    const row: PivotDataRow = { [PIVOT_ROW_MEASURE_KEY]: "revenue" };
    applyRowTotals(row, comparingConfig, "revenue", {
      revenue: 100,
      [`revenue${COMPARISON_DELTA}`]: 10,
      orders: 5,
    });
    expect(row).toEqual({
      [PIVOT_ROW_MEASURE_KEY]: "revenue",
      [PIVOT_ROW_TOTAL_KEY]: 100,
      [`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`]: 10,
    });
  });
});
