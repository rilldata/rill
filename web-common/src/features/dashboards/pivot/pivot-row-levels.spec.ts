import {
  LOADING_CELL,
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  applyRowTotals,
  getBaseMeasureNames,
  getDimensionEntriesForPath,
  getMeasureGroup,
  getRowHeaderKey,
  getRowLevelKeys,
  getRowMeasure,
  getRowTotalKey,
  hasMeasureSubRows,
  hasMeasuresOnRows,
  hasOnlyMeasureRows,
  toMeasureRows,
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

  it("puts the measure level after the row dimensions", () => {
    expect(getRowLevelKeys(config())).toEqual([
      "country",
      "city",
      PIVOT_ROW_HEADER_KEY,
    ]);
    expect(getRowHeaderKey(config())).toBe(PIVOT_ROW_HEADER_KEY);
    expect(hasOnlyMeasureRows(config())).toBe(false);
    // Only the rows of the last row dimension hold the measure rows
    expect(hasMeasureSubRows(config(), 0)).toBe(false);
    expect(hasMeasureSubRows(config(), 1)).toBe(true);

    // Without row dimensions the measure rows are the whole table
    const alone = config({ rowDimensionNames: [] });
    expect(hasOnlyMeasureRows(alone)).toBe(true);
    expect(getRowLevelKeys(alone)).toEqual([PIVOT_ROW_HEADER_KEY]);
    expect(hasMeasureSubRows(alone, 0)).toBe(false);
  });

  it("keeps the classic levels when measures are on columns", () => {
    const classic = config({ measuresOnRows: false });
    expect(getRowLevelKeys(classic)).toEqual(["country", "city"]);
    expect(getRowHeaderKey(classic)).toBe("country");
    expect(hasMeasureSubRows(classic, 1)).toBe(false);
  });

  it("leaves the measure level out when mapping a row path to dimension entries", () => {
    expect(
      getDimensionEntriesForPath(config(), ["US", "Austin", "revenue"]),
    ).toEqual([
      { name: "country", value: "US" },
      { name: "city", value: "Austin" },
    ]);
    expect(getDimensionEntriesForPath(config(), ["US"])).toEqual([
      { name: "country", value: "US" },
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

describe("toMeasureRows", () => {
  const onRows = config({
    measureNames: [
      "revenue",
      `revenue${COMPARISON_DELTA}`,
      `revenue${COMPARISON_PERCENT}`,
      "orders",
      `orders${COMPARISON_DELTA}`,
      `orders${COMPARISON_PERCENT}`,
    ],
    enableComparison: true,
    rowDimensionNames: ["country"],
    colDimensionNames: ["ts"],
  });

  it("gives every row of the last row dimension a row per measure", () => {
    // A classic row: one cell per column value and measure index, totals by measure name
    const rows: PivotDataRow[] = [
      {
        country: "US",
        c0v0m0: 1,
        c0v0m1: 2,
        c0v0m2: 3,
        c0v0m3: 4,
        c0v0m4: 5,
        c0v0m5: 6,
        c0v1m0: 7,
        c0v1m3: 8,
        revenue: 100,
        [`revenue${COMPARISON_DELTA}`]: 10,
        orders: 50,
      },
    ];
    const original = structuredClone(rows);

    expect(toMeasureRows(onRows, rows)).toEqual([
      {
        country: "US",
        [PIVOT_ROW_HEADER_KEY]: "US",
        subRows: [
          {
            country: "revenue",
            [PIVOT_ROW_HEADER_KEY]: "revenue",
            [PIVOT_ROW_MEASURE_KEY]: "revenue",
            c0v0m0: 1,
            c0v0m1: 2,
            c0v0m2: 3,
            c0v1m0: 7,
            [PIVOT_ROW_TOTAL_KEY]: 100,
            [`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`]: 10,
          },
          {
            country: "orders",
            [PIVOT_ROW_HEADER_KEY]: "orders",
            [PIVOT_ROW_MEASURE_KEY]: "orders",
            c0v0m0: 4,
            c0v0m1: 5,
            c0v0m2: 6,
            c0v1m0: 8,
            [PIVOT_ROW_TOTAL_KEY]: 50,
          },
        ],
      },
    ]);
    // The rows are cached for paging, so they stay as they were
    expect(rows).toEqual(original);
  });

  it("keeps a first row dimension whose name looks like a cell", () => {
    const named = config({
      rowDimensionNames: ["m0"],
      colDimensionNames: ["ts"],
    });
    const rows: PivotDataRow[] = [
      { m0: "US", c0v0m0: 1, c0v0m1: 2 },
      { m0: "CA", c0v0m0: 3, c0v0m1: 4 },
    ];

    expect(toMeasureRows(named, rows)).toEqual(
      [
        ["US", 1, 2],
        ["CA", 3, 4],
      ].map(([value, revenue, orders]) => ({
        m0: value,
        [PIVOT_ROW_HEADER_KEY]: value,
        subRows: [
          {
            m0: "revenue",
            [PIVOT_ROW_HEADER_KEY]: "revenue",
            [PIVOT_ROW_MEASURE_KEY]: "revenue",
            c0v0m0: revenue,
          },
          {
            m0: "orders",
            [PIVOT_ROW_HEADER_KEY]: "orders",
            [PIVOT_ROW_MEASURE_KEY]: "orders",
            c0v0m0: orders,
          },
        ],
      })),
    );
  });

  it("nests the measure rows under the innermost row dimension", () => {
    const nested = config();
    const rows: PivotDataRow[] = [
      {
        country: "US",
        m0: 30,
        m1: 3,
        subRows: [
          { country: "Austin", m0: 10, m1: 1 },
          { country: LOADING_CELL },
        ],
      },
      // A collapsed row keeps its placeholder sub-row
      { country: "CA", m0: 5, m1: 2, subRows: [{ country: LOADING_CELL }] },
    ];

    expect(toMeasureRows(nested, rows)).toEqual([
      {
        country: "US",
        [PIVOT_ROW_HEADER_KEY]: "US",
        subRows: [
          {
            country: "Austin",
            [PIVOT_ROW_HEADER_KEY]: "Austin",
            subRows: [
              {
                country: "revenue",
                [PIVOT_ROW_HEADER_KEY]: "revenue",
                [PIVOT_ROW_MEASURE_KEY]: "revenue",
                m0: 10,
              },
              {
                country: "orders",
                [PIVOT_ROW_HEADER_KEY]: "orders",
                [PIVOT_ROW_MEASURE_KEY]: "orders",
                m0: 1,
              },
            ],
          },
          { country: LOADING_CELL, [PIVOT_ROW_HEADER_KEY]: LOADING_CELL },
        ],
      },
      {
        country: "CA",
        [PIVOT_ROW_HEADER_KEY]: "CA",
        subRows: [
          { country: LOADING_CELL, [PIVOT_ROW_HEADER_KEY]: LOADING_CELL },
        ],
      },
    ]);
  });
});
