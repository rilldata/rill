import { COMPARISON_COLORS } from "@rilldata/web-common/features/dashboards/config";
import { ComparisonMarkOpacity } from "@rilldata/web-common/features/components/charts/comparison-builder";
import { expressionSumsAcrossDimensionValues } from "@rilldata/web-common/features/dashboards/ephemeral-measures/expression-parser";
import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import {
  isAdaptiveChartType,
  TDDChart,
} from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import { formatMeasurePercentageDifference } from "@rilldata/web-common/lib/number-formatting/percentage-formatter";
import { numberPartsToString } from "@rilldata/web-common/lib/number-formatting/utils/number-parts-utils";
import type { MetricsViewSpecMeasure } from "@rilldata/web-common/runtime-client";
import {
  MainAreaColorGradientDark,
  MainAreaColorGradientLight,
  MainLineColor,
  TimeComparisonLineColor,
} from "../chart-colors";
import { LINE_MODE_MIN_POINTS } from "./scales";
import type {
  ChartMode,
  ChartSeries,
  DimensionSeriesData,
  TimeSeriesPoint,
} from "./types";

export function buildChartSeries(
  data: TimeSeriesPoint[],
  dimData: DimensionSeriesData[],
  showComparison: boolean,
): ChartSeries[] {
  if (dimData.length > 0) {
    // Keyed by position rather than by value: the selection can hold a value twice or two values
    // that stringify alike (null and the index, 9304 and "9304"), and the renderers key on the id.
    const currentSeries: ChartSeries[] = dimData.map((dim, i) => ({
      id: dimensionSeriesId(i),
      values: dim.data.map((pt) => pt.value),
      color: dim.color || COMPARISON_COLORS[i % COMPARISON_COLORS.length],
      opacity: dim.isFetching ? 0.5 : 1,
      strokeWidth: 1.5,
    }));

    if (!showComparison) return currentSeries;

    // Previous-period lines: same hue as the current-period series,
    // faded to the same opacity as comparison marks in the Vega charts.
    const comparisonSeries: ChartSeries[] = dimData.map((dim, i) => ({
      id: `${dimensionSeriesId(i)}-comparison`,
      values: dim.data.map((pt) => pt.comparisonValue ?? null),
      color: dim.color || COMPARISON_COLORS[i % COMPARISON_COLORS.length],
      opacity: dim.isFetching ? 0.2 : ComparisonMarkOpacity,
      strokeWidth: 1.5,
    }));

    // TimeSeriesChart paints series[0] last (on top) and the rest in array
    // order, so this keeps every faded previous-period line beneath every
    // current-period line.
    return [currentSeries[0], ...comparisonSeries, ...currentSeries.slice(1)];
  }

  const result: ChartSeries[] = [];

  if (data.length > 0) {
    result.push({
      id: "primary",
      values: data.map((pt) => pt.value),
      color: MainLineColor,
      areaGradient: {
        dark: MainAreaColorGradientDark,
        light: MainAreaColorGradientLight,
      },
    });
  }

  if (showComparison && data.length > 0) {
    result.push({
      id: "comparison",
      values: data.map((pt) => pt.comparisonValue ?? null),
      color: TimeComparisonLineColor,
      opacity: 0.5,
    });
  }

  return result;
}

// The bar tooltip finds a dimension value's bar by this id.
export function dimensionSeriesId(index: number): string {
  return `dim-${index}`;
}

export function determineMode(
  chartType: TDDChart,
  data: TimeSeriesPoint[],
): ChartMode {
  if (chartType === TDDChart.LINE) {
    return "line";
  }
  return data.length >= LINE_MODE_MIN_POINTS ? "line" : "bar";
}

/**
 * Resolves the adaptive chart type once for all of an explore's measures, so its charts always share a type.
 * A dimension comparison is stacked only when the dimension values add up to each measure's total,
 * which the metrics view declares with `valid_percent_of_total`.
 * Ephemeral measures have no `valid_percent_of_total`, so they add up when their expression does.
 * Stacking a measure that doesn't add up, such as a rate or an average, would draw a total that doesn't exist,
 * so one such measure keeps every chart adaptive: lines, or bars when there are few points.
 */
export function resolveEffectiveChartType(
  chartType: TDDChart,
  hasDimensionComparison: boolean,
  measures: MetricsViewSpecMeasure[],
  ephemeralMeasures: EphemeralMeasureDef[] = [],
): TDDChart {
  if (!isAdaptiveChartType(chartType) || !hasDimensionComparison) {
    return chartType;
  }
  const summable = new Set(
    measures.filter((m) => m.validPercentOfTotal).map((m) => m.name),
  );
  // Ephemeral measures only reference the metrics view's measures.
  for (const { name, expression } of ephemeralMeasures) {
    if (
      expressionSumsAcrossDimensionValues(expression, (ref) =>
        summable.has(ref),
      )
    ) {
      summable.add(name);
    }
  }
  return measures.every((m) => summable.has(m.name))
    ? TDDChart.STACKED_BAR
    : chartType;
}

export function usesVegaRenderer(effectiveChartType: TDDChart): boolean {
  return (
    !isAdaptiveChartType(effectiveChartType) &&
    effectiveChartType !== TDDChart.LINE
  );
}

export function computeTooltipDelta(point: TimeSeriesPoint | null) {
  const currentValue = point?.value ?? null;
  const comparisonValue = point?.comparisonValue ?? null;
  const delta =
    currentValue !== null && comparisonValue !== null && comparisonValue !== 0
      ? (currentValue - comparisonValue) / comparisonValue
      : null;
  return {
    currentValue,
    comparisonValue,
    deltaLabel:
      delta !== null
        ? numberPartsToString(formatMeasurePercentageDifference(delta))
        : null,
    deltaPositive: delta !== null && delta >= 0,
  };
}
