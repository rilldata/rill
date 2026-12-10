import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { QueryClient } from "@tanstack/svelte-query";
import { get, readable } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  LOADING_CELL,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { buildExpandKey } from "./pivot-expand-keys";
import {
  DEFAULT_EXPAND_LEVEL_ROW_LIMIT,
  getExpandedRowKeys,
} from "./pivot-expand-level";
import {
  addExpandedDataToPivot,
  createSubTableCellQuery,
  getValuesForExpandedKey,
  queryExpandedRowMeasureValues,
} from "./pivot-expansion";
import { getAxisForDimensions } from "./pivot-queries";
import {
  type PivotDashboardContext,
  type PivotDataRow,
  type PivotDataStoreConfig,
} from "./types";

vi.mock("./pivot-queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./pivot-queries")>()),
  getAxisForDimensions: vi.fn(() => readable({ isFetching: true })),
}));

function getConfig(
  showTotalsRow: boolean,
  rowDimensionNames = ["publisher", "campaign"],
): PivotDataStoreConfig {
  return {
    measureNames: ["impressions"],
    rowDimensionNames,
    colDimensionNames: [],
    allMeasures: [],
    allDimensions: [],
    whereFilter: createAndExpression([]),
    pivot: {
      rows: [],
      columns: [],
      sorting: [],
      expanded: {},
      columnPage: 1,
      rowPage: 1,
      enableComparison: true,
      tableMode: "nest",
      activeCell: null,
      showTotalsColumn: true,
      showTotalsRow,
    },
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
  } as unknown as PivotDataStoreConfig;
}

