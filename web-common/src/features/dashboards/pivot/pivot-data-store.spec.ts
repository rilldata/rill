import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  type V1Expression,
  type V1MetricsViewAggregationDimension,
  type V1MetricsViewAggregationRequest,
  V1Operation,
  createQueryServiceMetricsViewAggregation,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { QueryClient } from "@tanstack/svelte-query";
import { derived, get, readable, writable } from "svelte/store";
import { describe, expect, it, vi } from "vitest";
import { PIVOT_ROW_HEADER_KEY } from "./pivot-constants";
import { createPivotDataStore } from "./pivot-data-store";
import { buildExpandKey } from "./pivot-expand-keys";
import type {
  PivotDashboardContext,
  PivotDataRow,
  PivotDataState,
  PivotDataStoreConfig,
} from "./types";

vi.mock("@rilldata/web-common/runtime-client", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@rilldata/web-common/runtime-client")
    >();
  return { ...actual, createQueryServiceMetricsViewAggregation: vi.fn() };
});

const ctx: PivotDashboardContext = {
  runtimeClient: {} as RuntimeClient,
  metricsViewName: readable("metrics_view"),
  queryClient: {} as QueryClient,
  enabled: readable(true),
};

// One publisher row by `domain` columns, with a single measure.
const config: PivotDataStoreConfig = {
  measureNames: ["impressions"],
  rowDimensionNames: ["publisher"],
  colDimensionNames: ["domain"],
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
};

// The values of an `IN` filter on `dimension` anywhere in the expression.
function valuesInFilter(
  expr: V1Expression | undefined,
  dimension: string,
): string[] | undefined {
  const [ident, ...values] = expr?.cond?.exprs ?? [];
  if (
    expr?.cond?.op === V1Operation.OPERATION_IN &&
    ident?.ident === dimension
  ) {
    return values.map((value) => value.val as string);
  }
  for (const child of expr?.cond?.exprs ?? []) {
    const found = valuesInFilter(child, dimension);
    if (found) return found;
  }
  return undefined;
}

// Answers every aggregation the store makes for a table whose `domain`
// dimension has `domainCount` values, honouring each request's filter on
// `domain` and its limit. The requests `isLoading` picks are still loading.
function mockAggregations(
  domainCount: number,
  isLoading: (request: V1MetricsViewAggregationRequest) => boolean = () =>
    false,
) {
  const domains = Array.from({ length: domainCount }, (_, i) => `d${i}`);
  vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementation(((
    _client: RuntimeClient,
    request: V1MetricsViewAggregationRequest,
  ) => {
    if (isLoading(request)) return readable({ isFetching: true });
    const dimensions = (request.dimensions ?? []).map((d) => d.name);
    const filteredDomains = valuesInFilter(request.where, "domain");
    const requestDomains = filteredDomains
      ? domains.filter((domain) => filteredDomains.includes(domain))
      : domains;
    let rows: Record<string, unknown>[];
    if (dimensions.length === 0) {
      rows = [{ impressions: domainCount }];
    } else if (dimensions.join() === "publisher") {
      rows = [{ publisher: "A", impressions: domainCount }];
    } else if (dimensions.join() === "domain") {
      rows = requestDomains.map((domain) => ({ domain, impressions: 1 }));
    } else {
      rows = requestDomains.map((domain) => ({
        domain,
        publisher: "A",
        impressions: 1,
      }));
    }
    const limit = Number(request.limit ?? rows.length);
    return readable({
      isFetching: false,
      isError: false,
      data: { data: rows.slice(0, limit) },
    });
  }) as unknown as typeof createQueryServiceMetricsViewAggregation);
}

describe("createPivotDataStore column truncation", () => {
  it("knows the total when a dimension has exactly the value limit", () => {
    // 100 domains fill the axis without passing its limit, so the total of
    // 100 columns is known even though only the first page is shown.
    mockAggregations(100);

    const state = get(createPivotDataStore(ctx, readable(config)));

    expect(state.columnTruncation).toEqual({ shown: 50, total: 100 });
  });

  it("leaves the total out when a dimension has more values than the limit", () => {
    mockAggregations(101);

    const state = get(createPivotDataStore(ctx, readable(config)));

    expect(state.columnTruncation).toEqual({ shown: 50, total: undefined });
  });
});

