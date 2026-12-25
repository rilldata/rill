// Headless VBI visualization module (opt-in, zero impact on default Vega-Lite paths)

export { default as VbiChannelShelves } from "./VbiChannelShelves.svelte";
export { default as VbiChartCanvas } from "./VbiChartCanvas.svelte";
export { default as VbiChartWorkbench } from "./VbiChartWorkbench.svelte";
export { default as VbiFilterTree } from "./VbiFilterTree.svelte";

export {
  VBI_CATEGORY_LABELS,
  getFeaturedVbiChartTypes,
  getVbiChartCatalog,
  getVbiChartTypeMeta,
  isChartTypeCompatibleWithFields,
} from "./chart-catalog";

export {
  createDefaultVbiDSLFromRows,
  createDefaultVbiDSLFromSchema,
  createVbiDSLFromRillChartSpec,
  extractVbiPayloadFromChartSpec,
  flattenDimensions,
  flattenMeasures,
  inferSchemaFromRows,
  isRillStructType,
  isVbiChartDSL,
  mapRillChartTypeToVbiChartType,
  mapRillStructTypeToVbiSchema,
  mapRillTypeCodeToVbiFieldType,
  parseSafeNumericString,
  resolveVbiSchemaInput,
  validateVbiChartDSL,
  type DefaultVbiDslOptions,
} from "./dsl";

export {
  HAVING_AGG_OPTIONS,
  appendClauseToGroup,
  applyFilterTreeToBuilder,
  countFilterLeaves,
  createDefaultFilterLeaf,
  createEmptyFilterGroup,
  formatFilterExpression,
  getOperatorOption,
  getOperatorsForFieldType,
  isFilterGroup,
  pruneExecutableFilterTree,
  removeClauseFromTree,
  toggleGroupOperator,
  unwrapGroupInTree,
  updateLeafInTree,
  type VbiFilterLogicOp,
  type VbiFilterOperatorOption,
  type VbiFilterRole,
  type VbiFilterTreeClause,
  type VbiFilterTreeGroup,
  type VbiFilterTreeLeaf,
  type VbiHavingAggFunc,
} from "./filter-tree-model";

export {
  compileVbiQueryToDuckDBSql,
  createInMemoryVbiContext,
  createRillMetricsViewVbiConnector,
  createVbiContextFromConnector,
  isDetailVQuery,
  mapVQueryDateGranularityToRillTimeGrain,
  translateVQueryHavingToRillExpression,
  translateVQueryToRillAggregationRequest,
  translateVQueryToRillRowsRequest,
  translateVQueryWhereToRillExpression,
  type InMemoryVbiContext,
  type RillMetricsViewSecurityContext,
  type RillMetricsViewVbiConnectorOptions,
  type RillRowProjection,
  type TranslatedRillAggregationQuery,
  type TranslatedRillRowsQuery,
  type VbiConnectorContext,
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
  VbiSchemaInput,
  VbiValidationIssue,
  VbiValidationResult,
} from "./types";