describe("pivot expansion (value-based keys)", () => {
  it("fills the node matched by dimension value, regardless of totals row", () => {
    for (const showTotals of [false, true]) {
      const tableData: PivotDataRow[] = [
        { publisher: "A", subRows: [{ publisher: LOADING_CELL }] },
        { publisher: "B", subRows: [{ publisher: LOADING_CELL }] },
      ];

      addExpandedDataToPivot(
        getConfig(showTotals),
        tableData,
        ["publisher", "campaign"],
        {},
        [
          {
            isFetching: false,
            expandIndex: buildExpandKey(["publisher", "campaign"], ["B"]),
            rowDimensionValues: ["B"],
            totals: [{ campaign: "campaign-1", impressions: 10 }],
            data: [],
          },
        ],
      );

      // Row "A" is untouched; row "B" (matched by value, not position) is filled.
      expect(tableData[0].subRows?.[0]?.publisher).toBe(LOADING_CELL);
      expect(tableData[1].subRows?.[0]).toMatchObject({
        publisher: "campaign-1",
        campaign: "campaign-1",
        impressions: 10,
      });
    }
  });

  it("resolves a nested value path to the correct deep node", () => {
    const tableData: PivotDataRow[] = [
      {
        publisher: "A",
        subRows: [
          { publisher: "camp1", subRows: [{ publisher: LOADING_CELL }] },
        ],
      },
    ];

    addExpandedDataToPivot(
      getConfig(true, ["publisher", "campaign", "adgroup"]),
      tableData,
      ["publisher", "campaign", "adgroup"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(
            ["publisher", "campaign", "adgroup"],
            ["A", "camp1"],
          ),
          rowDimensionValues: ["A", "camp1"],
          totals: [{ adgroup: "ad-1", impressions: 5 }],
          data: [],
        },
      ],
    );

    expect(tableData[0].subRows?.[0]?.subRows?.[0]).toMatchObject({
      publisher: "ad-1",
      adgroup: "ad-1",
      impressions: 5,
    });
  });

  it("does nothing when the value path matches no row", () => {
    const tableData: PivotDataRow[] = [
      { publisher: "A", subRows: [{ publisher: LOADING_CELL }] },
    ];
    addExpandedDataToPivot(
      getConfig(false),
      tableData,
      ["publisher", "campaign"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(
            ["publisher", "campaign"],
            ["does-not-exist"],
          ),
          rowDimensionValues: ["does-not-exist"],
          totals: [{ campaign: "c", impressions: 1 }],
          data: [],
        },
      ],
    );
    expect(tableData[0].subRows?.[0]?.publisher).toBe(LOADING_CELL);
  });

  it("does not overwrite a matched ancestor when a deeper segment is missing", () => {
    const tableData: PivotDataRow[] = [
      {
        publisher: "A",
        subRows: [
          { publisher: "camp1", subRows: [{ publisher: LOADING_CELL }] },
        ],
      },
    ];
    const before = structuredClone(tableData);
    addExpandedDataToPivot(
      getConfig(false, ["publisher", "campaign", "adgroup", "ad"]),
      tableData,
      ["publisher", "campaign", "adgroup", "ad"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(
            ["publisher", "campaign", "adgroup"],
            ["A", "camp1", "missing"],
          ),
          rowDimensionValues: ["ad-1"],
          totals: [{ ad: "ad-1", impressions: 1 }],
          data: [],
        },
      ],
    );
    expect(tableData).toEqual(before);
  });

  it("does not confuse a null row with a literal '<NULL>' row", () => {
    const tableData: PivotDataRow[] = [
      { publisher: null, subRows: [{ publisher: LOADING_CELL }] },
      { publisher: "<NULL>", subRows: [{ publisher: LOADING_CELL }] },
    ];
    addExpandedDataToPivot(
      getConfig(false),
      tableData,
      ["publisher", "campaign"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(["publisher", "campaign"], ["<NULL>"]),
          rowDimensionValues: ["<NULL>"],
          totals: [{ campaign: "c", impressions: 1 }],
          data: [],
        },
      ],
    );
    expect(tableData[0].subRows?.[0]?.publisher).toBe(LOADING_CELL);
    expect(tableData[1].subRows?.[0]).toMatchObject({ campaign: "c" });
  });

  it("fills a parent before its child, whatever the expanded order", () => {
    // A child key can come first in `expanded`, e.g. after its parent was
    // collapsed and expanded again.
    const dims = ["publisher", "campaign", "adgroup"];
    const tableData: PivotDataRow[] = [
      { publisher: "A", subRows: [{ publisher: LOADING_CELL }] },
    ];

    addExpandedDataToPivot(getConfig(false, dims), tableData, dims, {}, [
      {
        isFetching: false,
        expandIndex: buildExpandKey(dims, ["A", "camp1"]),
        rowDimensionValues: ["ad-1"],
        totals: [{ adgroup: "ad-1", impressions: 5 }],
        data: [],
      },
      {
        isFetching: false,
        expandIndex: buildExpandKey(dims, ["A"]),
        rowDimensionValues: ["camp1"],
        totals: [{ campaign: "camp1", impressions: 5 }],
        data: [],
      },
    ]);

    expect(tableData[0].subRows?.[0]?.subRows?.[0]).toMatchObject({
      publisher: "ad-1",
      adgroup: "ad-1",
    });
  });

  it("ends a group that has more rows past the last limit step", () => {
    const tableData: PivotDataRow[] = [
      {
        publisher: "A",
        subRows: [{ publisher: LOADING_CELL }],
      },
    ];

    addExpandedDataToPivot(
      getConfig(true),
      tableData,
      ["publisher", "campaign"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(["publisher", "campaign"], ["A"]),
          rowDimensionValues: ["A"],
          totals: [{ campaign: "campaign-1", impressions: 10 }],
          data: [],
          hasMore: true,
          effectiveLimit: 100,
        },
      ],
    );

    expect(tableData[0].subRows?.at(-1)).toEqual({
      publisher: SHOW_MORE_BUTTON,
      __currentLimit: 100,
    });
  });

  it("does not end a group that has exactly the limit of rows", () => {
    const tableData: PivotDataRow[] = [
      {
        publisher: "A",
        subRows: [{ publisher: LOADING_CELL }],
      },
    ];

    addExpandedDataToPivot(
      getConfig(true),
      tableData,
      ["publisher", "campaign"],
      {},
      [
        {
          isFetching: false,
          expandIndex: buildExpandKey(["publisher", "campaign"], ["A"]),
          rowDimensionValues: ["A"],
          totals: [{ campaign: "campaign-1", impressions: 10 }],
          data: [],
          hasMore: false,
          effectiveLimit: 100,
        },
      ],
    );

    expect(tableData[0].subRows?.at(-1)).toMatchObject({
      campaign: "campaign-1",
    });
  });
});

