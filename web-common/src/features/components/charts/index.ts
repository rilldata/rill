// Components
export { default as Chart } from "./Chart.svelte";
export { default as ChartContainer } from "./ChartContainer.svelte";

// Providers
export { CartesianChartProvider } from "./cartesian/CartesianChartProvider";
export type {
  CartesianChartDefaultOptions,
  CartesianChartSpec,
} from "./cartesian/CartesianChartProvider";

export { CircularChartProvider } from "./circular/CircularChartProvider";
export type {
  CircularChartDefaultOptions,
  CircularChartSpec,
} from "./circular/CircularChartProvider";

export { ComboChartProvider } from "./combo/ComboChartProvider";
export type {
  ComboChartDefaultOptions,
  ComboChartSpec,
} from "./combo/ComboChartProvider";

export { FunnelChartProvider } from "./funnel/FunnelChartProvider";
export type {
  FunnelChartDefaultOptions,
  FunnelChartSpec,
} from "./funnel/FunnelChartProvider";

export { HeatmapChartProvider } from "./heatmap/HeatmapChartProvider";
export type {
  HeatmapChartDefaultOptions,
  HeatmapChartSpec,
} from "./heatmap/HeatmapChartProvider";

export { ScatterPlotChartProvider } from "./scatter/ScatterPlotChartProvider";
export type { ScatterPlotChartSpec } from "./scatter/ScatterPlotChartProvider";

// Opt-in Headless VBI visualization module
export {
  VbiChartCanvas,
  VbiChartWorkbench,
  compileVbiQueryToDuckDBSql,
  createDefaultVbiDSLFromRows,
  createInMemoryVbiContext,
  extractVbiPayloadFromChartSpec,
  getFeaturedVbiChartTypes,
  getVbiChartCatalog,
  inferSchemaFromRows,
  isChartTypeCompatibleWithFields,
  isVbiChartDSL,
  validateVbiChartDSL,
} from "./vbi";
export type {
  VbiChartTypeOption,
  VbiColumnSchema,
  VbiDuckDBSqlPreview,
  VbiOptInPayload,
  VbiRenderEvent,
  VbiRendererKind,
  VbiRendererMode,
  VbiRow,
  VbiValidationIssue,
  VbiValidationResult,
} from "./vbi";

// Types
export type {
  ChartDataResult,
  ChartDomainValues,
  ChartFieldsMap,
  ChartLegend,
  ChartSortDirection,
  ChartType,
  FieldConfig,
} from "./types";
