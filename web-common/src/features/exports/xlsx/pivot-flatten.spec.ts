import type {
  PivotDataRow,
  PivotDataState,
  PivotDataStoreConfig,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { buildExpandKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import { getColumnDefForPivot } from "@rilldata/web-common/features/dashboards/pivot/pivot-column-definition";
import {
  LOADING_CELL,
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { WorkbookColumnType } from "@rilldata/web-common/proto/gen/rill/runtime/v1/workbook_pb";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import { describe, expect, it } from "vitest";
import { flattenPivotData, leafColumns, visibleRows } from "./pivot-flatten";

function config(
  overrides: Partial<PivotDataStoreConfig>,
): PivotDataStoreConfig {
  return {
    measureNames: ["impressions", "ctr"],
    rowDimensionNames: ["country"],
    colDimensionNames: [],
    allMeasures: [
      {
        name: "impressions",
        displayName: "Impressions",
        formatPreset: "humanize",
      },
      { name: "ctr", displayName: "CTR", formatPreset: "percentage" },
    ],
    allDimensions: [{ name: "country", displayName: "Country" }],
    whereFilter: { cond: { op: "OPERATION_AND", exprs: [] } },
    pivot: {
      columns: [],
      rows: [],
      expanded: {},
      sorting: [],
      columnPage: 1,
      rowPage: 1,
      enableComparison: false,
      tableMode: "nest",
      color: "",
      showTotalsRow: false,
      totalsRowPosition: "top",
    } as unknown as PivotDataStoreConfig["pivot"],
    time: {
      timeStart: undefined,
      timeEnd: undefined,
      timeZone: "UTC",
      timeDimension: "timestamp",
    },
    enableComparison: false,
    comparisonTime: undefined,
    searchText: undefined,
    isFlat: false,
    ...overrides,
  };
}

function state(
  columnDef: ColumnDef<PivotDataRow>[],
  data: PivotDataRow[],
  extra: Partial<PivotDataState> = {},
): PivotDataState {
  return {
    isFetching: false,
    data,
    columnDef,
    assembled: true,
    totalColumns: columnDef.length,
    ...extra,
  };
}

describe("leafColumns", () => {
  it("folds group headers into the leaf header and skips groups without one", () => {
    // Two column dimensions: the row-totals group is labeled on its top level only.
    const defs = [
      { id: "country", accessorFn: () => null, header: "Country" },
      {
        id: "os",
        header: "Total",
        columns: [
          {
            id: "device",
            header: "",
            columns: [{ accessorKey: "impressions", header: "Impressions" }],
          },
        ],
      },
      {
        header: "Mobile",
        columns: [
          {
            header: "Android",
            columns: [{ accessorKey: "c0v0_c1v0m0", header: "Impressions" }],
          },
        ],
      },
    ] as ColumnDef<PivotDataRow>[];

    expect(leafColumns(defs)).toStrictEqual([
      {
        key: "country",
        groups: [],
        header: "Country",
        measure: undefined,
        formattedMeasure: undefined,
      },
      {
        key: "impressions",
        groups: ["Total"],
        header: "Impressions",
        measure: undefined,
        formattedMeasure: undefined,
      },
      {
        key: "c0v0_c1v0m0",
        groups: ["Mobile", "Android"],
        header: "Impressions",
        measure: undefined,
        formattedMeasure: undefined,
      },
    ]);
  });
});

describe("visibleRows", () => {
  // Nested rows keep every depth's value under the first row dimension.
  const dims = ["country", "state"];
  const rows: PivotDataRow[] = [
    {
      country: "US",
      subRows: [{ country: "CA-state" }, { country: SHOW_MORE_BUTTON }],
    },
    { country: "IN", subRows: [{ country: "KA" }] },
  ];

  it("includes sub-rows only under expanded rows and skips placeholders", () => {
    const result = visibleRows(
      rows,
      { expanded: { [buildExpandKey(["country"], ["US"])]: true } },
      dims,
    );
    expect(result.map((r) => [r.row.country, r.depth])).toStrictEqual([
      ["US", 0],
      ["CA-state", 1],
      ["IN", 0],
    ]);
  });

  it("includes rows the expand level opens unless closed by hand", () => {
    const result = visibleRows(
      rows,
      {
        expandLevel: 1,
        expanded: { [buildExpandKey(["country"], ["IN"])]: false },
      },
      dims,
    );
    expect(result.map((r) => [r.row.country, r.depth])).toStrictEqual([
      ["US", 0],
      ["CA-state", 1],
      ["IN", 0],
    ]);
  });

  it("lists the measure rows under every row of the last row dimension", () => {
    const withMeasures: PivotDataRow[] = [
      {
        country: "US",
        subRows: [
          {
            country: "CA-state",
            subRows: [{ country: "impressions" }, { country: "ctr" }],
          },
        ],
      },
    ];
    const result = visibleRows(
      withMeasures,
      { expandLevel: 1, expanded: {} },
      dims,
      2,
    );
    expect(result.map((r) => [r.row.country, r.depth])).toStrictEqual([
      ["US", 0],
      ["CA-state", 1],
      ["impressions", 2],
      ["ctr", 2],
    ]);
  });
});

describe("flattenPivotData", () => {
  const defs = [
    { id: "country", accessorFn: () => null, header: "Country" },
    { accessorKey: "impressions", header: "Impressions" },
    { accessorKey: "ctr", header: "CTR" },
    { accessorKey: "impressions__delta_rel", header: "Impressions Δ%" },
  ] as ColumnDef<PivotDataRow>[];

  it("types measures by their format and keeps the totals row apart from the rows", () => {
    const table = flattenPivotData(
      state(
        defs,
        [
          {
            country: "US",
            impressions: 10,
            ctr: 0.5,
            impressions__delta_rel: 0.1,
          },
        ],
        {
          totalsRowData: {
            impressions: 10,
            ctr: 0.5,
            impressions__delta_rel: 0.1,
          },
        },
      ),
      config({
        pivot: {
          expanded: {},
          showTotalsRow: true,
          totalsRowPosition: "bottom",
        } as unknown as PivotDataStoreConfig["pivot"],
      }),
    );
    expect(
      table.columns.map((c) => [c.name, c.type, c.numberFormat]),
    ).toStrictEqual([
      ["country", WorkbookColumnType.STRING, undefined],
      ["impressions", WorkbookColumnType.NUMBER, "#,##0"],
      ["ctr", WorkbookColumnType.NUMBER, "0.0%"],
      ["impressions__delta_rel", WorkbookColumnType.NUMBER, "0.0%"],
    ]);
    // A comparison column's own header leans on the column beside it; the sheet names the measure.
    expect(table.columns[3].displayName).toBe("Impressions % change");
    expect(table.rows).toStrictEqual([["US", 10, 0.5, 0.1]]);
    expect(table.totals).toStrictEqual(["Total", 10, 0.5, 0.1]);
    expect(table.totalsLast).toBe(true);
  });

  it("types the measure cells under column dimensions by the measure the column shows", () => {
    // Under a column dimension the cell keys ("c0v0m0") no longer name the measure; the leaf's `name` does.
    const nestedDefs = [
      { id: "country", accessorFn: () => null, header: "Country" },
      {
        header: "Mobile",
        columns: [
          { accessorKey: "c0v0m0", header: "Impressions", name: "impressions" },
          {
            accessorKey: "c0v0m1",
            header: "Δ",
            name: "impressions__delta_abs",
          },
          { accessorKey: "c0v0m2", header: "CTR", name: "ctr" },
        ],
      },
    ] as unknown as ColumnDef<PivotDataRow>[];
    const table = flattenPivotData(
      state(nestedDefs, [
        { country: "US", c0v0m0: 117.50599999999999, c0v0m1: -3, c0v0m2: 0.5 },
      ]),
      config({ colDimensionNames: ["device"] }),
    );
    expect(
      table.columns.map((c) => [c.name, c.displayName, c.type, c.numberFormat]),
    ).toStrictEqual([
      ["country", "Country", WorkbookColumnType.STRING, undefined],
      // The column's values size its decimals, as they do for chart columns.
      ["c0v0m0", "Mobile / Impressions", WorkbookColumnType.NUMBER, "#,##0.00"],
      [
        "c0v0m1",
        "Mobile / Impressions change",
        WorkbookColumnType.NUMBER,
        "#,##0",
      ],
      ["c0v0m2", "Mobile / CTR", WorkbookColumnType.NUMBER, "0.0%"],
    ]);
    expect(table.rows).toStrictEqual([["US", 117.50599999999999, -3, 0.5]]);
    expect(table.totals).toBeUndefined();
  });

  it("applies a measure's conditional formatting to its value columns only", () => {
    // As on the dashboard, the columns that show a measure's values carry its
    // formatting in their meta; comparison columns and the row totals don't.
    const formatted = (measureName: string, isRowTotal = false) => ({
      measureName,
      conditionalFormat: { mode: "heatmap", scheme: "greens" },
      isRowTotal,
    });
    const nestedDefs = [
      { id: "country", accessorFn: () => null, header: "Country" },
      ...["Mobile", "Desktop"].map((device, v) => ({
        header: device,
        columns: [
          {
            accessorKey: `c0v${v}m0`,
            header: "Impressions",
            name: "impressions",
            meta: formatted("impressions"),
          },
          {
            accessorKey: `c0v${v}m1`,
            header: "Δ",
            name: "impressions__delta_abs",
            meta: { measureName: "impressions" },
          },
        ],
      })),
      {
        header: "",
        columns: [
          {
            accessorKey: "impressions",
            header: "Impressions",
            name: "impressions",
            meta: formatted("impressions", true),
          },
        ],
      },
    ] as unknown as ColumnDef<PivotDataRow>[];
    const table = flattenPivotData(
      state(nestedDefs, [
        { country: "US", c0v0m0: 1, c0v0m1: 0, c0v1m0: 2, impressions: 3 },
      ]),
      config({
        colDimensionNames: ["device"],
        pivot: {
          expanded: {},
          measureFormatting: {
            impressions: { mode: "heatmap", scheme: "greens" },
            ctr: {
              mode: "rules",
              rules: [{ operator: "gt", value: 0.5, color: "positive" }],
            },
          },
        } as unknown as PivotDataStoreConfig["pivot"],
      }),
    );
    // The CTR has formatting but no columns in the table, so it gets no format.
    // The domain spans the value columns, not the row totals.
    expect(table.conditionalFormats).toEqual([
      {
        columns: ["c0v0m0", "c0v1m0"],
        format: {
          colorScale: {
            minColor: "#f7fcf5",
            midColor: "#74c476",
            maxColor: "#00441b",
          },
        },
        domain: { min: 1, max: 2 },
      },
    ]);
  });

  it("takes a nested pivot's color domain from its leaf rows, as the dashboard does", () => {
    const barDefs = [
      { id: "country", accessorFn: () => null, header: "Country" },
      {
        accessorKey: "impressions",
        header: "Impressions",
        name: "impressions",
        meta: {
          measureName: "impressions",
          conditionalFormat: { mode: "data_bar", scheme: "blues" },
        },
      },
    ] as unknown as ColumnDef<PivotDataRow>[];
    const barConfig = config({
      rowDimensionNames: ["country", "city"],
      pivot: {
        expanded: { "0": true },
        measureFormatting: {
          impressions: { mode: "data_bar", scheme: "blues" },
        },
      } as unknown as PivotDataStoreConfig["pivot"],
    });
    const domain = (data: PivotDataRow[]) =>
      flattenPivotData(state(barDefs, data), barConfig).conditionalFormats?.[0]
        .domain;

    // The subtotals of the expanded and the collapsed country are left out.
    expect(
      domain([
        {
          country: "US",
          impressions: 1000000,
          subRows: [
            { country: "NY", impressions: 52000 },
            { country: "SF", impressions: -48000 },
          ],
        },
        {
          country: "CA",
          impressions: 900000,
          subRows: [{ country: LOADING_CELL }],
        },
      ]),
    ).toEqual({ min: -48000, max: 52000 });
    // Without loaded leaf rows, the parent rows set it.
    expect(
      domain([
        {
          country: "US",
          impressions: 1000000,
          subRows: [{ country: LOADING_CELL }],
        },
        {
          country: "CA",
          impressions: 900000,
          subRows: [{ country: LOADING_CELL }],
        },
      ]),
    ).toEqual({ min: 900000, max: 1000000 });
  });

  it("names the row-totals columns like the pivot's own header does", () => {
    const pivotConfig = config({
      colDimensionNames: ["device"],
      allDimensions: [
        { name: "country", displayName: "Country" },
        { name: "device", displayName: "Device" },
      ],
    });
    const table = flattenPivotData(
      state(
        getColumnDefForPivot(
          pivotConfig,
          { device: ["Mobile"] },
          { impressions: 10, ctr: 0.5, c0v0m0: 10, c0v0m1: 0.5 },
        ),
        [{ country: "US", impressions: 10, ctr: 0.5, c0v0m0: 10, c0v0m1: 0.5 }],
      ),
      pivotConfig,
    );
    expect(table.columns.map((c) => c.displayName)).toStrictEqual([
      "Device / Country",
      "Total / Impressions",
      "Total / CTR",
      "Mobile / Impressions",
      "Mobile / CTR",
    ]);
  });

  it("exports measures on rows with their labels in the row header and number columns", () => {
    const rowsConfig = config({
      measuresOnRows: true,
      colDimensionNames: ["device"],
      pivot: {
        expanded: {},
        measureFormatting: {
          impressions: { mode: "heatmap", scheme: "greens" },
        },
      } as unknown as PivotDataStoreConfig["pivot"],
    });
    const measureRow = (
      measure: string,
      total: number,
      cells: [number, number],
    ): PivotDataRow => ({
      country: measure,
      [PIVOT_ROW_HEADER_KEY]: measure,
      [PIVOT_ROW_MEASURE_KEY]: measure,
      [PIVOT_ROW_TOTAL_KEY]: total,
      c0v0m0: cells[0],
      c0v1m0: cells[1],
    });
    const table = flattenPivotData(
      state(
        getColumnDefForPivot(
          rowsConfig,
          { device: ["Mobile", "Desktop"] },
          { c0v0m0: 1, c0v1m0: 1 },
        ),
        [
          {
            country: "US",
            [PIVOT_ROW_HEADER_KEY]: "US",
            subRows: [
              measureRow("impressions", 30, [10, 20]),
              measureRow("ctr", 0.25, [0.2, 0.3]),
            ],
          },
        ],
      ),
      rowsConfig,
    );

    // The rows of the last row dimension show their measure rows without being expanded, as in the table.
    // The measure rows show the measures' labels, and the dimension rows above them their values alone.
    expect(table.rows).toStrictEqual([
      ["US", null, null, null],
      ["Impressions", 30, 10, 20],
      ["CTR", 0.25, 0.2, 0.3],
    ]);
    // A value column holds a different measure in every row, so it is a number column without a measure's format.
    expect(
      table.columns.map(({ name, displayName, type }) => ({
        name,
        displayName,
        type,
      })),
    ).toStrictEqual([
      {
        name: PIVOT_ROW_HEADER_KEY,
        displayName: "Country > Measures",
        type: WorkbookColumnType.STRING,
      },
      {
        name: PIVOT_ROW_TOTAL_KEY,
        displayName: "Total",
        type: WorkbookColumnType.NUMBER,
      },
      {
        name: "c0v0m0",
        displayName: "Mobile",
        type: WorkbookColumnType.NUMBER,
      },
      {
        name: "c0v1m0",
        displayName: "Desktop",
        type: WorkbookColumnType.NUMBER,
      },
    ]);
    // Conditional formats color a measure's columns, and here the measures are rows.
    expect(table.conditionalFormats).toEqual([]);
    expect(table.totals).toBeUndefined();
  });

  it("labels nested time row headers and types flat time columns", () => {
    const nested = flattenPivotData(
      state(defs.slice(0, 2), [
        {
          country: "US",
          impressions: 10,
          subRows: [{ country: "2026-03-01T00:00:00Z", impressions: 4 }],
        },
      ]),
      config({
        rowDimensionNames: ["country", "timestamp_rill_TIME_GRAIN_MONTH"],
        pivot: { expanded: true } as unknown as PivotDataStoreConfig["pivot"],
      }),
    );
    expect(nested.rows).toStrictEqual([
      ["US", 10],
      ["Mar 2026", 4],
    ]);

    const flat = flattenPivotData(
      state(
        [
          {
            id: "timestamp_rill_TIME_GRAIN_DAY",
            accessorFn: () => null,
            header: "Day",
          },
          { accessorKey: "impressions", header: "Impressions" },
        ] as ColumnDef<PivotDataRow>[],
        [
          {
            timestamp_rill_TIME_GRAIN_DAY: "2026-03-01T00:00:00Z",
            impressions: 4,
          },
        ],
      ),
      config({
        isFlat: true,
        rowDimensionNames: ["timestamp_rill_TIME_GRAIN_DAY"],
        time: {
          timeStart: undefined,
          timeEnd: undefined,
          timeZone: "Asia/Kolkata",
          timeDimension: "timestamp",
        },
      }),
    );
    expect(flat.columns[0]).toStrictEqual({
      name: "timestamp_rill_TIME_GRAIN_DAY",
      displayName: "Day",
      type: WorkbookColumnType.DATE,
      numberFormat: "yyyy-mm-dd",
    });
    expect(flat.rows).toStrictEqual([["2026-03-01T05:30:00", 4]]);
  });
});