describe("getValuesForExpandedKey", () => {
  const tableData: PivotDataRow[] = [
    {
      publisher: "A",
      subRows: [{ publisher: "camp1" }, { publisher: "camp2" }],
    },
    { publisher: "B", subRows: [{ publisher: "camp3" }] },
  ];

  it("returns the actual values along the matched path", () => {
    expect(
      getValuesForExpandedKey(
        tableData,
        ["publisher", "campaign"],
        buildExpandKey(["publisher", "campaign"], ["B"]),
      ),
    ).toEqual(["B"]);
    expect(
      getValuesForExpandedKey(
        tableData,
        ["publisher", "campaign"],
        buildExpandKey(["publisher", "campaign"], ["A", "camp2"]),
      ),
    ).toEqual(["A", "camp2"]);
  });

  it("stops at the deepest resolvable segment", () => {
    expect(
      getValuesForExpandedKey(
        tableData,
        ["publisher", "campaign"],
        buildExpandKey(["publisher", "campaign"], ["A", "missing"]),
      ),
    ).toEqual(["A"]);
  });

  it("does not match a row of a different dimension with the same value", () => {
    // Expanded while "publisher" was the first row dimension, then the
    // dimension was swapped for "domain", which has a row with the same value.
    expect(
      getValuesForExpandedKey(
        tableData,
        ["domain", "campaign"],
        buildExpandKey(["publisher"], ["A"]),
      ),
    ).toEqual([]);
  });
});

describe("queryExpandedRowMeasureValues", () => {
  const rowDimensionNames = ["publisher", "domain", "campaign"];
  // Rows are [publisher, domain, campaign], so A's children are domains.
  const tableData: PivotDataRow[] = [
    { publisher: "A", subRows: [{ publisher: "example.com" }] },
    { publisher: "", subRows: [{ publisher: "example.com" }] },
  ];

  // Queries the expanded rows the data store would: those in the table data.
  function queryExpanded(config: PivotDataStoreConfig) {
    return queryExpandedRowMeasureValues(
      {} as PivotDashboardContext,
      config,
      tableData,
      getExpandedRowKeys(config.pivot, rowDimensionNames, tableData),
      {},
      {},
    );
  }

  function query(expandedKey: string) {
    const config = getConfig(false, rowDimensionNames);
    config.pivot.expanded = { [expandedKey]: true };
    return queryExpanded(config);
  }

  beforeEach(() => {
    vi.mocked(getAxisForDimensions).mockClear();
  });

  it("queries the next dimension for a fully resolved key", () => {
    query(buildExpandKey(["publisher", "domain", "campaign"], ["A"]));
    expect(getAxisForDimensions).toHaveBeenCalledTimes(1);
    expect(vi.mocked(getAxisForDimensions).mock.calls[0][2]).toEqual([
      "domain",
    ]);
  });

  it("queries the next dimension for a top-level empty-string row", () => {
    query(buildExpandKey(["publisher", "domain", "campaign"], [""]));
    expect(getAxisForDimensions).toHaveBeenCalledTimes(1);
    expect(vi.mocked(getAxisForDimensions).mock.calls[0][2]).toEqual([
      "domain",
    ]);
  });

  it("opens rows down to the expand level, listing their top children", () => {
    const config = getConfig(false, rowDimensionNames);
    config.pivot.expandLevel = 2;
    // Closed by hand, so neither it nor its child is queried.
    config.pivot.expanded = {
      [buildExpandKey(["publisher"], [""])]: false,
    };
    queryExpanded(config);
    // Each query asks for one row past the limit to detect "Show more".
    expect(
      vi.mocked(getAxisForDimensions).mock.calls.map((c) => [c[2], c[7]]),
    ).toEqual([
      [["domain"], String(DEFAULT_EXPAND_LEVEL_ROW_LIMIT + 1)],
      [["campaign"], String(DEFAULT_EXPAND_LEVEL_ROW_LIMIT + 1)],
    ]);
  });

  it("lists the pivot's row limit of children under rows the level opens", () => {
    const config = getConfig(false, rowDimensionNames);
    config.pivot.expandLevel = 1;
    config.pivot.rowLimit = 10;
    queryExpanded(config);
    expect(
      vi.mocked(getAxisForDimensions).mock.calls.map((c) => [c[2], c[7]]),
    ).toEqual([
      [["domain"], "11"],
      [["domain"], "11"],
    ]);
  });

  it("does not query for a key that only partially resolves", () => {
    // Expanded as [publisher, campaign] before domain was inserted: "camp1"
    // no longer matches a row at depth 1, so only "A" resolves.
    query(buildExpandKey(["publisher", "campaign"], ["A", "camp1"]));
    expect(getAxisForDimensions).not.toHaveBeenCalled();
  });
});

