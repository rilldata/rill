import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  TypeCode,
  V1BuiltinMeasure,
  V1Operation,
  V1TimeGrain,
  type V1Expression,
  type V1MetricsViewAggregationResponse,
  type V1MetricsViewRowsResponse,
  type V1MetricsViewSchemaResponse,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { VQueryDSL } from "@visactor/vquery";
import type { VSeed } from "@visactor/vseed";

const {
  mockMetricsViewSchema,
  mockMetricsViewAggregation,
  mockMetricsViewRows,
} = vi.hoisted(() => ({
  mockMetricsViewSchema: vi.fn(),
  mockMetricsViewAggregation: vi.fn(),
  mockMetricsViewRows: vi.fn(),
}));

vi.mock("@rilldata/web-common/runtime-client", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@rilldata/web-common/runtime-client")
    >();
  return {
    ...actual,
    queryServiceMetricsViewSchema: mockMetricsViewSchema,
    queryServiceMetricsViewAggregation: mockMetricsViewAggregation,
    queryServiceMetricsViewRows: mockMetricsViewRows,
  };
});

import {
  createVbiContextFromConnector,
  type VbiConnectorContext,
} from "./connector";
import { createDefaultVbiDSLFromSchema } from "./dsl";
import {
  createRillMetricsViewVbiConnector,
  isDetailVQuery,
  mapVQueryDateGranularityToRillTimeGrain,
  translateVQueryHavingToRillExpression,
  translateVQueryToRillAggregationRequest,
  translateVQueryToRillRowsRequest,
  translateVQueryWhereToRillExpression,
} from "./rill-connector";

const MOCK_CLIENT = { instanceId: "inst-test" } as unknown as RuntimeClient;

