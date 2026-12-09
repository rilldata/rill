import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import type { MetricsViewSpecMeasure } from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import { buildChartSeries, resolveEffectiveChartType } from "./chart-series";
import type { DimensionSeriesData } from "./types";

function dimensionSeries(dimensionValue: string | null): DimensionSeriesData {
  return { dimensionValue, color: "", data: [], isFetching: false };
}

describe("buildChartSeries", () => {
  it("gives every dimension series a unique id when values repeat or stringify alike", () => {
    // A selection of `0, null, 1` keyed the null value by its index, which is also the key of `1`.
    // A selection can also hold a value twice, as a number and as a string.
    const dimData = [0, null, 1, 9304, "9304", "9304"].map((value) =>
      dimensionSeries(value as string | null),
    );

    for (const showComparison of [false, true]) {
      const ids = buildChartSeries([], dimData, showComparison).map(
        (s) => s.id,
      );
      expect(ids).toHaveLength(showComparison ? 12 : 6);
      expect(new Set(ids).size).toBe(ids.length);
    }
  });
});

describe("resolveEffectiveChartType", () => {
  const revenue: MetricsViewSpecMeasure = {
    name: "revenue",
    validPercentOfTotal: true,
  };
  const orders: MetricsViewSpecMeasure = {
    name: "orders",
    validPercentOfTotal: true,
  };
  const conversionRate: MetricsViewSpecMeasure = { name: "conversion_rate" };

  it("stacks a dimension comparison in adaptive mode only when every measure adds up across dimension values", () => {
    expect(
      resolveEffectiveChartType(TDDChart.DEFAULT, true, [revenue, orders]),
    ).toBe(TDDChart.STACKED_BAR);
    // A stacked rate would draw a total that doesn't exist,
    // and the charts share one type, so a single rate keeps them all adaptive.
    expect(
      resolveEffectiveChartType(TDDChart.DEFAULT, true, [
        revenue,
        conversionRate,
      ]),
    ).toBe(TDDChart.DEFAULT);
    expect(resolveEffectiveChartType(TDDChart.DEFAULT, false, [revenue])).toBe(
      TDDChart.DEFAULT,
    );
  });

  it("stacks an ephemeral measure only when its expression adds up", () => {
    const profit: MetricsViewSpecMeasure = { name: "profit" };
    const profitDef = {
      name: "profit",
      displayName: "Profit",
      expression: "revenue - orders",
    };
    const measures = [revenue, orders, profit];
    expect(
      resolveEffectiveChartType(TDDChart.DEFAULT, true, measures, [profitDef]),
    ).toBe(TDDChart.STACKED_BAR);
    expect(
      resolveEffectiveChartType(TDDChart.DEFAULT, true, measures, [
        { ...profitDef, expression: "revenue / orders" },
      ]),
    ).toBe(TDDChart.DEFAULT);
  });

  it("keeps a chart type the viewer picked", () => {
    for (const chartType of [
      TDDChart.LINE,
      TDDChart.GROUPED_BAR,
      TDDChart.STACKED_AREA,
      TDDChart.STACKED_BAR,
    ]) {
      for (const measures of [[revenue], [revenue, conversionRate]]) {
        expect(resolveEffectiveChartType(chartType, true, measures)).toBe(
          chartType,
        );
      }
    }
  });
});