describe("createSubTableCellQuery", () => {
  type AggregationRequest = { timeRange?: { start?: string; end?: string } };

  // A context whose runtime records each aggregation request and answers it
  // with the rows `respond` gives
  function context(
    requests: AggregationRequest[],
    respond: (request: AggregationRequest) => unknown[] = () => [],
  ): PivotDashboardContext {
    return {
      runtimeClient: {
        instanceId: "default",
        queryService: {
          metricsViewAggregation: (message: { toJson(): unknown }) => {
            const request = message.toJson() as AggregationRequest;
            requests.push(request);
            return Promise.resolve({
              toJson: () => ({ data: respond(request) }),
            });
          },
        },
      } as unknown as RuntimeClient,
      metricsViewName: readable("metrics_view"),
      queryClient: new QueryClient({
        defaultOptions: { queries: { retry: false } },
      }),
      enabled: readable(true),
    };
  }

  // An expanded row whose sub rows query came back empty, for example after
  // the filter or time range changed. There are no cells to fetch, and the row
  // filter would be an `IN` with no values, which the runtime rejects.
  it("skips the query for a row with no sub rows", () => {
    const requests: AggregationRequest[] = [];
    const config = { ...getConfig(false), colDimensionNames: ["country"] };

    const query = createSubTableCellQuery(
      context(requests),
      config,
      "campaign",
      { country: ["US"] },
      { c0v0m0: 10, impressions: 10 },
      [],
      createAndExpression([createInExpression("publisher", ["A"])]),
      [],
    );

    expect(get(query)).toBeNull();
    expect(requests).toHaveLength(0);
  });

  it("queries time rows far apart in groups that fit in the cell limit", async () => {
    // Days sorted by a measure, months apart: one query spanning them all
    // would return more cells than its limit with a full column page
    const day = "timestamp_rill_TIME_GRAIN_DAY";
    const days = [
      "2024-06-01T00:00:00.000Z",
      "2024-01-01T00:00:00.000Z",
      "2024-01-20T00:00:00.000Z",
    ];
    const requests: AggregationRequest[] = [];
    const ctx = context(requests, (request) => [
      { [day]: request.timeRange?.start, country: "US", impressions: 1 },
    ]);
    const config = {
      ...getConfig(false, ["publisher", day]),
      colDimensionNames: ["country"],
      measuresOnRows: true,
      time: {
        timeStart: "2024-01-01T00:00:00.000Z",
        timeEnd: "2025-01-01T00:00:00.000Z",
        timeZone: "UTC",
        timeDimension: "timestamp",
      },
    };

    const query = createSubTableCellQuery(
      ctx,
      config,
      day,
      { country: ["US"] },
      { c0v0m0: 10, impressions: 10 },
      days,
      createAndExpression([createInExpression("publisher", ["A"])]),
      [],
    );
    // Keep the queries subscribed while they fetch
    const unsubscribe = query.subscribe(() => {});
    await vi.waitFor(() => expect(get(query)?.data?.data).toHaveLength(2));
    const rows = get(query)?.data?.data;
    unsubscribe();

    expect(
      requests
        .map(({ timeRange }) => [timeRange?.start, timeRange?.end])
        .sort(),
    ).toEqual([
      ["2024-01-01T00:00:00Z", "2024-01-21T00:00:00Z"],
      ["2024-06-01T00:00:00Z", "2024-06-02T00:00:00Z"],
    ]);
    // The cells of both groups, in time order
    expect(rows?.map((row) => row[day])).toEqual([
      "2024-01-01T00:00:00Z",
      "2024-06-01T00:00:00Z",
    ]);
  });
});
