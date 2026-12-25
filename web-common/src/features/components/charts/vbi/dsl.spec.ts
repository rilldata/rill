import { describe, expect, it } from "vitest";
import { createChartBlock } from "@rilldata/web-common/features/chat/core/messages/chart/chart-block";
import { MessageContentType } from "@rilldata/web-common/features/chat/core/types";
import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import {
  TypeCode,
  type V1StructType,
} from "@rilldata/web-common/runtime-client";
import {
  createDefaultVbiDSLFromRows,
  createVbiDSLFromRillChartSpec,
  extractVbiPayloadFromChartSpec,
  inferSchemaFromRows,
  isVbiChartDSL,
  mapRillChartTypeToVbiChartType,
  mapRillStructTypeToVbiSchema,
  mapRillTypeCodeToVbiFieldType,
  parseSafeNumericString,
  validateVbiChartDSL,
} from "./dsl";

const SAMPLE_ROWS = [
  {
    month: "2026-01-01",
    region: "North America",
    channel: "Search",
    revenue: 124500,
    impressions: 980000,
  },
  {
    month: "2026-02-01",
    region: "Europe",
    channel: "Social",
    revenue: 98400,
    impressions: 760000,
  },
];

describe("VBI DSL validation, schema inference, and opt-in guard", () => {
  it("infers date, string, and number column types from query rows", () => {
    const schema = inferSchemaFromRows(SAMPLE_ROWS);
    expect(schema.map((col) => [col.name, col.type])).toEqual([
      ["month", "date"],
      ["region", "string"],
      ["channel", "string"],
      ["revenue", "number"],
      ["impressions", "number"],
    ]);
  });

  it("respects explicit schema definitions over row inference", () => {
    const schema = inferSchemaFromRows(SAMPLE_ROWS, [
      { name: "month", type: "timestamp", label: "Event Month" },
      { name: "revenue", type: "number", label: "Gross Revenue" },
    ]);
    expect(schema).toEqual([
      { name: "month", type: "timestamp", label: "Event Month" },
      { name: "revenue", type: "number", label: "Gross Revenue" },
    ]);
  });

  it("generates a valid default VBIChartDSL from raw query rows", () => {
    const dsl = createDefaultVbiDSLFromRows(SAMPLE_ROWS, {
      chartType: "columnParallel",
      connectorId: "test-conn",
    });
    const validation = validateVbiChartDSL(dsl);
    expect(validation.ok).toBe(true);
    if (validation.ok) {
      expect(validation.dsl.chartType).toBe("columnParallel");
      expect(validation.dsl.dimensions.length).toBe(2);
      expect(validation.dsl.measures.length).toBe(2);
      expect(validation.warnings).toEqual([]);
    }
    expect(isVbiChartDSL(dsl)).toBe(true);
  });

  it("rejects non-object and malformed LLM-generated payloads without throwing", () => {
    expect(validateVbiChartDSL(null).ok).toBe(false);
    expect(validateVbiChartDSL("bar_chart").ok).toBe(false);

    const malformed = validateVbiChartDSL({
      connectorId: "conn",
      chartType: "column",
      dimensions: "not-an-array",
      measures: [],
      theme: "light",
      locale: "en-US",
      version: 0,
    });
    expect(malformed.ok).toBe(false);
    if (!malformed.ok) {
      expect(malformed.issues.length).toBeGreaterThan(0);
      expect(malformed.error).toContain("Invalid VBI chart DSL");
    }
  });

  it("rejects unregistered chartType values", () => {
    const dsl = createDefaultVbiDSLFromRows(SAMPLE_ROWS);
    const result = validateVbiChartDSL({
      ...dsl,
      chartType: "notARealChartType",
    });
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.error).toContain("Unsupported VBI chartType");
    }
  });

  it("surfaces channel requirement warnings for specialized chart types", () => {
    const result = validateVbiChartDSL({
      connectorId: "test",
      chartType: "scatter",
      dimensions: [
        { id: "d1", field: "region", alias: "Region", encoding: "color" },
      ],
      measures: [
        {
          id: "m1",
          field: "revenue",
          alias: "Revenue",
          encoding: "xAxis",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    });
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.warnings.some((w) => w.includes("yAxis"))).toBe(true);
    }
  });

  it("returns null from extractVbiPayloadFromChartSpec for standard Vega-Lite specs", () => {
    const vegaSpec = {
      metrics_view: "ad_bids",
      x: { field: "timestamp", type: "temporal" },
      y: { field: "total_bids", type: "quantitative" },
    };
    expect(extractVbiPayloadFromChartSpec(vegaSpec)).toBeNull();
  });

  it("detects opt-in VBI candidate lazily and keeps createChartBlock backward-compatible", () => {
    const vbiDsl = createDefaultVbiDSLFromRows(SAMPLE_ROWS);

    // 1) Existing Vega-Lite chart block has no vbiCandidate
    const vegaMsg = {
      id: "msg-1",
      contentData: JSON.stringify({
        chart_type: "bar_chart",
        spec: { metrics_view: "ad_bids" },
      }),
    } as Message;
    const resultMsg = {
      id: "res-1",
      contentType: MessageContentType.JSON,
    } as Message;

    const vegaBlock = createChartBlock(vegaMsg, resultMsg);
    expect(vegaBlock).not.toBeNull();
    expect(vegaBlock?.vbiCandidate).toBeUndefined();

    // 2) Opt-in VBI chart block attaches raw candidate without statically loading @visactor/vbi
    const vbiMsg = {
      id: "msg-2",
      contentData: JSON.stringify({
        chart_type: "bar_chart",
        spec: {
          metrics_view: "ad_bids",
          vbiSpec: vbiDsl,
          vbiRows: SAMPLE_ROWS,
        },
      }),
    } as Message;

    const vbiBlock = createChartBlock(vbiMsg, resultMsg);
    expect(vbiBlock).not.toBeNull();
    expect(vbiBlock?.vbiCandidate?.rows?.length).toBe(2);
    expect(vbiBlock?.vbiCandidate?.tableName).toBe("ad_bids");
    const validated = validateVbiChartDSL(vbiBlock?.vbiCandidate?.rawSpec);
    expect(validated.ok).toBe(true);
    if (validated.ok) {
      expect(validated.dsl.chartType).toBe("columnParallel");
    }

    // 3) Live MetricsView VBI candidate (no pre-fetched rows, with Rill V1StructType schema)
    const structSchema: V1StructType = {
      fields: [
        { name: "region", type: { code: TypeCode.CODE_STRING } },
        { name: "revenue", type: { code: TypeCode.CODE_DECIMAL } },
      ],
    };
    const liveMsg = {
      id: "msg-3",
      contentData: JSON.stringify({
        chart_type: "bar_chart",
        spec: {
          metrics_view: "ad_bids",
          vbiSpec: vbiDsl,
          vbiSchema: structSchema,
        },
      }),
    } as Message;

    const liveBlock = createChartBlock(liveMsg, resultMsg);
    expect(liveBlock).not.toBeNull();
    expect(liveBlock?.vbiCandidate?.rows).toBeUndefined();
    expect(liveBlock?.vbiCandidate?.metricsView).toBe("ad_bids");
    expect(liveBlock?.vbiCandidate?.schema).toEqual(structSchema);
  });

  it("maps native Rill V1StructType TypeCode enums to VBI column types", () => {
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_INT8)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_INT64)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_UINT128)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_FLOAT32)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_FLOAT64)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_DECIMAL)).toBe("number");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_DATE)).toBe("date");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_TIME)).toBe("datetime");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_TIMESTAMP)).toBe(
      "timestamp",
    );
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_STRING)).toBe("string");
    expect(mapRillTypeCodeToVbiFieldType(TypeCode.CODE_BOOL)).toBe("string");

    const mapped = mapRillStructTypeToVbiSchema({
      fields: [
        { name: "event_ts", type: { code: TypeCode.CODE_TIMESTAMP } },
        { name: "bid_amount", type: { code: TypeCode.CODE_DECIMAL } },
        { name: "domain", type: { code: TypeCode.CODE_STRING } },
      ],
    });
    expect(mapped).toEqual([
      { name: "event_ts", type: "timestamp", label: "Event Ts" },
      { name: "bid_amount", type: "number", label: "Bid Amount" },
      { name: "domain", type: "string", label: "Domain" },
    ]);
  });

  it("scans ALL rows and coerces safe DuckDB/PG numeric strings while protecting leading-zero codes and >15-digit IDs", () => {
    expect(parseSafeNumericString("42.50")).toBe(42.5);
    expect(parseSafeNumericString("-100")).toBe(-100);
    expect(parseSafeNumericString("0")).toBe(0);
    expect(parseSafeNumericString("0.75")).toBe(0.75);
    expect(parseSafeNumericString("1.5e4")).toBe(15000);
    expect(parseSafeNumericString("123456789012345")).toBe(123456789012345);

    // Must NOT coerce leading-zero codes, phone numbers, or >15-digit unsafe integer IDs
    expect(parseSafeNumericString("00123")).toBeNull();
    expect(parseSafeNumericString("02138")).toBeNull();
    expect(parseSafeNumericString("+14155550199")).toBeNull();
    expect(parseSafeNumericString("1234567890123456")).toBeNull();
    expect(parseSafeNumericString("9007199254740993")).toBeNull();

    // Build 120 rows (beyond any 50-row sample cap)
    const rows = Array.from({ length: 120 }, (_, idx) => ({
      region: idx % 2 === 0 ? "US" : "EU",
      // Leading 80 rows null, row 80+ has string-encoded DECIMAL
      late_decimal: idx < 80 ? null : "42.50",
      // Leading 80 rows look numeric, row 80+ has non-numeric string
      mixed_code: idx < 80 ? "100" : "N/A",
      zip_code: "02138",
      snowflake_id: "9007199254740993",
    }));

    const schema = inferSchemaFromRows(rows);
    expect(Object.fromEntries(schema.map((c) => [c.name, c.type]))).toEqual({
      region: "string",
      late_decimal: "number",
      mixed_code: "string",
      zip_code: "string",
      snowflake_id: "string",
    });
  });

  it("maps standard Rill AI chart types & field configs into valid VBI DSLs with schema fallback", () => {
    const schema = [
      { name: "timestamp", type: "timestamp" as const, label: "Timestamp" },
      { name: "publisher", type: "string" as const, label: "Publisher" },
      { name: "domain", type: "string" as const, label: "Domain" },
      { name: "total_bids", type: "number" as const, label: "Total Bids" },
      { name: "avg_price", type: "number" as const, label: "Avg Price" },
    ];

    // Vertical bar chart with x/y/color
    const barDsl = createVbiDSLFromRillChartSpec(
      "bar_chart",
      {
        metrics_view: "ad_bids",
        x: { field: "publisher", type: "nominal" },
        y: { field: "total_bids", type: "quantitative" },
        color: { field: "domain", type: "nominal" },
      },
      schema,
    );
    expect(validateVbiChartDSL(barDsl).ok).toBe(true);
    expect(barDsl.chartType).toBe("columnParallel");
    expect(barDsl.dimensions.map((d) => "field" in d && d.field)).toEqual([
      "publisher",
      "domain",
    ]);
    expect(barDsl.measures.map((m) => "field" in m && m.field)).toEqual([
      "total_bids",
    ]);

    // Horizontal bar chart detection
    expect(
      mapRillChartTypeToVbiChartType("bar_chart", {
        x: { field: "total_bids", type: "quantitative" },
        y: { field: "publisher", type: "nominal" },
      }),
    ).toBe("barParallel");

    // Line chart with temporal field and time_grain
    const lineDsl = createVbiDSLFromRillChartSpec(
      "line_chart",
      {
        metrics_view: "ad_bids",
        x: { field: "timestamp", type: "temporal" },
        y: { field: "total_bids", type: "quantitative" },
        time_grain: "TIME_GRAIN_MONTH",
      },
      schema,
    );
    expect(lineDsl.chartType).toBe("line");
    expect(lineDsl.dimensions[0]).toMatchObject({
      field: "timestamp",
      aggregate: { func: "toMonth" },
    });

    // Donut / combo / funnel / heatmap / scatter chart type mapping
    expect(mapRillChartTypeToVbiChartType("donut_chart")).toBe("donut");
    expect(mapRillChartTypeToVbiChartType("combo_chart")).toBe("dualAxis");
    expect(mapRillChartTypeToVbiChartType("funnel_chart")).toBe("funnel");
    expect(mapRillChartTypeToVbiChartType("heatmap")).toBe("heatmap");
    expect(mapRillChartTypeToVbiChartType("scatter_plot")).toBe("scatter");

    // Multi-measure stacked bar + fallback when spec omits fields
    const multiDsl = createVbiDSLFromRillChartSpec(
      "stacked_bar",
      {
        metrics_view: "ad_bids",
        x: { field: "publisher", type: "nominal" },
        y: {
          field: "total_bids",
          type: "quantitative",
          fields: ["total_bids", "avg_price"],
        },
      },
      schema,
    );
    expect(multiDsl.chartType).toBe("column");
    expect(multiDsl.measures.map((m) => "field" in m && m.field)).toEqual([
      "total_bids",
      "avg_price",
    ]);

    // Empty field spec cleanly falls back to discovered schema defaults
    const fallbackDsl = createVbiDSLFromRillChartSpec(
      "bar_chart",
      { metrics_view: "ad_bids" },
      schema,
    );
    expect(validateVbiChartDSL(fallbackDsl).ok).toBe(true);
    expect(fallbackDsl.dimensions.length).toBeGreaterThan(0);
    expect(fallbackDsl.measures.length).toBeGreaterThan(0);

    // Virtual/synthetic channel fields not present in discovered schema are excluded cleanly
    const virtualFieldDsl = createVbiDSLFromRillChartSpec(
      "stacked_bar",
      {
        metrics_view: "ad_bids",
        x: { field: "publisher", type: "nominal" },
        y: {
          field: "total_bids",
          type: "quantitative",
          fields: ["total_bids", "avg_price", "synthetic_ratio"],
        },
        color: { field: "measure", type: "nominal" },
      },
      schema,
    );
    expect(validateVbiChartDSL(virtualFieldDsl).ok).toBe(true);
    expect(
      virtualFieldDsl.dimensions.map((d) => "field" in d && d.field),
    ).toEqual(["publisher"]);
    expect(
      virtualFieldDsl.measures.map((m) => "field" in m && m.field),
    ).toEqual(["total_bids", "avg_price"]);

    // When all extracted fields are virtual/unknown, cleanly fall back to schema defaults
    const allUnknownDsl = createVbiDSLFromRillChartSpec(
      "bar_chart",
      {
        metrics_view: "ad_bids",
        x: { field: "measure_name", type: "nominal" },
        y: { field: "nonexistent_metric", type: "quantitative" },
      },
      schema,
    );
    expect(validateVbiChartDSL(allUnknownDsl).ok).toBe(true);
    expect(
      allUnknownDsl.dimensions.every(
        (d) => "field" in d && schema.some((col) => col.name === d.field),
      ),
    ).toBe(true);
    expect(
      allUnknownDsl.measures.every(
        (m) => "field" in m && schema.some((col) => col.name === m.field),
      ),
    ).toBe(true);
  });
});