describe("createPivotDataStore while the measures move between rows and columns", () => {
  // Sorted by the first domain's impressions
  const onRows: PivotDataStoreConfig = {
    ...config,
    allMeasures: [{ name: "impressions" }],
    measuresOnRows: true,
    pivot: { ...config.pivot, sorting: [{ id: "c0v0m0", desc: true }] },
  };
  const onColumns: PivotDataStoreConfig = { ...onRows, measuresOnRows: false };
  // The row axis query lists the publishers, and the row totals query of a
  // measure sort filters them
  const isPublisherQuery = (
    request: V1MetricsViewAggregationRequest,
    filtered: boolean,
  ) =>
    request.dimensions?.map((d) => d.name).join() === "publisher" &&
    !!valuesInFilter(request.where, "publisher") === filtered;

  function switchLayout(
    from: PivotDataStoreConfig,
    to: PivotDataStoreConfig,
    reloadsRowTotals: boolean,
  ) {
    let loading = false;
    mockAggregations(
      2,
      (request) => loading && isPublisherQuery(request, reloadsRowTotals),
    );
    const configStore = writable(from);
    let state: PivotDataState | undefined;
    const unsubscribe = createPivotDataStore(ctx, configStore).subscribe(
      (next) => (state = next),
    );
    const lastTable = state!;
    loading = true;
    configStore.set(to);
    unsubscribe();
    expect(state?.isFetching).toBe(true);
    return { lastTable, loadingTable: state! };
  }

  it.each([
    ["rows to columns", onRows, onColumns],
    ["columns to rows", onColumns, onRows],
  ])(
    "keeps the last table while the row axis loads, from %s",
    (_, from, to) => {
      const { lastTable, loadingTable } = switchLayout(from, to, false);
      expect(loadingTable.columnDef).toBe(lastTable.columnDef);
      expect(loadingTable.data).toEqual(lastTable.data);
    },
  );

  it("shows the last rows without measure rows under the new columns", () => {
    // While the row totals load, the last table's rows go out with the new
    // table's column definitions, which read the classic rows
    const { lastTable, loadingTable } = switchLayout(onRows, onColumns, true);
    expect(loadingTable.columnDef).not.toBe(lastTable.columnDef);
    expect(loadingTable.data[0]).toMatchObject({ publisher: "A" });
    expect(loadingTable.data[0]).not.toHaveProperty(PIVOT_ROW_HEADER_KEY);
  });
});

it("reloads an expanded child after its parent's rows arrive for a new measure", () => {
  const rowDimensions = ["country", "device", "campaign"];
  const parentRows = writable<{
    isFetching: boolean;
    data?: { data: Record<string, unknown>[] };
  }>({ isFetching: true });
  vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementation(((
    _client: RuntimeClient,
    request: V1MetricsViewAggregationRequest,
  ) => {
    const dimension = request.dimensions?.[0]?.name;
    if (
      dimension === "device" &&
      request.measures?.some((measure) => measure.name === "clicks")
    ) {
      return parentRows;
    }
    const values: Record<string, string> = {
      country: "US",
      device: "Mobile",
      campaign: "campaign-1",
    };
    return readable({
      isFetching: false,
      data: {
        data: [
          {
            ...(dimension ? { [dimension]: values[dimension] } : {}),
            impressions: 10,
            clicks: 2,
          },
        ],
      },
    });
  }) as unknown as typeof createQueryServiceMetricsViewAggregation);

  const configStore = writable<PivotDataStoreConfig>({
    ...config,
    allMeasures: [{ name: "impressions" }, { name: "clicks" }],
    colDimensionNames: [],
    rowDimensionNames: rowDimensions,
    pivot: {
      ...config.pivot,
      expanded: {
        [buildExpandKey(rowDimensions, ["US"])]: true,
        [buildExpandKey(rowDimensions, ["US", "Mobile"])]: true,
      },
    },
  });
  let state: PivotDataState | undefined;
  const unsubscribe = createPivotDataStore(ctx, configStore).subscribe(
    (next) => (state = next),
  );
  const leaf = () => state?.data[0]?.subRows?.[0]?.subRows?.[0];
  const childQueries = () =>
    vi
      .mocked(createQueryServiceMetricsViewAggregation)
      .mock.calls.filter(
        ([, request]) =>
          request.dimensions?.[0]?.name === "campaign" &&
          request.measures?.some((measure) => measure.name === "clicks"),
      );

  try {
    expect(leaf()).toMatchObject({ country: "campaign-1", impressions: 10 });

    configStore.update((current) => ({
      ...current,
      measureNames: ["impressions", "clicks"],
    }));
    // The saved child key cannot resolve while its parent is still loading.
    expect(childQueries()).toHaveLength(0);

    parentRows.set({
      isFetching: false,
      data: { data: [{ device: "Mobile", impressions: 10, clicks: 2 }] },
    });

    expect(childQueries().length).toBeGreaterThan(0);
    expect(leaf()).toMatchObject({
      country: "campaign-1",
      impressions: 10,
      clicks: 2,
    });
  } finally {
    unsubscribe();
  }
});

