import type {
  CartesianChartProvider,
  CartesianChartSpec,
  CircularChartProvider,
  CircularChartSpec,
  ComboChartProvider,
  ComboChartSpec,
  FunnelChartProvider,
  FunnelChartSpec,
  HeatmapChartProvider,
  HeatmapChartSpec,
  ScatterPlotChartProvider,
  ScatterPlotChartSpec,
} from "@rilldata/web-common/features/components/charts";
import type { EphemeralMeasureSpec } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import type {
  V1Expression,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationResponse,
  V1MetricsViewAggregationSort,
  V1ThemeChartStyle,
} from "@rilldata/web-common/runtime-client";
import {
  type MetricsViewSpecDimension,
  type MetricsViewSpecMeasure,
  type V1MetricsViewAggregationResponseDataItem,
} from "@rilldata/web-common/runtime-client";
import type { Color } from "chroma-js";
import type { Readable } from "svelte/store";
import type { ColorScheme } from "vega";
import type { TimeUnit } from "vega-lite/types_unstable/timeunit.js";

export type ChartProvider =
  | CartesianChartProvider
  | CircularChartProvider
  | ComboChartProvider
  | FunnelChartProvider
  | HeatmapChartProvider
  | ScatterPlotChartProvider;

export type ChartSpecBase =
  | CartesianChartSpec
  | CircularChartSpec
  | FunnelChartSpec
  | HeatmapChartSpec
  | ComboChartSpec
  | ScatterPlotChartSpec;

export type ChartSpec = ChartSpecBase & {
  vl_config?: string;
};

interface TimeRange {
  time_range: {
    start: string;
    end: string;
  };
}

export type ChartSpecAI =
  | { chart_type: "bar_chart"; spec: CartesianChartSpec & TimeRange }
  | { chart_type: "line_chart"; spec: CartesianChartSpec & TimeRange }
  | { chart_type: "area_chart"; spec: CartesianChartSpec & TimeRange }
  | { chart_type: "stacked_bar"; spec: CartesianChartSpec & TimeRange }
  | {
      chart_type: "stacked_bar_normalized";
      spec: CartesianChartSpec & TimeRange;
    }
  | { chart_type: "donut_chart"; spec: CircularChartSpec & TimeRange }
  | { chart_type: "pie_chart"; spec: CircularChartSpec & TimeRange }
  | { chart_type: "funnel_chart"; spec: FunnelChartSpec & TimeRange }
  | { chart_type: "heatmap"; spec: HeatmapChartSpec & TimeRange }
  | { chart_type: "combo_chart"; spec: ComboChartSpec & TimeRange }
  | { chart_type: "scatter_plot"; spec: ScatterPlotChartSpec & TimeRange };

export type ChartType =
  | "bar_chart"
  | "line_chart"
  | "area_chart"
  | "stacked_bar"
  | "stacked_bar_normalized"
  | "donut_chart"
  | "pie_chart"
  | "heatmap"
  | "funnel_chart"
  | "combo_chart"
  | "scatter_plot";

/**
 * A chart's data query combined with the queries it waits on; see `combineChartDataQuery`.
 * `isFetching` stays true until the data query has run, unless the spec keeps it from running.
 */
export type ChartDataQuery = Readable<{
  data: V1MetricsViewAggregationResponse | undefined;
  isFetching: boolean;
  error: Error | null;
}>;

export type ChartFieldsMap = Record<
  string,
  | MetricsViewSpecMeasure
  | MetricsViewSpecDimension
  | TimeDimensionDefinition
  | undefined
>;
export type ChartDataResult = {
  data: V1MetricsViewAggregationResponseDataItem[];
  isFetching: boolean;
  fields: ChartFieldsMap;
  error?: Error | null;
  theme: { primary: Color; secondary: Color };
  /** The project theme's chart style for the current mode; unset without a theme that has one. */
  chartTheme?: V1ThemeChartStyle;
  domainValues?: ChartDomainValues;
  isDarkMode: boolean;
  hasComparison?: boolean;
  /**
   * Multiplier for the chart's font sizes. The renderer multiplies the fixed
   * font sizes in the spec, so builders only need it where they measure text
   * or write a size as an expression.
   */
  textScale?: number;
};

