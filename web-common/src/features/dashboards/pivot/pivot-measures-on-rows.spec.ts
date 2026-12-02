import { getColumnDefForPivot } from "@rilldata/web-common/features/dashboards/pivot/pivot-column-definition";
import {
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { buildExpandKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import { getMeasureRows } from "@rilldata/web-common/features/dashboards/pivot/pivot-table-transformations";
import {
  addPivotRowChips,
  canEnablePivotComparison,
  getFiltersForCell,
  getPivotConfigKey,
  getPivotRowLevels,
  getSortForAccessor,
  placePivotColumns,
  placePivotRows,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotChipData,
  PivotChipType,
  type PivotDataRow,
  type PivotDataStoreConfig,
  type PivotState,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type {
  MetricsViewSpecMeasure,
  V1Expression,
} from "@rilldata/web-common/runtime-client";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import { describe, expect, it } from "vitest";

const ALL_MEASURES: MetricsViewSpecMeasure[] = [
  { name: "revenue", displayName: "Revenue", formatPreset: "currency_usd" },
  { name: "orders", displayName: "Orders", formatPreset: "humanize" },
];

function config(
  overrides: Partial<PivotDataStoreConfig> = {},
): PivotDataStoreConfig {
  return {
    measureNames: ["revenue", "orders"],
    rowDimensionNames: ["country"],
    colDimensionNames: ["ts_rill_TIME_GRAIN_MONTH"],
    allMeasures: ALL_MEASURES,
    allDimensions: [{ name: "country", displayName: "Country" }],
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
      timeStart: "2024-01-01T00:00:00Z",
      timeEnd: "2024-03-01T00:00:00Z",
      timeZone: "UTC",
      timeDimension: "ts",
    },
    comparisonTime: undefined,
    enableComparison: false,
    searchText: undefined,
    isFlat: false,
    measuresOnRows: true,
    ...overrides,
  };
}

const MONTHS = ["2024-01-01T00:00:00Z", "2024-02-01T00:00:00Z"];
const COLUMN_AXES = { ts_rill_TIME_GRAIN_MONTH: MONTHS };

// The totals-row response: one item per column value with every measure
const TOTALS_ROW_RESPONSE = [
  { ts_rill_TIME_GRAIN_MONTH: MONTHS[0], revenue: 100, orders: 10 },
  { ts_rill_TIME_GRAIN_MONTH: MONTHS[1], revenue: 200, orders: 20 },
];
const GLOBAL_TOTALS_RESPONSE = [{ revenue: 300, orders: 30 }];

const chip = (id: string, type: PivotChipType): PivotChipData => ({
  id,
  title: id,
  type,
});
const measure = (id: string) => chip(id, PivotChipType.Measure);
const dimension = (id: string) => chip(id, PivotChipType.Dimension);

function leafAccessorKeys(defs: ColumnDef<PivotDataRow>[]): string[] {
  return defs.flatMap((def) =>
    "columns" in def && def.columns
      ? leafAccessorKeys(def.columns)
      : [(def as { accessorKey?: string }).accessorKey ?? def.id ?? ""],
  );
}

describe("measures on rows", () => {
  describe("getMeasureRows", () => {
    it("builds one row per measure from the totals-row response", () => {
      const rows = getMeasureRows(
        config(),
        COLUMN_AXES,
        TOTALS_ROW_RESPONSE,
        GLOBAL_TOTALS_RESPONSE,
      );
      expect(rows).toEqual([
        {
          [PIVOT_ROW_HEADER_KEY]: "revenue",
          [PIVOT_ROW_MEASURE_KEY]: "revenue",
          [PIVOT_ROW_TOTAL_KEY]: 300,
          c0v0m0: 100,
          c0v1m0: 200,
        },
        {
          [PIVOT_ROW_HEADER_KEY]: "orders",
          [PIVOT_ROW_MEASURE_KEY]: "orders",
          [PIVOT_ROW_TOTAL_KEY]: 30,
          c0v0m0: 10,
          c0v1m0: 20,
        },
      ]);
    });

    it("puts the comparison companions in the second and third slots", () => {
      const rows = getMeasureRows(
        config({
          measureNames: [
            "revenue",
            `revenue${COMPARISON_DELTA}`,
            `revenue${COMPARISON_PERCENT}`,
          ],
          enableComparison: true,
        }),
        COLUMN_AXES,
        [
          {
            ts_rill_TIME_GRAIN_MONTH: MONTHS[0],
            revenue: 100,
            [`revenue${COMPARISON_DELTA}`]: 5,
            [`revenue${COMPARISON_PERCENT}`]: 0.05,
          },
        ],
        [
          {
            revenue: 300,
            [`revenue${COMPARISON_DELTA}`]: 15,
            [`revenue${COMPARISON_PERCENT}`]: 0.1,
          },
        ],
      );
      expect(rows).toEqual([
        {
          [PIVOT_ROW_HEADER_KEY]: "revenue",
          [PIVOT_ROW_MEASURE_KEY]: "revenue",
          [PIVOT_ROW_TOTAL_KEY]: 300,
          [`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`]: 15,
          [`${PIVOT_ROW_TOTAL_KEY}${COMPARISON_PERCENT}`]: 0.1,
          c0v0m0: 100,
          c0v0m1: 5,
          c0v0m2: 0.05,
        },
      ]);
    });

    it("has a single cell per measure without column dimensions", () => {
      const rows = getMeasureRows(
        config({ colDimensionNames: [] }),
        {},
        [{ revenue: 300, orders: 30 }],
        [{ revenue: 300, orders: 30 }],
      );
      expect(rows[0]).toEqual({
        [PIVOT_ROW_HEADER_KEY]: "revenue",
        [PIVOT_ROW_MEASURE_KEY]: "revenue",
        [PIVOT_ROW_TOTAL_KEY]: 300,
        m0: 300,
      });
    });
  });

  describe("getColumnDefForPivot", () => {
    // The layout totals row: single-slot accessors for the column values
    const totals: PivotDataRow = { c0v0m0: 100, c0v1m0: 200, country: "Total" };

    it("folds the single value slot into the column headers", () => {
      const defs = getColumnDefForPivot(config(), COLUMN_AXES, totals);

      // The row header, the totals column, then one column per month
      expect(defs.map((def) => def.id ?? def.header)).toEqual([
        PIVOT_ROW_HEADER_KEY,
        "Total",
        "Jan 2024",
        "Feb 2024",
      ]);
      expect(defs[0].header).toBe("Measures > Country");
      expect(leafAccessorKeys(defs)).toEqual([
        PIVOT_ROW_HEADER_KEY,
        PIVOT_ROW_TOTAL_KEY,
        "c0v0m0",
        "c0v1m0",
      ]);
      // The folded leaf keeps the header's dimension path and marks its slot
      expect(defs[2].meta).toEqual({
        icon: undefined,
        rowMeasureSuffix: "",
        dimensionPath: { ts_rill_TIME_GRAIN_MONTH: MONTHS[0] },
      });
      expect(defs[1].meta?.isRowTotal).toBe(true);
    });

    it("keeps a header level for the comparison slots", () => {
      const defs = getColumnDefForPivot(
        config({
          measureNames: [
            "revenue",
            `revenue${COMPARISON_DELTA}`,
            `revenue${COMPARISON_PERCENT}`,
            "orders",
            `orders${COMPARISON_DELTA}`,
            `orders${COMPARISON_PERCENT}`,
          ],
          enableComparison: true,
        }),
        COLUMN_AXES,
        { c0v0m0: 1, c0v0m1: 1, c0v0m2: 1, c0v1m0: 1, c0v1m1: 1, c0v1m2: 1 },
      );

      // The row header nests under the column dimension's group, like the data
      expect(defs[0].id).toBe("ts_rill_TIME_GRAIN_MONTH");
      const monthGroup = defs[2] as {
        header: string;
        columns: ColumnDef<PivotDataRow>[];
      };
      expect(monthGroup.header).toBe("Jan 2024");
      expect(monthGroup.columns.map((leaf) => leaf.header)).toEqual([
        "Value",
        "Δ",
        "Δ %",
      ]);
      expect(leafAccessorKeys([monthGroup])).toEqual([
        "c0v0m0",
        "c0v0m1",
        "c0v0m2",
      ]);
      expect(leafAccessorKeys([defs[1]])).toEqual([
        PIVOT_ROW_TOTAL_KEY,
        `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`,
        `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_PERCENT}`,
      ]);
    });

    it("names the row levels in their order when the measures are last", () => {
      const defs = getColumnDefForPivot(
        config({ measuresLast: true }),
        COLUMN_AXES,
        totals,
      );
      expect(defs[0].header).toBe("Country > Measures");
      // The value slots are those of the measures-first layout
      expect(leafAccessorKeys(defs)).toEqual([
        PIVOT_ROW_HEADER_KEY,
        PIVOT_ROW_TOTAL_KEY,
        "c0v0m0",
        "c0v1m0",
      ]);
    });

    it("labels the totals once, on the outermost header row", () => {
      // The comparison slots keep their header row, so the label sits on the group above them
      const comparing = getColumnDefForPivot(
        config({
          measureNames: [
            "revenue",
            `revenue${COMPARISON_DELTA}`,
            `revenue${COMPARISON_PERCENT}`,
          ],
          enableComparison: true,
        }),
        COLUMN_AXES,
        { c0v0m0: 1, c0v0m1: 1, c0v0m2: 1 },
      );
      expect(comparing[1].header).toBe("Total");

      // With two column dimensions the folded leaf sits below a labeled group and stays blank
      const nested = getColumnDefForPivot(
        config({ colDimensionNames: ["region", "ts_rill_TIME_GRAIN_MONTH"] }),
        { region: ["EU"], ...COLUMN_AXES },
        { c0v0_c1v0m0: 1, c0v0_c1v1m0: 2 },
      );
      const totals = nested[1] as {
        header: string;
        columns: ColumnDef<PivotDataRow>[];
      };
      expect(totals.header).toBe("Total");
      expect(totals.columns.map((leaf) => leaf.header)).toEqual(["\u00A0"]);
      expect(leafAccessorKeys([totals])).toEqual([PIVOT_ROW_TOTAL_KEY]);

      // A column value that reads "Total" itself gives the totals the longer label
      const clash = getColumnDefForPivot(
        config({ colDimensionNames: ["region"] }),
        { region: ["Total", "EU"] },
        { c0v0m0: 1, c0v1m0: 2 },
      );
      expect(clash.map((def) => def.header)).toEqual([
        "Measures > Country",
        "Grand Total",
        "Total",
        "EU",
      ]);
    });

    it("has no totals column without column dimensions", () => {
      const defs = getColumnDefForPivot(
        config({ colDimensionNames: [] }),
        {},
        { m0: 300 },
      );
      expect(leafAccessorKeys(defs)).toEqual([PIVOT_ROW_HEADER_KEY, "m0"]);
    });
  });

  describe("row paths and sorting", () => {
    const tableData: PivotDataRow[] = [
      {
        [PIVOT_ROW_HEADER_KEY]: "revenue",
        [PIVOT_ROW_MEASURE_KEY]: "revenue",
        subRows: [
          {
            [PIVOT_ROW_HEADER_KEY]: "US",
            [PIVOT_ROW_MEASURE_KEY]: "revenue",
            country: "US",
          },
        ],
      },
    ];

    it("filters a cell by the dimensions below the measure level", () => {
      const filter = getFiltersForCell(
        config(),
        buildExpandKey([PIVOT_ROW_HEADER_KEY, "country"], ["revenue", "US"]),
        "c0v1m0",
        COLUMN_AXES,
        tableData,
      );
      const inExpressions = (filter.filters as V1Expression).cond?.exprs ?? [];
      expect(inExpressions).toHaveLength(1);
      expect(inExpressions[0].cond?.exprs?.[0].ident).toBe("country");
      expect(inExpressions[0].cond?.exprs?.[1].val).toBe("US");
      // The column value narrows the time range to its month, which ends with
      // the selected range
      expect(filter.timeRange).toEqual({
        start: MONTHS[1],
        end: "2024-03-01T00:00:00Z",
      });
    });

    it("does not filter a measure row by any dimension", () => {
      const filter = getFiltersForCell(
        config(),
        buildExpandKey([PIVOT_ROW_HEADER_KEY], ["revenue"]),
        PIVOT_ROW_HEADER_KEY,
        COLUMN_AXES,
        tableData,
      );
      expect(filter.filters).toBeUndefined();
    });

    it("sorts a measure's rows by its total through the totals key", () => {
      const groupConfig = config({
        measureNames: ["revenue", `revenue${COMPARISON_DELTA}`],
        pivot: {
          ...config().pivot,
          sorting: [
            { id: `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`, desc: true },
          ],
        },
      });
      expect(
        getSortForAccessor("country", groupConfig, COLUMN_AXES).sortPivotBy,
      ).toEqual([{ desc: true, name: `revenue${COMPARISON_DELTA}` }]);
    });

    it("sorts by the row header through the anchor dimension", () => {
      const sorted = config({
        pivot: {
          ...config().pivot,
          sorting: [{ id: PIVOT_ROW_HEADER_KEY, desc: false }],
        },
      });
      expect(
        getSortForAccessor("country", sorted, COLUMN_AXES).sortPivotBy,
      ).toEqual([{ desc: false, name: "country" }]);
    });
  });

  describe("state helpers", () => {
    it("moves the whole measure axis into the rows", () => {
      const placed = placePivotRows(
        [measure("revenue"), dimension("country")],
        [dimension("city"), measure("orders")],
      );
      expect(placed.rows.map((c) => c.id)).toEqual([
        "revenue",
        "orders",
        "country",
      ]);
      expect(placed.columns.map((c) => c.id)).toEqual(["city"]);
    });

    it("leaves the columns alone when the rows hold only dimensions", () => {
      const columns = [measure("orders")];
      const placed = placePivotRows([dimension("country")], columns);
      expect(placed.rows.map((c) => c.id)).toEqual(["country"]);
      expect(placed.columns).toBe(columns);
    });

    it("moves the whole measure axis back into the columns", () => {
      const placed = placePivotColumns(
        [dimension("city"), measure("orders")],
        [measure("revenue"), dimension("country")],
      );
      expect(placed.columns.map((c) => c.id)).toEqual([
        "city",
        "orders",
        "revenue",
      ]);
      expect(placed.rows.map((c) => c.id)).toEqual(["country"]);
    });

    it("counts the measures of both zones for the comparison limit", () => {
      const chips = (count: number) =>
        Array.from({ length: count }, (_, i) => measure(`m${i}`));
      const state = {
        columns: chips(15),
        rows: [...chips(10), dimension("country")],
      } as PivotState;
      expect(canEnablePivotComparison(state, "2024-01-01T00:00:00Z")).toBe(
        false,
      );
    });

    it("keeps the measures after the row dimensions when the rows start with one", () => {
      const placed = placePivotRows(
        [dimension("country"), measure("revenue")],
        [dimension("city"), measure("orders")],
      );
      expect(placed.rows.map((c) => c.id)).toEqual([
        "country",
        "revenue",
        "orders",
      ]);
      expect(placed.columns.map((c) => c.id)).toEqual(["city"]);
      // A measure dropped between the dimensions joins the block after them
      expect(
        placePivotRows(
          [dimension("country"), measure("revenue"), dimension("city")],
          [],
        ).rows.map((c) => c.id),
      ).toEqual(["country", "city", "revenue"]);
    });

    it("moves the measures to the end of the rows a measure was dragged to", () => {
      const ids = (rows: PivotChipData[]) => rows.map((c) => c.id);
      const first = [
        measure("revenue"),
        measure("orders"),
        dimension("country"),
      ];
      const last = [
        dimension("country"),
        measure("revenue"),
        measure("orders"),
      ];
      // One measure of the block moved to the other end of the dimensions
      const split = [
        measure("orders"),
        dimension("country"),
        measure("revenue"),
      ];

      expect(ids(placePivotRows(split, [], first).rows)).toEqual([
        "country",
        "orders",
        "revenue",
      ]);
      expect(ids(placePivotRows(split, [], last).rows)).toEqual([
        "orders",
        "revenue",
        "country",
      ]);
      // Without a previous block, the measures go first
      expect(ids(placePivotRows(split, []).rows)).toEqual([
        "orders",
        "revenue",
        "country",
      ]);
    });

    it("adds a field to the rows on its side of the measures", () => {
      const ids = (rows: PivotChipData[]) => rows.map((c) => c.id);
      const last = [dimension("country"), measure("revenue")];
      expect(ids(addPivotRowChips(last, [], [measure("orders")]))).toEqual([
        "country",
        "revenue",
        "orders",
      ]);
      expect(ids(addPivotRowChips(last, [], [dimension("city")]))).toEqual([
        "country",
        "city",
        "revenue",
      ]);
      expect(
        ids(
          addPivotRowChips(
            [measure("revenue"), dimension("country")],
            [],
            [measure("orders"), dimension("city")],
          ),
        ),
      ).toEqual(["revenue", "orders", "country", "city"]);
      // Without measures in the rows, a measure goes in front, as the outermost level
      expect(
        ids(addPivotRowChips([dimension("country")], [], [measure("orders")])),
      ).toEqual(["orders", "country"]);
      // A field placed in the other zone is skipped
      expect(
        ids(addPivotRowChips(last, [dimension("city")], [dimension("city")])),
      ).toEqual(["country", "revenue"]);
    });

    it("lists the measure level after the row dimensions when it comes last", () => {
      expect(
        getPivotRowLevels([
          dimension("country"),
          measure("revenue"),
          measure("orders"),
        ]),
      ).toEqual([
        dimension("country"),
        { id: PIVOT_ROW_HEADER_KEY, type: PivotChipType.Measure },
      ]);
    });

    it("keys the cache by the layout", () => {
      expect(getPivotConfigKey(config())).not.toEqual(
        getPivotConfigKey(config({ measuresOnRows: false })),
      );
      expect(getPivotConfigKey(config())).not.toEqual(
        getPivotConfigKey(config({ measuresLast: true })),
      );
    });
  });
});