it("queries the children of a level-opened row that a refresh puts in place of another", () => {
  const rowDimensions = ["country", "device", "campaign"];
  // Bumped to refetch the table's own queries, as a data refresh does.
  const refresh = writable(0);
  let device = "Mobile";
  const deviceRows = writable({
    isFetching: false,
    data: { data: [{ device, impressions: 10 }] },
  });
  vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementation(((
    _client: RuntimeClient,
    request: V1MetricsViewAggregationRequest,
  ) => {
    const dimension = request.dimensions?.[0]?.name;
    if (dimension === "device") return deviceRows;
    const values: Record<string, string> = {
      country: "US",
      campaign: `${device}-campaign`,
    };
    return derived(refresh, () => ({
      isFetching: false,
      data: {
        data: [
          {
            ...(dimension ? { [dimension]: values[dimension] } : {}),
            impressions: 10,
          },
        ],
      },
    }));
  }) as unknown as typeof createQueryServiceMetricsViewAggregation);

  const configStore = writable<PivotDataStoreConfig>({
    ...config,
    colDimensionNames: [],
    rowDimensionNames: rowDimensions,
    pivot: { ...config.pivot, expandLevel: 2 },
  });
  let state: PivotDataState | undefined;
  const unsubscribe = createPivotDataStore(ctx, configStore).subscribe(
    (next) => (state = next),
  );
  const leaf = () => state?.data[0]?.subRows?.[0]?.subRows?.[0];

  try {
    expect(leaf()).toMatchObject({ country: "Mobile-campaign" });

    // Rebuild the table from its cached expanded data, which already holds
    // both expanded rows, then swap the device under the same country.
    refresh.update((n) => n + 1);
    device = "Desktop";
    deviceRows.set({
      isFetching: false,
      data: { data: [{ device, impressions: 10 }] },
    });

    expect(leaf()).toMatchObject({ country: "Desktop-campaign" });
  } finally {
    unsubscribe();
  }
});