export interface ChartDomainValues {
  [key: string]: string[] | number[] | undefined;
}

export interface TimeDimensionDefinition {
  field: string;
  displayName: string;
  timeUnit?: TimeUnit;
  format?: string;
}

export enum ChartSortType {
  X_ASC = "x",
  X_DESC = "-x",
  Y_ASC = "y",
  Y_DESC = "-y",
  Y_DELTA_ASC = "y_delta",
  Y_DELTA_DESC = "-y_delta",
  // Delta sorts by the measure when it sits on the x channel (horizontal bars).
  X_DELTA_ASC = "x_delta",
  X_DELTA_DESC = "-x_delta",
  COLOR_ASC = "color",
  COLOR_DESC = "-color",
  MEASURE_ASC = "measure",
  MEASURE_DESC = "-measure",
  CUSTOM = "custom",
}

export type ChartSortDirectionOptions = `${ChartSortType}`;

export type ChartSortDirection =
  | Exclude<ChartSortDirectionOptions, "custom">
  | string[];

export type ChartLegend = "none" | "top" | "bottom" | "left" | "right";

interface NominalFieldConfig {
  sort?: ChartSortDirection;
  limit?: number;
  showNull?: boolean;
  /** Axis label rotation in degrees; unset lays out categorical x-axis labels automatically */
  labelAngle?: number;
  legendOrientation?: ChartLegend;
  colorMapping?: ColorMapping;
  /** Explicit dimension values to use (skips topN query) */
  values?: string[];
}

interface MarkFieldConfig {
  mark?: "bar" | "line";
}

interface TimeFieldConfig {
  timeUnit?: string; // For temporal fields
}

interface QuantitativeFieldConfig {
  zeroBasedOrigin?: boolean; // Default is false
  min?: number;
  max?: number;
  showTotal?: boolean;
  colorRange?: ColorRangeMapping;
}

interface BaseFieldConfig {
  field: string;
  type: "quantitative" | "ordinal" | "nominal" | "temporal" | "value";
  showAxisTitle?: boolean; // Default is false
  axisOrient?: "top" | "bottom" | "left" | "right" | "none";
  fields?: string[]; // To support multi metric chart variants
}

export type FieldConfig<
  TInclude extends "nominal" | "quantitative" | "time" | "mark" =
    | "nominal"
    | "quantitative"
    | "time"
    | "mark",
> = BaseFieldConfig &
  ("nominal" extends TInclude ? NominalFieldConfig : object) &
  ("quantitative" extends TInclude ? QuantitativeFieldConfig : object) &
  ("time" extends TInclude ? TimeFieldConfig : object) &
  ("mark" extends TInclude ? MarkFieldConfig : object);

export interface CommonChartProperties {
  metrics_view: string;
  // Ad-hoc measures derived from existing measures via an arithmetic
  // expression; measure fields may name them.
  adhoc_measures?: EphemeralMeasureSpec[];
  // Measures to request with `exact: true`. Not a YAML property: injected by
  // the surface that renders the chart from the viewer's exact selection.
  exact_measures?: string[];
  tooltip?: FieldConfig;
  vl_config?: string;
}

/** Temporary solution for the lack of vega lite type exports */
export interface TooltipValue {
  title?: string;
  field: string;
  format?: string;
  formatType?: string;
  type: "quantitative" | "ordinal" | "temporal" | "nominal";
}

export interface ChartQueryConfig {
  measures: V1MetricsViewAggregationMeasure[];
  dimensions: V1MetricsViewAggregationDimension[];
  sort?: V1MetricsViewAggregationSort[];
  where?: V1Expression;
  limit?: string;
}

export type ColorMapping = { value: string; color: string }[];

export type ColorRangeMapping =
  | {
      mode: "scheme";
      scheme: ColorScheme | "sequential" | "diverging";
    }
  | {
      mode: "gradient";
      start: string;
      end: string;
    };
