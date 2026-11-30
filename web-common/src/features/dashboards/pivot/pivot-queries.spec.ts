import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  type V1MetricsViewAggregationRequest,
  createQueryServiceMetricsViewAggregation,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { QueryClient } from "@tanstack/svelte-query";
import { get, readable } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  getAxisForDimensions,
  getAxisQueryForMeasureTotals,
  getTotalsRowQuery,
} from "./pivot-queries";
import type { PivotDashboardContext, PivotDataStoreConfig } from "./types";

vi.mock("@rilldata/web-common/runtime-client", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@rilldata/web-common/runtime-client")
    >();
  return {
    ...actual,
    createQueryServiceMetricsViewAggregation: vi.fn(() =>
      readable({ isFetching: false, data: { data: [] } }),
    ),
  };
});

const ctx: PivotDashboardContext = {
  runtimeClient: {} as RuntimeClient,
  metricsViewName: readable("metrics_view"),
  queryClient: {} as QueryClient,
  enabled: readable(true),
};

// `country` renders as a link, `measure` is the only measure.
const config: PivotDataStoreConfig = {
  measureNames: ["measure"],
  rowDimensionNames: ["country", "city"],
  colDimensionNames: [],
  allMeasures: [],
  allDimensions: [{ name: "country", uri: "https://example.com/{{ .value }}" }],
  whereFilter: createAndExpression([]),
  pivot: {
    activeCell: null,
    columnPage: 1,
    columns: [],
    enableComparison: false,
    expanded: {},
    rowPage: 1,
    rows: [],
    sorting: [{ id: "measure", desc: true }],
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

const uriMeasure = { name: "country__rill_uri", uri: { dimension: "country" } };

function requestedMeasures() {
  return vi
    .mocked(createQueryServiceMetricsViewAggregation)
    .mock.calls.map(
      (call) => (call[1] as V1MetricsViewAggregationRequest).measures,
    );
}

describe("getAxisForDimensions", () => {
  beforeEach(() => {
    vi.mocked(createQueryServiceMetricsViewAggregation).mockClear();
  });

  it("appends the URI measure of a row dimension that renders as a link", () => {
    get(
      getAxisForDimensions(
        ctx,
        config,
        ["country"],
        [{ name: "measure" }],
        createAndExpression([]),
        [],
        undefined,
        "100",
        "0",
        true,
      ),
    );

    expect(requestedMeasures()).toEqual([[{ name: "measure" }, uriMeasure]]);
  });

  it("keeps a sort-only query to its single filtered measure", () => {
    // Expanding a row sorted by a measure filters that measure by the parent
    // row's value. The runtime rejects a measure-level filter alongside any
    // other measure, so the URI measure must not ride along.
    const sortOnlyMeasures = [
      { name: "measure", filter: createInExpression("city", ["Paris"]) },
    ];

    get(
      getAxisForDimensions(
        ctx,
        config,
        ["country"],
        sortOnlyMeasures,
        createAndExpression([]),
        [{ name: "measure", desc: true }],
        undefined,
        "101",
        "0",
        true,
      ),
    );

    expect(requestedMeasures()).toEqual([sortOnlyMeasures]);
  });
});

describe("getAxisQueryForMeasureTotals", () => {
  beforeEach(() => {
    vi.mocked(createQueryServiceMetricsViewAggregation).mockClear();
  });

  it("requests the URI measure with the totals shown for measure-sorted rows", () => {
    get(
      getAxisQueryForMeasureTotals(
        ctx,
        config,
        true,
        "measure",
        "country",
        ["France", "Spain"],
        { start: undefined, end: undefined },
      ),
    );

    expect(requestedMeasures()).toEqual([[{ name: "measure" }, uriMeasure]]);
  });

  it("returns the totals of time rows past the first buckets of the time range", () => {
    // Like the runtime, answer with the daily buckets of the requested time
    // range, oldest first, up to the limit.
    const dayDimension = "timestamp_rill_TIME_GRAIN_DAY";
    vi.mocked(createQueryServiceMetricsViewAggregation).mockImplementationOnce(
      ((_client: RuntimeClient, request: V1MetricsViewAggregationRequest) => {
        const days: Record<string, unknown>[] = [];
        const end = new Date(request.timeRange!.end!);
        for (
          const day = new Date(request.timeRange!.start!);
          day < end;
          day.setUTCDate(day.getUTCDate() + 1)
        ) {
          days.push({ [dayDimension]: day.toISOString(), measure: 1 });
        }
        return readable({
          isFetching: false,
          data: { data: days.slice(0, Number(request.limit)) },
        });
      }) as unknown as typeof createQueryServiceMetricsViewAggregation,
    );
    // Days sorted by a June column, in a year with more days than the limit
    const juneDays = ["2022-06-20T00:00:00.000Z", "2022-06-03T00:00:00.000Z"];

    const totals = get(
      getAxisQueryForMeasureTotals(
        ctx,
        {
          ...config,
          rowDimensionNames: [dayDimension],
          time: {
            timeStart: "2022-01-01T00:00:00.000Z",
            timeEnd: "2023-01-01T00:00:00.000Z",
            timeZone: "UTC",
            timeDimension: "timestamp",
          },
        },
        true,
        "measure",
        dayDimension,
        juneDays,
        { start: "2022-01-01T00:00:00.000Z", end: "2023-01-01T00:00:00.000Z" },
      ),
    );

    expect(totals?.data?.[dayDimension]).toEqual(
      expect.arrayContaining(juneDays),
    );
  });
});

describe("getTotalsRowQuery", () => {
  beforeEach(() => {
    vi.mocked(createQueryServiceMetricsViewAggregation).mockClear();
  });

  it("limits a time column to the buckets on its axis", () => {
    // The axis holds the first 100 hours of a three month range. Without the
    // time range, the top 300 hours by measure could fall anywhere in the
    // range and leave only a few scattered columns on the axis.
    const hourDimension = "timestamp_rill_TIME_GRAIN_HOUR";
    const axisHours = Array.from({ length: 100 }, (_, i) =>
      new Date(Date.UTC(2022, 0, 1, i)).toISOString(),
    );

    get(
      getTotalsRowQuery(
        ctx,
        {
          ...config,
          colDimensionNames: [hourDimension],
          time: {
            timeStart: "2022-01-01T00:00:00.000Z",
            timeEnd: "2022-04-01T00:00:00.000Z",
            timeZone: "UTC",
            timeDimension: "timestamp",
          },
        },
        { [hourDimension]: axisHours },
      ),
    );

    const request = vi.mocked(createQueryServiceMetricsViewAggregation).mock
      .calls[0][1] as V1MetricsViewAggregationRequest;
    expect(request.timeRange).toMatchObject({
      start: "2022-01-01T00:00:00.000Z",
      end: "2022-01-05T04:00:00.000Z",
    });
    // One past the limit, to tell a capped result from an exact one.
    expect(request.limit).toBe("301");
  });
});