it("queries the children of only the expanded rows the table has shown", () => {
  const rowDimensions = ["country", "device"];
  // Live subscribers of each request, as TanStack counts a query's observers:
  // a query left with none is cancelled while in flight.
  const subscribers = new Map<string, number>();
  const cancelled: string[] = [];
  vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementation(((
    _client: RuntimeClient,
    request: V1MetricsViewAggregationRequest,
  ) => {
    const dimension = request.dimensions?.[0]?.name;
    const rows =
      dimension === "country"
        ? [
            { country: "US", impressions: 20 },
            { country: "IN", impressions: 10 },
          ]
        : [
            {
              ...(dimension ? { [dimension]: "Mobile" } : {}),
              impressions: 10,
            },
          ];
    const key = JSON.stringify(request);
    return readable({ isFetching: false, data: { data: rows } }, () => {
      subscribers.set(key, (subscribers.get(key) ?? 0) + 1);
      return () => {
        subscribers.set(key, subscribers.get(key)! - 1);
        if (subscribers.get(key) === 0) cancelled.push(key);
      };
    });
  }) as unknown as typeof createQueryServiceMetricsViewAggregation);
  vi.mocked(createQueryServiceMetricsViewAggregation).mockClear();

  const store = createPivotDataStore(
    ctx,
    readable<PivotDataStoreConfig>({
      ...config,
      colDimensionNames: [],
      rowDimensionNames: rowDimensions,
      pivot: { ...config.pivot, expandLevel: 1 },
    }),
    { queryShownRowsOnly: true },
  );
  let state: PivotDataState | undefined;
  const unsubscribe = store.subscribe((next) => (state = next));
  // The countries whose devices were queried.
  const queriedCountries = () =>
    new Set(
      vi
        .mocked(createQueryServiceMetricsViewAggregation)
        .mock.calls.filter(
          ([, request]) => request.dimensions?.[0]?.name === "device",
        )
        .flatMap(
          ([, request]) => valuesInFilter(request.where, "country") ?? [],
        ),
    );

  try {
    // Both countries are expanded, but the table hasn't shown either yet.
    expect(queriedCountries()).toEqual(new Set());

    state?.showRows?.([buildExpandKey(rowDimensions, ["US"])]);

    expect(queriedCountries()).toEqual(new Set(["US"]));
    expect(state?.data[0]?.subRows?.[0]).toMatchObject({ country: "Mobile" });

    // Showing another row keeps the shown rows' queries running
    // and doesn't make them again.
    state?.showRows?.([buildExpandKey(rowDimensions, ["IN"])]);

    expect(queriedCountries()).toEqual(new Set(["US", "IN"]));
    expect(cancelled).toEqual([]);
    const deviceRequests = vi
      .mocked(createQueryServiceMetricsViewAggregation)
      .mock.calls.filter(
        ([, request]) => request.dimensions?.[0]?.name === "device",
      )
      .map(([, request]) => JSON.stringify(request));
    expect(deviceRequests).toHaveLength(new Set(deviceRequests).size);
  } finally {
    unsubscribe();
  }
});

