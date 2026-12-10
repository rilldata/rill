import type { CanvasChartSpec } from "@rilldata/web-common/features/canvas/components/charts";
import type { ChartDataResult } from "@rilldata/web-common/features/components/charts/types";
import {
  WorkbookChartType,
  WorkbookColumnType,
  WorkbookSeriesMark,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/workbook_pb";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import { hasNativeChart, mapChart } from "./chart-mapping";

const fields: ChartDataResult["fields"] = {
  country: { name: "country", displayName: "Country" },
  device: { name: "device", displayName: "Device" },
  impressions: {
    name: "impressions",
    displayName: "Impressions",
    formatPreset: "humanize",
    expression: "count(*)",
  },
  spend: {
    name: "spend",
    displayName: "Spend",
    formatPreset: "currency_usd",
    expression: "sum(spend)",
  },
  cpa: { name: "cpa", displayName: "CPA", formatD3: ".2f", expression: "1" },
  timestamp: { field: "timestamp", displayName: "Time" },
};

function data(
  rows: Record<string, unknown>[],
  extra: Partial<ChartDataResult> = {},
): ChartDataResult {
  return {
    data: rows,
    isFetching: false,
    fields,
    theme: {
      primary: "#000",
      secondary: "#fff",
    } as unknown as ChartDataResult["theme"],
    isDarkMode: false,
    ...extra,
  };
}

describe("mapChart", () => {
  it("maps a vertical bar chart to a column chart over a long table", () => {
    const { table, chart } = mapChart({
      chartType: "bar_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal", showAxisTitle: true },
        y: { field: "impressions", type: "quantitative", showAxisTitle: true },
      } as CanvasChartSpec,
      data: data([
        { country: "US", impressions: 10 },
        { country: "CA", impressions: 4 },
      ]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.displayName)).toStrictEqual([
      "Country",
      "Impressions",
    ]);
    expect(table.rows).toStrictEqual([
      ["US", 10],
      ["CA", 4],
    ]);
    expect(chart?.type).toBe(WorkbookChartType.COLUMN);
    expect(chart?.categoryColumn).toBe("country");
    expect(chart?.series.map((s) => s.column)).toStrictEqual(["impressions"]);
    expect(chart?.legendPosition).toBe("none");
    expect(chart?.xAxisTitle).toBe("Country");
    expect(chart?.yAxisTitle).toBe("Impressions");
    expect(chart?.numberFormat).toBe("#,##0");
  });

  it("maps a horizontal bar chart to a bar chart", () => {
    const { chart } = mapChart({
      chartType: "stacked_bar",
      spec: {
        metrics_view: "mv",
        x: { field: "impressions", type: "quantitative" },
        y: { field: "country", type: "nominal" },
      } as CanvasChartSpec,
      data: data([{ country: "US", impressions: 10 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(chart?.type).toBe(WorkbookChartType.BAR);
    expect(chart?.stacked).toBe(true);
    expect(chart?.categoryColumn).toBe("country");
  });

  it("pivots a split chart wide, one series per split value, with typed time categories", () => {
    const { table, chart } = mapChart({
      chartType: "line_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "timestamp", type: "temporal" },
        y: { field: "spend", type: "quantitative" },
        color: { field: "device", type: "nominal", legendOrientation: "top" },
      } as CanvasChartSpec,
      data: data(
        [
          { timestamp: new Date(2026, 0, 1), device: "mobile", spend: 1.5 },
          { timestamp: new Date(2026, 0, 1), device: "desktop", spend: 2 },
          { timestamp: new Date(2026, 0, 2), device: "mobile", spend: 3 },
        ],
        { domainValues: { device: ["desktop", "mobile"] } },
      ),
      timeGrain: V1TimeGrain.TIME_GRAIN_DAY,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => [c.displayName, c.type])).toStrictEqual([
      ["Time", WorkbookColumnType.DATE],
      ["desktop", WorkbookColumnType.NUMBER],
      ["mobile", WorkbookColumnType.NUMBER],
    ]);
    expect(table.rows).toStrictEqual([
      ["2026-01-01T00:00:00", 2, 1.5],
      ["2026-01-02T00:00:00", null, 3],
    ]);
    expect(chart?.type).toBe(WorkbookChartType.LINE);
    expect(chart?.series.map((s) => s.column)).toStrictEqual([
      "spend_0",
      "spend_1",
    ]);
    expect(chart?.legendPosition).toBe("top");
    expect(chart?.numberFormat).toBe(`"$"#,##0.00`);
  });

  it("keeps a null category separate from the text null in split chart exports", () => {
    const { table } = mapChart({
      chartType: "stacked_bar",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "spend", type: "quantitative" },
        color: { field: "device", type: "nominal" },
      } as CanvasChartSpec,
      data: data(
        [
          { country: null, device: "mobile", spend: 7 },
          { country: "null", device: "mobile", spend: 13 },
        ],
        { domainValues: { country: ["null"] } },
      ),
      timeGrain: undefined,
      timeZone: "UTC",
    });

    expect(table.rows).toStrictEqual([
      ["null", 13],
      [null, 7],
    ]);
  });

  it("keeps a null split value separate from the text null in split chart exports", () => {
    const { table, chart } = mapChart({
      chartType: "stacked_bar",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "spend", type: "quantitative" },
        color: { field: "device", type: "nominal" },
      } as CanvasChartSpec,
      data: data([
        { country: "US", device: null, spend: 7 },
        { country: "US", device: "null", spend: 13 },
      ]),
      timeGrain: undefined,
      timeZone: "UTC",
    });

    expect(table.columns.map((column) => column.displayName)).toStrictEqual([
      "Country",
      "(null)",
      "null",
    ]);
    expect(table.rows).toStrictEqual([["US", 7, 13]]);
    expect(chart?.series.map((series) => series.column)).toStrictEqual([
      "spend_0",
      "spend_1",
    ]);
  });

  it("has no native chart when there is nothing to plot", () => {
    const stacked = {
      metrics_view: "mv",
      x: { field: "country", type: "nominal" },
      y: { field: "spend", type: "quantitative" },
      color: { field: "device", type: "nominal" },
    } as CanvasChartSpec;
    // A split chart whose filters match no rows has no split values, so no series.
    const split = mapChart({
      chartType: "stacked_bar",
      spec: stacked,
      data: data([]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(split.chart).toBeUndefined();
    expect(split.table.columns.map((c) => c.displayName)).toStrictEqual([
      "Country",
    ]);
    expect(split.table.rows).toStrictEqual([]);

    const plain = mapChart({
      chartType: "bar_chart",
      spec: { ...stacked, color: undefined } as CanvasChartSpec,
      data: data([]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(plain.chart).toBeUndefined();
    expect(plain.table.columns.map((c) => c.displayName)).toStrictEqual([
      "Country",
      "Spend",
    ]);
  });

  it("adds previous-period columns when the chart compares periods", () => {
    const { table, chart } = mapChart({
      chartType: "stacked_bar_normalized",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: {
          field: "impressions",
          type: "quantitative",
          fields: ["impressions", "spend"],
        },
      } as CanvasChartSpec,
      data: data(
        [{ country: "US", impressions: 10, spend: 5, impressions_prev: 8 }],
        {
          hasComparison: true,
        },
      ),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.displayName)).toStrictEqual([
      "Country",
      "Impressions",
      "Spend",
      "Impressions (previous)",
    ]);
    expect(table.rows).toStrictEqual([["US", 10, 5, 8]]);
    expect(chart?.percentStacked).toBe(true);
    // The axis shows shares, whatever the measure's format.
    expect(chart?.numberFormat).toBe("0%");
    expect(chart?.legendPosition).toBe("bottom");
  });

  it("maps pie and donut charts", () => {
    const { chart } = mapChart({
      chartType: "donut_chart",
      spec: {
        metrics_view: "mv",
        measure: { field: "impressions", type: "quantitative" },
        color: { field: "country", type: "nominal" },
      } as CanvasChartSpec,
      data: data([{ country: "US", impressions: 10 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(chart?.type).toBe(WorkbookChartType.DOUGHNUT);
    expect(chart?.categoryColumn).toBe("country");
    expect(chart?.legendPosition).toBe("right");
  });

  it("maps a combo chart with the second measure on a secondary line axis", () => {
    const { table, chart } = mapChart({
      chartType: "combo_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y1: { field: "spend", type: "quantitative", mark: "bar" },
        y2: { field: "cpa", type: "quantitative", mark: "line" },
      } as CanvasChartSpec,
      data: data([{ country: "US", spend: 10, cpa: 2.5 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.name)).toStrictEqual([
      "country",
      "spend",
      "cpa",
    ]);
    expect(chart?.type).toBe(WorkbookChartType.COMBO);
    expect(
      chart?.series.map((s) => [s.column, s.mark, s.secondaryAxis]),
    ).toStrictEqual([
      ["spend", WorkbookSeriesMark.BAR, false],
      ["cpa", WorkbookSeriesMark.LINE, true],
    ]);
  });

  it("keeps a combo chart native when its colour names a dimension, which only labels the measures", () => {
    const { table, chart } = mapChart({
      chartType: "combo_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y1: { field: "spend", type: "quantitative", mark: "bar" },
        y2: { field: "cpa", type: "quantitative", mark: "line" },
        color: { field: "device", type: "nominal", legendOrientation: "top" },
      } as CanvasChartSpec,
      data: data([{ country: "US", spend: 10, cpa: 2.5 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.name)).toStrictEqual([
      "country",
      "spend",
      "cpa",
    ]);
    expect(chart?.type).toBe(WorkbookChartType.COMBO);
    expect(chart?.legendPosition).toBe("top");
  });

  it("puts the rows of a time axis in time order", () => {
    const rows = [
      { timestamp: "2026-01-03T00:00:00Z", spend: 3, cpa: 1 },
      { timestamp: "2026-01-01T00:00:00Z", spend: 1, cpa: 1 },
      { timestamp: null, spend: 0, cpa: 0 },
      { timestamp: "2026-01-02T00:00:00Z", spend: 2, cpa: 1 },
    ];
    const line = mapChart({
      chartType: "line_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "timestamp", type: "temporal" },
        y: { field: "spend", type: "quantitative" },
      } as CanvasChartSpec,
      data: data(rows),
      timeGrain: V1TimeGrain.TIME_GRAIN_DAY,
      timeZone: "UTC",
    });
    expect(line.table.rows).toStrictEqual([
      ["2026-01-01T00:00:00", 1],
      ["2026-01-02T00:00:00", 2],
      ["2026-01-03T00:00:00", 3],
      [null, 0],
    ]);
    const combo = mapChart({
      chartType: "combo_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "timestamp", type: "temporal" },
        y1: { field: "spend", type: "quantitative", mark: "bar" },
        y2: { field: "cpa", type: "quantitative", mark: "line" },
      } as CanvasChartSpec,
      data: data(rows),
      timeGrain: V1TimeGrain.TIME_GRAIN_DAY,
      timeZone: "UTC",
    });
    expect(combo.table.rows.map((row) => row[1])).toStrictEqual([1, 2, 3, 0]);
    // A nominal axis keeps the order the chart sorts it in.
    const bars = mapChart({
      chartType: "bar_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "spend", type: "quantitative" },
      } as CanvasChartSpec,
      data: data([
        { country: "US", spend: 1 },
        { country: "CA", spend: 2 },
      ]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(bars.table.rows).toStrictEqual([
      ["US", 1],
      ["CA", 2],
    ]);
  });

  it("orders category rows like the chart's domain values", () => {
    // The canvas sorts a category axis by its domain values (e.g. the top
    // values by spend), not by the order the rows arrive in.
    const domainValues = { country: ["US", "CA", "MX"] };
    const rows = [
      { country: "FR", spend: 1 },
      { country: "MX", spend: 2 },
      { country: "US", spend: 9 },
      { country: "CA", spend: 5 },
    ];
    const bars = mapChart({
      chartType: "bar_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "spend", type: "quantitative" },
        y: { field: "country", type: "nominal", sort: "-x" },
      } as CanvasChartSpec,
      data: data(rows, { domainValues }),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(bars.chart?.type).toBe(WorkbookChartType.BAR);
    // Values missing from the domain go last, in their original order.
    expect(bars.table.rows.map((row) => row[0])).toStrictEqual([
      "US",
      "CA",
      "MX",
      "FR",
    ]);

    const split = mapChart({
      chartType: "stacked_bar",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal", sort: "-y" },
        y: { field: "spend", type: "quantitative" },
        color: { field: "device", type: "nominal" },
      } as CanvasChartSpec,
      data: data(
        [
          { country: "CA", device: "mobile", spend: 1 },
          { country: "US", device: "desktop", spend: 2 },
          { country: "US", device: "mobile", spend: 3 },
        ],
        { domainValues: { ...domainValues, device: ["mobile", "desktop"] } },
      ),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(split.table.rows).toStrictEqual([
      ["US", 3, 2],
      ["CA", 1, null],
    ]);

    const heatmap = mapChart({
      chartType: "heatmap",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "device", type: "nominal" },
        color: { field: "spend", type: "quantitative" },
      } as CanvasChartSpec,
      data: data(
        [
          { country: "CA", device: "desktop", spend: 1 },
          { country: "US", device: "desktop", spend: 2 },
          { country: "CA", device: "mobile", spend: 3 },
          { country: "US", device: "mobile", spend: 4 },
        ],
        { domainValues: { ...domainValues, device: ["mobile", "desktop"] } },
      ),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(heatmap.table.rows.map((row) => row[2])).toStrictEqual([4, 2, 3, 1]);
  });

  it("keeps a combo chart native when its colour is the measures pseudo-field", () => {
    const { table, chart } = mapChart({
      chartType: "combo_chart",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y1: { field: "spend", type: "quantitative", mark: "bar" },
        y2: { field: "cpa", type: "quantitative", mark: "line" },
        color: { field: "measures", type: "value", legendOrientation: "top" },
      } as unknown as CanvasChartSpec,
      data: data([{ country: "US", spend: 10, cpa: 2.5 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.name)).toStrictEqual([
      "country",
      "spend",
      "cpa",
    ]);
    expect(chart?.type).toBe(WorkbookChartType.COMBO);
    expect(chart?.legendPosition).toBe("top");
  });

  it("moves long legends to the right", () => {
    const rows = Array.from({ length: 8 }, (_, i) => ({
      country: "US",
      device: `d${i}`,
      spend: i,
    }));
    const { chart } = mapChart({
      chartType: "stacked_bar",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "spend", type: "quantitative" },
        color: {
          field: "device",
          type: "nominal",
          legendOrientation: "bottom",
        },
      } as CanvasChartSpec,
      data: data(rows),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(chart?.series).toHaveLength(8);
    expect(chart?.legendPosition).toBe("right");
  });

  it("maps scatter plots to a single series over the x measure", () => {
    const { table, chart } = mapChart({
      chartType: "scatter_plot",
      spec: {
        metrics_view: "mv",
        x: { field: "spend", type: "quantitative" },
        y: { field: "cpa", type: "quantitative" },
        dimension: { field: "country", type: "nominal" },
      } as CanvasChartSpec,
      data: data([{ country: "US", spend: 10, cpa: 2.5 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(table.columns.map((c) => c.name)).toStrictEqual([
      "country",
      "spend",
      "cpa",
    ]);
    expect(chart?.type).toBe(WorkbookChartType.SCATTER);
    expect(chart?.categoryColumn).toBe("spend");
    expect(chart?.numberFormat).toBe("0.00");
  });

  it("exports only the data of charts without a native equivalent", () => {
    const heatmap = mapChart({
      chartType: "heatmap",
      spec: {
        metrics_view: "mv",
        x: { field: "country", type: "nominal" },
        y: { field: "device", type: "nominal" },
        color: { field: "impressions", type: "quantitative" },
      } as CanvasChartSpec,
      data: data([{ country: "US", device: "mobile", impressions: 10 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(heatmap.chart).toBeUndefined();
    expect(heatmap.table.columns.map((c) => c.name)).toStrictEqual([
      "country",
      "device",
      "impressions",
    ]);

    const funnel = mapChart({
      chartType: "funnel_chart",
      spec: {
        metrics_view: "mv",
        stage: { field: "country", type: "nominal" },
        measure: { field: "impressions", type: "quantitative" },
      } as CanvasChartSpec,
      data: data([{ country: "US", impressions: 10 }]),
      timeGrain: undefined,
      timeZone: "UTC",
    });
    expect(funnel.chart).toBeUndefined();
    expect(funnel.table.rows).toStrictEqual([["US", 10]]);
  });
});

describe("hasNativeChart", () => {
  it("excludes heatmaps and funnels", () => {
    expect(hasNativeChart("bar_chart")).toBe(true);
    expect(hasNativeChart("combo_chart")).toBe(true);
    expect(hasNativeChart("heatmap")).toBe(false);
    expect(hasNativeChart("funnel_chart")).toBe(false);
  });
});