describe("Rill MetricsView VBIConnector & query translation", () => {
  const activeContexts: VbiConnectorContext[] = [];

  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(async () => {
    while (activeContexts.length > 0) {
      const ctx = activeContexts.pop();
      if (ctx) await ctx.dispose();
    }
  });

  it("maps all VQuery/VBI date granularities to native Rill V1TimeGrain values", () => {
    expect(mapVQueryDateGranularityToRillTimeGrain("to_year")).toBe(
      V1TimeGrain.TIME_GRAIN_YEAR,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("toYear")).toBe(
      V1TimeGrain.TIME_GRAIN_YEAR,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_quarter")).toBe(
      V1TimeGrain.TIME_GRAIN_QUARTER,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("toQuarter")).toBe(
      V1TimeGrain.TIME_GRAIN_QUARTER,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_month")).toBe(
      V1TimeGrain.TIME_GRAIN_MONTH,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("toMonth")).toBe(
      V1TimeGrain.TIME_GRAIN_MONTH,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_week")).toBe(
      V1TimeGrain.TIME_GRAIN_WEEK,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_day")).toBe(
      V1TimeGrain.TIME_GRAIN_DAY,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_hour")).toBe(
      V1TimeGrain.TIME_GRAIN_HOUR,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_minute")).toBe(
      V1TimeGrain.TIME_GRAIN_MINUTE,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("to_second")).toBe(
      V1TimeGrain.TIME_GRAIN_SECOND,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("toSecond")).toBe(
      V1TimeGrain.TIME_GRAIN_SECOND,
    );
    expect(mapVQueryDateGranularityToRillTimeGrain("sum")).toBeUndefined();
  });

  it("discovers schema via queryServiceMetricsViewSchema and maps Rill TypeCodes cleanly", async () => {
    const schemaResponse: V1MetricsViewSchemaResponse = {
      schema: {
        fields: [
          { name: "event_time", type: { code: TypeCode.CODE_TIMESTAMP } },
          { name: "event_date", type: { code: TypeCode.CODE_DATE } },
          { name: "event_clock", type: { code: TypeCode.CODE_TIME } },
          { name: "region", type: { code: TypeCode.CODE_STRING } },
          { name: "revenue", type: { code: TypeCode.CODE_DECIMAL } },
          { name: "impressions", type: { code: TypeCode.CODE_INT64 } },
          { name: "ctr", type: { code: TypeCode.CODE_FLOAT64 } },
        ],
      },
    };
    mockMetricsViewSchema.mockResolvedValueOnce(schemaResponse);

    const connector = createRillMetricsViewVbiConnector({
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      priority: 5,
    });

    const schema = await connector.discoverSchema();
    expect(mockMetricsViewSchema).toHaveBeenCalledWith(MOCK_CLIENT, {
      metricsViewName: "ad_bids_metrics",
      priority: 5,
    });
    expect(schema).toEqual([
      { name: "event_time", type: "timestamp" },
      { name: "event_date", type: "date" },
      { name: "event_clock", type: "datetime" },
      { name: "region", type: "string" },
      { name: "revenue", type: "number" },
      { name: "impressions", type: "number" },
      { name: "ctr", type: "number" },
    ]);
  });

  it("uses pre-resolved V1StructType schema without calling queryServiceMetricsViewSchema", async () => {
    const connector = createRillMetricsViewVbiConnector({
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      schema: {
        fields: [
          { name: "publisher", type: { code: TypeCode.CODE_STRING } },
          { name: "total_bids", type: { code: TypeCode.CODE_UINT128 } },
        ],
      },
    });

    const schema = await connector.discoverSchema();
    expect(mockMetricsViewSchema).not.toHaveBeenCalled();
    expect(schema).toEqual([
      { name: "publisher", type: "string" },
      { name: "total_bids", type: "number" },
    ]);
  });

  it("translates nested AND/OR WHERE trees with all VQuery operators to Rill V1Expression", () => {
    const expr = translateVQueryWhereToRillExpression({
      op: "and",
      conditions: [
        { field: "region", op: "in", value: ["US", "EU"] },
        { field: "publisher", op: "contains", value: "news" },
        { field: "deleted_at", op: "is null" },
        { field: "campaign", op: "is not null" },
        { field: "bid_price", op: "between", value: [1.5, 9.5] },
        {
          op: "or",
          conditions: [
            { field: "channel", op: "=", value: "Search" },
            { field: "clicks", op: ">=", value: 100 },
            { field: "status", op: "not between", value: [400, 499] },
          ],
        },
      ],
    });

    expect(expr).toEqual({
      cond: {
        op: V1Operation.OPERATION_AND,
        exprs: [
          {
            cond: {
              op: V1Operation.OPERATION_IN,
              exprs: [{ ident: "region" }, { val: "US" }, { val: "EU" }],
            },
          },
          {
            cond: {
              op: V1Operation.OPERATION_LIKE,
              exprs: [{ ident: "publisher" }, { val: "%news%" }],
            },
          },
          {
            cond: {
              op: V1Operation.OPERATION_IN,
              exprs: [{ ident: "deleted_at" }, { val: null }],
            },
          },
          {
            cond: {
              op: V1Operation.OPERATION_NIN,
              exprs: [{ ident: "campaign" }, { val: null }],
            },
          },
          {
            cond: {
              op: V1Operation.OPERATION_AND,
              exprs: [
                {
                  cond: {
                    op: V1Operation.OPERATION_GTE,
                    exprs: [{ ident: "bid_price" }, { val: 1.5 }],
                  },
                },
                {
                  cond: {
                    op: V1Operation.OPERATION_LTE,
                    exprs: [{ ident: "bid_price" }, { val: 9.5 }],
                  },
                },
              ],
            },
          },
          {
            cond: {
              op: V1Operation.OPERATION_OR,
              exprs: [
                {
                  cond: {
                    op: V1Operation.OPERATION_EQ,
                    exprs: [{ ident: "channel" }, { val: "Search" }],
                  },
                },
                {
                  cond: {
                    op: V1Operation.OPERATION_GTE,
                    exprs: [{ ident: "clicks" }, { val: 100 }],
                  },
                },
                {
                  cond: {
                    op: V1Operation.OPERATION_OR,
                    exprs: [
                      {
                        cond: {
                          op: V1Operation.OPERATION_LT,
                          exprs: [{ ident: "status" }, { val: 400 }],
                        },
                      },
                      {
                        cond: {
                          op: V1Operation.OPERATION_GT,
                          exprs: [{ ident: "status" }, { val: 499 }],
                        },
                      },
                    ],
                  },
                },
              ],
            },
          },
        ],
      },
    });
  });

  it("translates HAVING trees into Rill V1Expression", () => {
    const having = translateVQueryHavingToRillExpression({
      op: "and",
      conditions: [
        { field: "revenue", aggr: { func: "sum" }, op: ">=", value: 5000 },
      ],
    });
    expect(having).toEqual({
      cond: {
        op: V1Operation.OPERATION_GTE,
        exprs: [{ ident: "revenue" }, { val: 5000 }],
      },
    });
  });

  it("translates VQueryDSL aggregation queries with timeRange, baseWhere, security, V1TimeGrain, builtins, sort, and limit", () => {
    const baseWhere: V1Expression = {
      cond: {
        op: V1Operation.OPERATION_EQ,
        exprs: [{ ident: "tenant" }, { val: "acme" }],
      },
    };
    const securityWhere: V1Expression = {
      cond: {
        op: V1Operation.OPERATION_IN,
        exprs: [{ ident: "org_id" }, { val: "org-1" }],
      },
    };
    const queryDSL: VQueryDSL = {
      select: [
        {
          field: "event_time",
          alias: "dim_0_event_time",
          aggr: { func: "to_month" },
        },
        { field: "region", alias: "dim_1_region" },
        { field: "revenue", alias: "mea_0_revenue", aggr: { func: "sum" } },
        {
          field: "user_id",
          alias: "mea_1_users",
          aggr: { func: "count_distinct" },
        },
        { field: "*", alias: "mea_2_rows", aggr: { func: "count" } },
      ],
      groupBy: ["dim_0_event_time", "region"],
      where: {
        op: "and",
        conditions: [{ field: "region", op: "!=", value: "Unknown" }],
      },
      having: {
        op: "and",
        conditions: [
          { field: "revenue", aggr: { func: "sum" }, op: ">", value: 1000 },
        ],
      },
      orderBy: [{ field: "mea_0_revenue", order: "desc" }],
      limit: 25,
    };

    expect(isDetailVQuery(queryDSL)).toBe(false);

    const { request } = translateVQueryToRillAggregationRequest(queryDSL, {
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      timeRange: {
        start: "2026-01-01T00:00:00Z",
        end: "2026-03-01T00:00:00Z",
        timeZone: "America/Los_Angeles",
      },
      baseWhere,
      whereSql: "is_bot = false",
      security: { where: securityWhere, whereSql: "country != 'XX'" },
      exact: true,
    });

    expect(request.metricsView).toBe("ad_bids_metrics");
    expect(request.timeRange).toEqual({
      start: "2026-01-01T00:00:00Z",
      end: "2026-03-01T00:00:00Z",
      timeZone: "America/Los_Angeles",
    });
    expect(request.dimensions).toEqual([
      {
        name: "event_time",
        timeGrain: V1TimeGrain.TIME_GRAIN_MONTH,
        timeZone: "America/Los_Angeles",
        alias: "dim_0_event_time",
      },
      { name: "region", alias: "dim_1_region" },
    ]);
    expect(request.measures).toEqual([
      { name: "revenue" },
      {
        name: "mea_1_users",
        builtinMeasure: V1BuiltinMeasure.BUILTIN_MEASURE_COUNT_DISTINCT,
        builtinMeasureArgs: ["user_id"],
      },
      {
        name: "mea_2_rows",
        builtinMeasure: V1BuiltinMeasure.BUILTIN_MEASURE_COUNT,
      },
    ]);
    expect(request.where?.cond?.op).toBe(V1Operation.OPERATION_AND);
    expect(request.where?.cond?.exprs?.length).toBe(3);
    expect(request.whereSql).toBe("(is_bot = false) AND (country != 'XX')");
    expect(request.having).toEqual({
      cond: {
        op: V1Operation.OPERATION_GT,
        exprs: [{ ident: "revenue" }, { val: 1000 }],
      },
    });
    expect(request.sort).toEqual([{ name: "revenue", desc: true }]);
    expect(request.limit).toBe("25");
    expect(request.exact).toBe(true);
  });

  it("executes aggregate queries end-to-end through VBIChartBuilder.buildVSeed() and coerces string decimals", async () => {
    mockMetricsViewSchema.mockResolvedValue({
      schema: {
        fields: [
          { name: "region", type: { code: TypeCode.CODE_STRING } },
          { name: "revenue", type: { code: TypeCode.CODE_DECIMAL } },
        ],
      },
    } satisfies V1MetricsViewSchemaResponse);

    mockMetricsViewAggregation.mockResolvedValue({
      schema: {
        fields: [
          { name: "dim_0_region", type: { code: TypeCode.CODE_STRING } },
          { name: "revenue", type: { code: TypeCode.CODE_DECIMAL } },
        ],
      },
      data: [
        { dim_0_region: "North America", revenue: "125000.50" },
        { dim_0_region: "Europe", revenue: "94500.25" },
      ],
    } satisfies V1MetricsViewAggregationResponse);

    const connector = createRillMetricsViewVbiConnector({
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      timeRange: {
        start: "2026-01-01T00:00:00Z",
        end: "2026-02-01T00:00:00Z",
        timeZone: "UTC",
      },
    });

    const ctx = createVbiContextFromConnector({ connector });
    activeContexts.push(ctx);
    const schema = await ctx.discoverSchema();
    const dsl = createDefaultVbiDSLFromSchema(schema, {
      connectorId: ctx.connectorId,
      chartType: "columnParallel",
    });
    const builder = ctx.createBuilder(dsl);

    const controller = new AbortController();
    const seed = (await builder.buildVSeed({
      signal: controller.signal,
    })) as VSeed;

    expect(mockMetricsViewAggregation).toHaveBeenCalledTimes(1);
    const [calledClient, calledReq, calledOpts] =
      mockMetricsViewAggregation.mock.calls[0];
    expect(calledClient).toBe(MOCK_CLIENT);
    expect(calledReq.metricsView).toBe("ad_bids_metrics");
    expect(calledOpts).toEqual({ signal: controller.signal });

    expect(seed.dataset).toEqual([
      { dim_0_region: "North America", mea_0_revenue: 125000.5 },
      { dim_0_region: "Europe", mea_0_revenue: 94500.25 },
    ]);
  });

  it("routes queryMode: 'detail' queries to queryServiceMetricsViewRows with ascending sort and numeric limit", async () => {
    const detailQueryDSL: VQueryDSL = {
      select: [
        { field: "region", alias: "dim_0_region" },
        { field: "revenue", alias: "mea_0_revenue" },
      ],
      where: {
        op: "and",
        conditions: [{ field: "region", op: "=", value: "Europe" }],
      },
      orderBy: [{ field: "mea_0_revenue", order: "desc" }],
      limit: 10,
    };

    expect(isDetailVQuery(detailQueryDSL)).toBe(true);

    const { request } = translateVQueryToRillRowsRequest(detailQueryDSL, {
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      timeRange: {
        start: "2026-01-01T00:00:00Z",
        end: "2026-01-31T00:00:00Z",
        timeZone: "UTC",
        timeDimension: "event_time",
      },
    });

    expect(request).toEqual({
      metricsViewName: "ad_bids_metrics",
      timeStart: "2026-01-01T00:00:00Z",
      timeEnd: "2026-01-31T00:00:00Z",
      timeZone: "UTC",
      timeDimension: "event_time",
      where: {
        cond: {
          op: V1Operation.OPERATION_EQ,
          exprs: [{ ident: "region" }, { val: "Europe" }],
        },
      },
      sort: [{ name: "revenue", ascending: false }],
      limit: 10,
    });

    mockMetricsViewRows.mockResolvedValueOnce({
      data: [{ region: "Europe", revenue: "42.50" }],
    } satisfies V1MetricsViewRowsResponse);

    const connector = createRillMetricsViewVbiConnector({
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
      timeRange: {
        start: "2026-01-01T00:00:00Z",
        end: "2026-01-31T00:00:00Z",
        timeZone: "UTC",
      },
    });

    const controller = new AbortController();
    const result = await connector.query({
      queryDSL: detailQueryDSL,
      schema: [
        { name: "region", type: "string" },
        { name: "revenue", type: "number" },
      ],
      connectorId: "rill-live",
      signal: controller.signal,
    });

    expect(mockMetricsViewRows).toHaveBeenCalledTimes(1);
    expect(mockMetricsViewAggregation).not.toHaveBeenCalled();
    expect(mockMetricsViewRows.mock.calls[0][2]).toEqual({
      signal: controller.signal,
    });
    expect(result.dataset).toEqual([
      { dim_0_region: "Europe", mea_0_revenue: 42.5 },
    ]);
  });

  it("aborts immediately on a pre-aborted AbortSignal and propagates RPC errors cleanly", async () => {
    const connector = createRillMetricsViewVbiConnector({
      client: MOCK_CLIENT,
      metricsView: "ad_bids_metrics",
    });

    const aborted = new AbortController();
    aborted.abort(new Error("user cancelled"));

    await expect(
      connector.query({
        queryDSL: {
          select: [{ field: "revenue", alias: "m1", aggr: { func: "sum" } }],
          groupBy: [],
        },
        schema: [{ name: "revenue", type: "number" }],
        connectorId: "rill-live",
        signal: aborted.signal,
      }),
    ).rejects.toThrow("user cancelled");
    expect(mockMetricsViewAggregation).not.toHaveBeenCalled();

    mockMetricsViewAggregation.mockRejectedValueOnce(
      new Error("permission denied on metrics view"),
    );

    await expect(
      connector.query({
        queryDSL: {
          select: [{ field: "revenue", alias: "m1", aggr: { func: "sum" } }],
          groupBy: [],
        },
        schema: [{ name: "revenue", type: "number" }],
        connectorId: "rill-live",
      }),
    ).rejects.toThrow("permission denied on metrics view");
  });
});