describe("createPivotDataStore sorted by a time column", () => {
  const MONTH = "timestamp_rill_TIME_GRAIN_MONTH";
  const YEAR = "timestamp_rill_TIME_GRAIN_YEAR";
  const JAN = "2022-01-01T00:00:00.000Z";
  const FEB = "2022-02-01T00:00:00.000Z";

  // Ordered by January, the publishers and B's domains run opposite to their
  // totals: A has 1 of 12, B 5 of 10, b1.com 1 of 6 and b2.com 4 of 4.
  const facts = [
    { publisher: "A", domain: "a.com", month: JAN, impressions: 1 },
    { publisher: "A", domain: "a.com", month: FEB, impressions: 11 },
    { publisher: "B", domain: "b1.com", month: JAN, impressions: 1 },
    { publisher: "B", domain: "b1.com", month: FEB, impressions: 5 },
    { publisher: "B", domain: "b2.com", month: JAN, impressions: 4 },
  ];
  type Fact = (typeof facts)[number];

  // Whether a fact passes every `IN` condition of a filter.
  function matches(fact: Fact, expr: V1Expression | undefined): boolean {
    const [ident, ...values] = expr?.cond?.exprs ?? [];
    if (expr?.cond?.op === V1Operation.OPERATION_IN && ident?.ident) {
      const value = fact[ident.ident as keyof Fact];
      return values.some((v) => v.val === value);
    }
    return (expr?.cond?.exprs ?? []).every((child) => matches(fact, child));
  }

  function dimensionValue(
    fact: Fact,
    dimension: V1MetricsViewAggregationDimension,
  ) {
    if (dimension.alias === YEAR)
      return `${fact.month.slice(0, 4)}-01-01T00:00:00.000Z`;
    if (dimension.alias === MONTH) return fact.month;
    return fact[dimension.name as keyof Fact];
  }

  // Aggregates the facts as the runtime would for each request: its time
  // range, filter, dimensions, measure filters, sort and limit.
  function mockFactAggregations() {
    vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementation(((
      _client: RuntimeClient,
      request: V1MetricsViewAggregationRequest,
    ) => {
      const start = request.timeRange?.start;
      const end = request.timeRange?.end;
      const groups = new Map<
        string,
        { row: Record<string, unknown>; facts: Fact[] }
      >();
      for (const fact of facts) {
        if (start && fact.month < new Date(start).toISOString()) continue;
        if (end && fact.month >= new Date(end).toISOString()) continue;
        if (!matches(fact, request.where)) continue;
        const row = Object.fromEntries(
          (request.dimensions ?? []).map((dimension) => [
            dimension.alias ?? dimension.name,
            dimensionValue(fact, dimension),
          ]),
        );
        const key = JSON.stringify(row);
        const group = groups.get(key) ?? { row, facts: [] as Fact[] };
        group.facts.push(fact);
        groups.set(key, group);
      }
      const rows = [...groups.values()].map(({ row, facts: groupFacts }) => {
        for (const measure of request.measures ?? []) {
          row[measure.name!] = groupFacts
            .filter((fact) => matches(fact, measure.filter))
            .reduce((sum, fact) => sum + fact.impressions, 0);
        }
        return row;
      });
      const sort = request.sort?.[0];
      if (sort?.name) {
        const sign = sort.desc ? -1 : 1;
        rows.sort(
          (a, b) =>
            sign * ((a[sort.name!] as number) - (b[sort.name!] as number)),
        );
      }
      return readable({
        isFetching: false,
        isError: false,
        data: { data: rows.slice(0, Number(request.limit ?? rows.length)) },
      });
    }) as unknown as typeof createQueryServiceMetricsViewAggregation);
  }

  // The rows by the January column, descending, with one of them expanded.
  function getRows(rowDimensionNames: string[], expandedValue: string) {
    mockFactAggregations();
    const state = get(
      createPivotDataStore(
        ctx,
        readable<PivotDataStoreConfig>({
          ...config,
          allMeasures: [{ name: "impressions" }],
          rowDimensionNames,
          colDimensionNames: [MONTH],
          pivot: {
            ...config.pivot,
            sorting: [{ id: "c0v0m0", desc: true }],
            expanded: {
              [buildExpandKey(rowDimensionNames, [expandedValue])]: true,
            },
          },
          time: {
            timeStart: JAN,
            timeEnd: "2022-04-01T00:00:00.000Z",
            timeZone: "UTC",
            timeDimension: "timestamp",
          },
        }),
      ),
    );
    // Nested rows keep their value under the first row dimension
    const anchor = rowDimensionNames[0];
    const summarize = (row: PivotDataRow) => ({
      value: row[anchor],
      total: row.impressions,
      january: row.c0v0m0,
    });
    return {
      rows: state.data.map(summarize),
      subRows: state.data
        .find((row) => row[anchor] === expandedValue)
        ?.subRows?.map(summarize),
    };
  }

  it("shows each row's total over the full time range", () => {
    expect(getRows(["publisher", "domain"], "B")).toEqual({
      rows: [
        { value: "B", total: 10, january: 5 },
        { value: "A", total: 12, january: 1 },
      ],
      subRows: [
        { value: "b2.com", total: 4, january: 4 },
        { value: "b1.com", total: 6, january: 1 },
      ],
    });
  });

  // The sub rows of a time row are narrowed by its time range alone, with no
  // dimension filter.
  it("shows each sub row's total over its parent's time range", () => {
    expect(getRows([YEAR, "publisher"], JAN)).toEqual({
      rows: [{ value: JAN, total: 22, january: 6 }],
      subRows: [
        { value: "B", total: 10, january: 5 },
        { value: "A", total: 12, january: 1 },
      ],
    });
  });
});
