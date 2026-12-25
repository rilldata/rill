// Headless VBI visualization module (opt-in, zero impact on default Vega-Lite paths)

export { default as VbiChartCanvas } from "./VbiChartCanvas.svelte";
export { default as VbiChartWorkbench } from "./VbiChartWorkbench.svelte";

export {
  VBI_CATEGORY_LABELS,
  getFeaturedVbiChartTypes,
  getVbiChartCatalog,
  getVbiChartTypeMeta,
  isChartTypeCompatibleWithFields,
} from "./chart-catalog";

export {
  createDefaultVbiDSLFromRows,
  extractVbiPayloadFromChartSpec,
  inferSchemaFromRows,
  isVbiChartDSL,
  validateVbiChartDSL,
} from "./dsl";

export {
  compileVbiQueryToDuckDBSql,
  createInMemoryVbiContext,
  type InMemoryVbiContext,
} from "./connector";

export {
  buildVbiRenderSpec,
  ensureVSeedRegistered,
  mountVbiSurface,
  resolveRendererKind,
} from "./render";

export type {
  VbiBuiltRenderSpec,
  VbiChartCategory,
  VbiChartTypeOption,
  VbiColumnSchema,
  VbiDuckDBSqlPreview,
  VbiMountedSurface,
  VbiOptInPayload,
  VbiRenderEvent,
  VbiRendererKind,
  VbiRendererMode,
  VbiRow,
  VbiValidationIssue,
  VbiValidationResult,
} from "./types";
