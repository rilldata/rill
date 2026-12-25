import { describe, expect, it } from "vitest";
import { createChartBlock } from "@rilldata/web-common/features/chat/core/messages/chart/chart-block";
import { MessageContentType } from "@rilldata/web-common/features/chat/core/types";
import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import {
  createDefaultVbiDSLFromRows,
  extractVbiPayloadFromChartSpec,
  inferSchemaFromRows,
  isVbiChartDSL,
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
    expect(vbiBlock?.vbiCandidate?.rows.length).toBe(2);
    expect(vbiBlock?.vbiCandidate?.tableName).toBe("ad_bids");
    const validated = validateVbiChartDSL(vbiBlock?.vbiCandidate?.rawSpec);
    expect(validated.ok).toBe(true);
    if (validated.ok) {
      expect(validated.dsl.chartType).toBe("columnParallel");
    }
  });
});
