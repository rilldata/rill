import { getColumnDefForPivot } from "@rilldata/web-common/features/dashboards/pivot/pivot-column-definition";
import {
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { buildExpandKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import { sliceColumnAxesDataForDef } from "@rilldata/web-common/features/dashboards/pivot/pivot-infinite-scroll";
import { createPivotBaseQueryPlan } from "@rilldata/web-common/features/dashboards/pivot/pivot-query-plan";
import { pivotHasMeasuresOnRows } from "@rilldata/web-common/features/dashboards/pivot/pivot-row-levels";
import {
  canSortPivotBy,
  toTableSorting,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-sorting";
import { getMeasureRows } from "@rilldata/web-common/features/dashboards/pivot/pivot-table-transformations";
import {
  canEnablePivotComparison,
  flattenPivotChips,
  getFilterForPivotTable,
  getFiltersForCell,
  getPivotConfigKey,
  getSortForAccessor,
  placePivotColumns,
  placePivotRows,
  splitPivotChips,
  unflattenPivotChips,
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
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
  AD_BIDS_PUBLISHER_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { convertPartialExploreStateToUrlParams } from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { convertURLSearchParamsToExploreState } from "@rilldata/web-common/features/dashboards/url-state/convertURLSearchParamsToExploreState";
import { DashboardState_ActivePage } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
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
      expect(defs[0].header).toBe("Country > Measures");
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
        "Country > Measures",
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
    // A country row with its measure rows, which store their measure under
    // the first row dimension as well (see toMeasureRows)
    const tableData: PivotDataRow[] = [
      {
        country: "US",
        [PIVOT_ROW_HEADER_KEY]: "US",
        subRows: [
          {
            country: "revenue",
            [PIVOT_ROW_HEADER_KEY]: "revenue",
            [PIVOT_ROW_MEASURE_KEY]: "revenue",
          },
        ],
      },
    ];

    it("filters a measure row's cell by the row dimensions above it", () => {
      const filter = getFiltersForCell(
        config(),
        buildExpandKey(["country", PIVOT_ROW_HEADER_KEY], ["US", "revenue"]),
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

    it("sorts by the first row dimension as by the row header", () => {
      const sorted = config({
        pivot: {
          ...config().pivot,
          sorting: [{ id: "country", desc: false }],
        },
      });
      expect(
        getSortForAccessor("country", sorted, COLUMN_AXES).sortPivotBy,
      ).toEqual([{ desc: false, name: "country" }]);
    });
  });

  describe("value-slot columns of a page", () => {
    const columnDefsForPage = (pageConfig: PivotDataStoreConfig) => {
      const measureCount = pageConfig.measureNames.length;
      const totals: PivotDataRow = {};
      MONTHS.forEach((_, v) => {
        for (let m = 0; m < measureCount; m++) totals[`c0v${v}m${m}`] = 1;
      });
      const page = sliceColumnAxesDataForDef(pageConfig, COLUMN_AXES, totals);
      // As the data store renders them: the slot columns the pages hold
      const defs = getColumnDefForPivot(
        pageConfig,
        page.axes,
        Object.fromEntries((page.columnKeys ?? []).map((key) => [key, null])),
      );
      return { page, leaves: leafAccessorKeys(defs) };
    };

    it("renders no comparison slots for measures without companions", () => {
      // Canvas requests no comparison companions for ad hoc measures, so the
      // totals' second and third cells under a month are other measures
      const { page, leaves } = columnDefsForPage(
        config({ enableComparison: true }),
      );
      expect(page.shownColumns).toBe(2);
      expect(page.totalColumns).toBe(2);
      expect(leaves.filter((key) => key.startsWith("c0v"))).toEqual([
        "c0v0m0",
        "c0v1m0",
      ]);
    });

    it("renders every slot when the first measure has companions", () => {
      const { page, leaves } = columnDefsForPage(
        config({
          enableComparison: true,
          measureNames: [
            "revenue",
            `revenue${COMPARISON_DELTA}`,
            `revenue${COMPARISON_PERCENT}`,
            "orders",
          ],
        }),
      );
      expect(page.shownColumns).toBe(6);
      expect(leaves.filter((key) => key.startsWith("c0v"))).toEqual([
        "c0v0m0",
        "c0v0m1",
        "c0v0m2",
        "c0v1m0",
        "c0v1m1",
        "c0v1m2",
      ]);
    });

    it("narrows a time anchor's cell query to the rows' buckets", () => {
      const days = ["2024-01-03T00:00:00.000Z", "2024-01-05T00:00:00.000Z"];
      const { timeFilters } = getFilterForPivotTable(
        config({
          rowDimensionNames: ["ts_rill_TIME_GRAIN_DAY"],
          colDimensionNames: ["country"],
        }),
        { country: ["US"] },
        { c0v0m0: 1, c0v0m1: 1 },
        days,
        "ts_rill_TIME_GRAIN_DAY",
      );
      expect(timeFilters).toContainEqual(
        expect.objectContaining({ timeStart: days[0], timeEnd: days[1] }),
      );
    });
  });

  describe("a comparison sort of an ad hoc first measure", () => {
    // Explore puts a new ad hoc measure first, with its comparison companions,
    // and every value column with measures on rows sorts by the first measure
    const delta = `profit${COMPARISON_DELTA}`;
    const adHocConfig = (colDimension: string) =>
      config({
        measureNames: [
          "profit",
          delta,
          `profit${COMPARISON_PERCENT}`,
          "revenue",
          `revenue${COMPARISON_DELTA}`,
          `revenue${COMPARISON_PERCENT}`,
        ],
        colDimensionNames: [colDimension],
        enableComparison: true,
        ephemeralMeasures: [
          { name: "profit", displayName: "Profit", expression: "revenue" },
        ],
        pivot: {
          ...config().pivot,
          enableComparison: true,
          sorting: [{ id: "c0v1m1", desc: true }],
        },
      });

    it("queries the ad hoc base with its comparison under a time column", () => {
      const plan = createPivotBaseQueryPlan(
        adHocConfig("ts_rill_TIME_GRAIN_MONTH"),
        COLUMN_AXES,
      );
      expect(plan.sortPivotBy).toEqual([{ desc: true, name: delta }]);
      // The time column narrows the time range, not the measure
      expect(plan.timeRange.start).toBe(MONTHS[1]);
      expect(plan.sortFilteredMeasureBody).toEqual([
        { name: "profit" },
        { name: delta },
      ]);
    });

    it("cannot sort under a dimension column, whose filter allows one measure", () => {
      const adHoc = adHocConfig("category");
      expect(canSortPivotBy("c0v1m1", adHoc)).toBe(false);
      // A spec measure's comparison resolves from the metrics view
      expect(
        canSortPivotBy("c0v1m1", { ...adHoc, ephemeralMeasures: [] }),
      ).toBe(true);
      expect(
        createPivotBaseQueryPlan(adHoc, { category: ["a", "b"] }).sortPivotBy,
      ).toEqual([]);

      // The Δ column offers no sort, the value column does
      const totals: PivotDataRow = { c0v0m0: 1, c0v0m1: 1, c0v0m2: 1 };
      const leaves = getColumnDefForPivot(
        adHoc,
        { category: ["a"] },
        totals,
      ).flatMap(function leavesOf(
        def: ColumnDef<PivotDataRow>,
      ): ColumnDef<PivotDataRow>[] {
        return "columns" in def && def.columns
          ? def.columns.flatMap(leavesOf)
          : [def];
      });
      const sortable = (key: string) =>
        leaves.find(
          (leaf) => (leaf as { accessorKey?: string }).accessorKey === key,
        )?.enableSorting;
      expect(sortable("c0v0m0")).toBeUndefined();
      expect(sortable("c0v0m1")).toBe(false);
    });
  });

  describe("a row-dimension sort through Explore links", () => {
    // The pivot a canvas `measures_on: rows` pivot carries to Explore with
    // "Go to Explore": its YAML's `sort_by` names the row dimension.
    const canvasPivot: PivotState = {
      ...config().pivot,
      rows: [
        dimension(AD_BIDS_PUBLISHER_DIMENSION),
        measure(AD_BIDS_IMPRESSIONS_MEASURE),
        measure(AD_BIDS_BID_PRICE_MEASURE),
      ],
      columns: [dimension(AD_BIDS_DOMAIN_DIMENSION)],
      sorting: [{ id: AD_BIDS_PUBLISHER_DIMENSION, desc: false }],
    };

    it("keeps the sort in the URL and sorts the row header by it", () => {
      const searchParams = convertPartialExploreStateToUrlParams(
        AD_BIDS_EXPLORE_INIT,
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
        { activePage: DashboardState_ActivePage.PIVOT, pivot: canvasPivot },
        undefined,
      );
      expect(searchParams.get("sort_by")).toBe(AD_BIDS_PUBLISHER_DIMENSION);
      expect(searchParams.get("sort_dir")).toBe("ASC");

      const { partialExploreState, errors } =
        convertURLSearchParamsToExploreState(
          searchParams,
          AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
          AD_BIDS_EXPLORE_INIT,
        );
      expect(errors).toEqual([]);
      const pivot = partialExploreState.pivot as PivotState;
      expect(pivot.rows.map((chip) => chip.id)).toEqual(
        canvasPivot.rows.map((chip) => chip.id),
      );
      expect(pivot.sorting).toEqual(canvasPivot.sorting);

      // The config Explore builds from the state (see getPivotConfig)
      const rows = splitPivotChips(pivot.rows);
      const exploreConfig = config({
        measureNames: rows.measure.map((chip) => chip.id),
        rowDimensionNames: rows.dimension.map((chip) => chip.id),
        colDimensionNames: [AD_BIDS_DOMAIN_DIMENSION],
        measuresOnRows: pivotHasMeasuresOnRows(pivot),
        pivot,
      });
      expect(
        createPivotBaseQueryPlan(exploreConfig, {
          [AD_BIDS_DOMAIN_DIMENSION]: ["google.com"],
        }).sortPivotBy,
      ).toEqual([{ desc: false, name: AD_BIDS_PUBLISHER_DIMENSION }]);
      // The header shows the sort's arrow
      expect(toTableSorting(pivot.sorting, exploreConfig)).toEqual([
        { id: PIVOT_ROW_HEADER_KEY, desc: false },
      ]);
    });
  });

  describe("state helpers", () => {
    it("moves the whole measure axis into the rows, after the row dimensions", () => {
      const placed = placePivotRows(
        [measure("revenue"), dimension("country")],
        [dimension("city"), measure("orders")],
      );
      expect(placed.rows.map((c) => c.id)).toEqual([
        "country",
        "revenue",
        "orders",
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

    it("restores the measures on rows after a flat table, with the measures added meanwhile", () => {
      const nestedRows = [
        dimension("country"),
        measure("revenue"),
        measure("orders"),
      ];
      const flat = flattenPivotChips(nestedRows, [dimension("month")]);
      // While flat, "margin" is added and "orders" removed
      const flatColumns = [
        ...flat.filter((chip) => chip.id !== "orders"),
        measure("margin"),
      ];

      expect(unflattenPivotChips(flatColumns, nestedRows)).toEqual({
        rows: [dimension("country"), measure("revenue"), measure("margin")],
        columns: [dimension("month")],
      });
    });

    it("restores the measures on columns after a flat table", () => {
      const flatColumns = [
        ...flattenPivotChips(
          [dimension("country")],
          [dimension("month"), measure("revenue")],
        ),
        measure("margin"),
      ];
      expect(unflattenPivotChips(flatColumns, [dimension("country")])).toEqual({
        rows: [dimension("country")],
        columns: [dimension("month"), measure("revenue"), measure("margin")],
      });
      // Without an earlier nested table, the dimensions become the rows
      expect(unflattenPivotChips(flatColumns, null)).toEqual({
        rows: [dimension("month"), dimension("country")],
        columns: [measure("revenue"), measure("margin")],
      });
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

    it("keys the cache by the layout", () => {
      expect(getPivotConfigKey(config())).not.toEqual(
        getPivotConfigKey(config({ measuresOnRows: false })),
      );
    });
  });
});
