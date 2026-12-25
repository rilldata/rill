import {
  createAndExpression,
  createBinaryExpression,
  createInExpression,
  createLikeExpression,
  createOrExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  queryServiceMetricsViewAggregation,
  queryServiceMetricsViewRows,
  queryServiceMetricsViewSchema,
  V1BuiltinMeasure,
  V1Operation,
  V1TimeGrain,
  type V1Expression,
  type V1MetricsViewAggregationDimension,
  type V1MetricsViewAggregationMeasure,
  type V1MetricsViewAggregationRequest,
  type V1MetricsViewAggregationSort,
  type V1MetricsViewRowsRequest,
  type V1MetricsViewSort,
  type V1StructType,
  type V1TimeRange,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { VBIConnector, VBIQueryResult } from "@visactor/vbi";
import type { VQueryDSL } from "@visactor/vquery";
import {
  mapRillStructTypeToVbiSchema,
  parseSafeNumericString,
  resolveVbiSchemaInput,
} from "./dsl";
import type { VbiSchemaInput } from "./types";

type VQuerySelectItem = VQueryDSL["select"][number];
type VQueryWhereClause = NonNullable<VQueryDSL["where"]>["conditions"][number];
type VQueryHavingClause = NonNullable<
  VQueryDSL["having"]
>["conditions"][number];
type VbiCellValue = string | number | boolean | null | undefined;

const VQUERY_DATE_GRANULARITY_TO_RILL_TIME_GRAIN: Record<string, V1TimeGrain> =
  {
    to_year: V1TimeGrain.TIME_GRAIN_YEAR,
    toYear: V1TimeGrain.TIME_GRAIN_YEAR,
    to_quarter: V1TimeGrain.TIME_GRAIN_QUARTER,
    toQuarter: V1TimeGrain.TIME_GRAIN_QUARTER,
    to_month: V1TimeGrain.TIME_GRAIN_MONTH,
    toMonth: V1TimeGrain.TIME_GRAIN_MONTH,
    to_week: V1TimeGrain.TIME_GRAIN_WEEK,
    toWeek: V1TimeGrain.TIME_GRAIN_WEEK,
    to_day: V1TimeGrain.TIME_GRAIN_DAY,
    toDay: V1TimeGrain.TIME_GRAIN_DAY,
    to_hour: V1TimeGrain.TIME_GRAIN_HOUR,
    toHour: V1TimeGrain.TIME_GRAIN_HOUR,
    to_minute: V1TimeGrain.TIME_GRAIN_MINUTE,
    toMinute: V1TimeGrain.TIME_GRAIN_MINUTE,
    to_second: V1TimeGrain.TIME_GRAIN_SECOND,
    toSecond: V1TimeGrain.TIME_GRAIN_SECOND,
  };

/**
 * Optional row-level security predicates merged with the RuntimeClient's native
 * auth/JWT security context on every Rill MetricsView query.
 */
export interface RillMetricsViewSecurityContext {
  where?: V1Expression;
  whereSql?: string;
}

/**
 * Configuration for creating a native Rill MetricsView `VBIConnector`.
 */
export interface RillMetricsViewVbiConnectorOptions {
  /** Native Rill `RuntimeClient` carrying `instanceId`, auth/JWT, and request queueing. */
  client: RuntimeClient;
  /** Target Rill MetricsView resource name. */
  metricsView: string;
  /** Native Rill time range (start/end/isoDuration/timeZone/timeDimension). */
  timeRange?: V1TimeRange;
  /** Optional comparison time range for period-over-period comparisons. */
  comparisonTimeRange?: V1TimeRange;
  /** Optional base Rill WHERE expression (e.g. dashboard/canvas global filters). */
  baseWhere?: V1Expression;
  /** Optional raw SQL WHERE predicate passed through to `whereSql`. */
  whereSql?: string;
  /** Optional base Rill HAVING expression merged via AND with VBI HAVING filters. */
  baseHaving?: V1Expression;
  /** Time zone used for time-grained dimensions and row queries (defaults to `timeRange?.timeZone ?? "UTC"`). */
  timeZone?: string;
  /** Optional time dimension name forwarded to `queryServiceMetricsViewRows`. */
  timeDimension?: string;
  /** Optional Rill query priority. */
  priority?: number;
  /** Optional exact-expression evaluation flag (`exact` on MetricsViewAggregation). */
  exact?: boolean;
  /** Optional row-level security context combined via AND with base/VBI filters. */
  security?: RillMetricsViewSecurityContext;
  /**
   * Optional list of measure names defined on the MetricsView.
   * When omitted, standard metric fields are queried directly by name while
   * `field: "*"` count or `count_distinct` selects use Rill builtin measures.
   */
  metricsViewMeasures?: readonly string[];
  /**
   * Optional pre-resolved schema (either `VbiColumnSchema[]` or Rill `V1StructType`).
   * When omitted, `discoverSchema()` fetches live column types via `queryServiceMetricsViewSchema`.
   */
  schema?: VbiSchemaInput;
}

export interface RillRowProjection {
  outputKey: string;
  rillKey: string;
  fallbackKey?: string;
}

export interface TranslatedRillAggregationQuery {
  request: Omit<V1MetricsViewAggregationRequest, "instanceId">;
  projections: RillRowProjection[];
}

export interface TranslatedRillRowsQuery {
  request: Omit<V1MetricsViewRowsRequest, "instanceId">;
  projections: RillRowProjection[];
}

/**
 * Maps a VQuery/VBI date granularity (`to_year..to_second` or `toYear..toSecond`)
 * to Rill's native `V1TimeGrain` enum.
 */
export function mapVQueryDateGranularityToRillTimeGrain(
  granularity: string,
): V1TimeGrain | undefined {
  return VQUERY_DATE_GRANULARITY_TO_RILL_TIME_GRAIN[granularity];
}

function isEmptyExpression(expr: V1Expression | undefined): boolean {
  if (!expr) return true;
  if (expr.ident !== undefined || expr.val !== undefined || expr.subquery) {
    return false;
  }
  if (!expr.cond) return true;
  const exprs = expr.cond.exprs;
  if (
    (expr.cond.op === V1Operation.OPERATION_AND ||
      expr.cond.op === V1Operation.OPERATION_OR) &&
    (!exprs || exprs.length === 0)
  ) {
    return true;
  }
  return false;
}

function combineRillExpressions(
  ...exprs: Array<V1Expression | undefined>
): V1Expression | undefined {
  const valid = exprs.filter(
    (expr): expr is V1Expression => !isEmptyExpression(expr),
  );
  if (valid.length === 0) return undefined;
  if (valid.length === 1) return valid[0];
  return createAndExpression(valid);
}

function combineWhereSql(
  ...clauses: Array<string | undefined>
): string | undefined {
  const valid = clauses
    .map((c) => c?.trim())
    .filter((c): c is string => Boolean(c));
  if (valid.length === 0) return undefined;
  if (valid.length === 1) return valid[0];
  return valid.map((c) => `(${c})`).join(" AND ");
}

function translateFilterLeafToRillExpression(
  ident: string,
  op: string,
  value: unknown,
): V1Expression | undefined {
  switch (op) {
    case "=":
      if (Array.isArray(value)) {
        return value.length > 0 ? createInExpression(ident, value) : undefined;
      }
      if (value === null) {
        return createInExpression(ident, [null]);
      }
      return createBinaryExpression(ident, V1Operation.OPERATION_EQ, value);

    case "!=":
      if (Array.isArray(value)) {
        return value.length > 0
          ? createInExpression(ident, value, true)
          : undefined;
      }
      if (value === null) {
        return createInExpression(ident, [null], true);
      }
      return createBinaryExpression(ident, V1Operation.OPERATION_NEQ, value);

    case ">":
      return createBinaryExpression(ident, V1Operation.OPERATION_GT, value);

    case ">=":
      return createBinaryExpression(ident, V1Operation.OPERATION_GTE, value);

    case "<":
      return createBinaryExpression(ident, V1Operation.OPERATION_LT, value);

    case "<=":
      return createBinaryExpression(ident, V1Operation.OPERATION_LTE, value);

    case "in": {
      const vals = Array.isArray(value) ? value : [value];
      return vals.length > 0 ? createInExpression(ident, vals) : undefined;
    }

    case "not in": {
      const vals = Array.isArray(value) ? value : [value];
      return vals.length > 0
        ? createInExpression(ident, vals, true)
        : undefined;
    }

    case "is null":
      return createInExpression(ident, [null]);

    case "is not null":
      return createInExpression(ident, [null], true);

    case "like":
    case "ilike":
      return createLikeExpression(ident, String(value ?? ""));

    case "not like":
    case "not ilike":
      return createLikeExpression(ident, String(value ?? ""), true);

    case "contains":
    case "icontains":
      return createLikeExpression(ident, `%${String(value ?? "")}%`);

    case "not contains":
    case "not icontains":
      return createLikeExpression(ident, `%${String(value ?? "")}%`, true);

    case "between":
    case "not between": {
      if (!Array.isArray(value) || value.length < 2) {
        return undefined;
      }
      const [min, max] = value;
      const hasMin = min !== undefined && min !== null && min !== "";
      const hasMax = max !== undefined && max !== null && max !== "";
      if (op === "between") {
        const bounds: V1Expression[] = [];
        if (hasMin) {
          bounds.push(
            createBinaryExpression(ident, V1Operation.OPERATION_GTE, min),
          );
        }
        if (hasMax) {
          bounds.push(
            createBinaryExpression(ident, V1Operation.OPERATION_LTE, max),
          );
        }
        return combineRillExpressions(...bounds);
      }
      const outside: V1Expression[] = [];
      if (hasMin) {
        outside.push(
          createBinaryExpression(ident, V1Operation.OPERATION_LT, min),
        );
      }
      if (hasMax) {
        outside.push(
          createBinaryExpression(ident, V1Operation.OPERATION_GT, max),
        );
      }
      if (outside.length === 0) return undefined;
      if (outside.length === 1) return outside[0];
      return createOrExpression(outside);
    }

    default:
      return undefined;
  }
}

function translateWhereClause(
  clause: VQueryWhereClause,
): V1Expression | undefined {
  if ("conditions" in clause) {
    const children = clause.conditions
      .map(translateWhereClause)
      .filter((expr): expr is V1Expression => expr !== undefined);
    if (children.length === 0) return undefined;
    if (children.length === 1) return children[0];
    return clause.op === "or"
      ? createOrExpression(children)
      : createAndExpression(children);
  }

  return translateFilterLeafToRillExpression(
    String(clause.field),
    clause.op,
    "value" in clause ? clause.value : undefined,
  );
}

/**
 * Translates a recursive VQuery `where` tree (nested AND/OR groups + comparison,
 * set, null, pattern, and range operators) into Rill's native `V1Expression`.
 */
export function translateVQueryWhereToRillExpression(
  where: VQueryDSL["where"] | undefined,
): V1Expression | undefined {
  if (
    !where ||
    !Array.isArray(where.conditions) ||
    where.conditions.length === 0
  ) {
    return undefined;
  }
  return translateWhereClause(where);
}

function translateHavingClause(
  clause: VQueryHavingClause,
  resolveField: (field: string) => string,
): V1Expression | undefined {
  if ("conditions" in clause) {
    const children = clause.conditions
      .map((child) => translateHavingClause(child, resolveField))
      .filter((expr): expr is V1Expression => expr !== undefined);
    if (children.length === 0) return undefined;
    if (children.length === 1) return children[0];
    return clause.op === "or"
      ? createOrExpression(children)
      : createAndExpression(children);
  }

  return translateFilterLeafToRillExpression(
    resolveField(String(clause.field)),
    clause.op,
    "value" in clause ? clause.value : undefined,
  );
}

/**
 * Translates a recursive VQuery `having` tree into Rill's native `V1Expression`.
 */
export function translateVQueryHavingToRillExpression(
  having: VQueryDSL["having"] | undefined,
  resolveField: (field: string) => string = (field) => field,
): V1Expression | undefined {
  if (
    !having ||
    !Array.isArray(having.conditions) ||
    having.conditions.length === 0
  ) {
    return undefined;
  }
  return translateHavingClause(having, resolveField);
}

/**
 * Determines whether a `VQueryDSL` represents a raw row-level detail query
 * (`queryMode: "detail"`) rather than a grouped aggregation query.
 */
export function isDetailVQuery(queryDSL: VQueryDSL): boolean {
  if (Array.isArray(queryDSL.groupBy)) {
    return false;
  }
  if (queryDSL.having && queryDSL.having.conditions.length > 0) {
    return false;
  }
  const hasAggregateSelect = queryDSL.select.some(
    (item) =>
      typeof item === "object" &&
      item !== null &&
      "aggr" in item &&
      item.aggr !== undefined,
  );
  return !hasAggregateSelect;
}

function isObjectSelectItem(
  item: VQuerySelectItem,
): item is Exclude<VQuerySelectItem, string> {
  return typeof item === "object" && item !== null;
}

/**
 * Translates a `VQueryDSL` aggregation query + native Rill context into a
 * `V1MetricsViewAggregationRequest` and output column projection plan.
 */
export function translateVQueryToRillAggregationRequest(
  queryDSL: VQueryDSL,
  options: RillMetricsViewVbiConnectorOptions,
): TranslatedRillAggregationQuery {
  const dimensions: V1MetricsViewAggregationDimension[] = [];
  const measures: V1MetricsViewAggregationMeasure[] = [];
  const projections: RillRowProjection[] = [];
  const aliasToRillKey = new Map<string, string>();
  const fieldToMeasureKey = new Map<string, string>();
  const addedMeasureNames = new Set<string>();
  const knownMeasures = options.metricsViewMeasures
    ? new Set(options.metricsViewMeasures)
    : undefined;
  const resolvedTimeZone =
    options.timeZone ?? options.timeRange?.timeZone ?? "UTC";

  for (const item of queryDSL.select) {
    if (typeof item === "string") {
      if (item === "*") continue;
      dimensions.push({ name: item });
      aliasToRillKey.set(item, item);
      projections.push({ outputKey: item, rillKey: item });
      continue;
    }

    if (!isObjectSelectItem(item)) continue;

    // 1) Calculated SQL expression measure
    if ("expr" in item && typeof item.expr === "string") {
      const measureName = item.alias;
      measures.push({
        name: measureName,
        expression: { expression: item.expr },
      });
      aliasToRillKey.set(measureName, measureName);
      projections.push({ outputKey: measureName, rillKey: measureName });
      continue;
    }

    const fieldName = String(item.field);
    const outputKey = item.alias ?? fieldName;
    const aggr = item.aggr;

    // 2) Dimension (plain or time-grained)
    if (!aggr) {
      const dim: V1MetricsViewAggregationDimension = {
        name: fieldName,
        ...(item.alias && item.alias !== fieldName
          ? { alias: item.alias }
          : {}),
      };
      dimensions.push(dim);
      const rillKey = dim.alias ?? fieldName;
      aliasToRillKey.set(outputKey, rillKey);
      aliasToRillKey.set(fieldName, rillKey);
      projections.push({ outputKey, rillKey, fallbackKey: fieldName });
      continue;
    }

    const timeGrain = mapVQueryDateGranularityToRillTimeGrain(aggr.func);
    if (timeGrain) {
      const dim: V1MetricsViewAggregationDimension = {
        name: fieldName,
        timeGrain,
        timeZone: resolvedTimeZone,
        ...(item.alias && item.alias !== fieldName
          ? { alias: item.alias }
          : {}),
      };
      dimensions.push(dim);
      const rillKey = dim.alias ?? fieldName;
      aliasToRillKey.set(outputKey, rillKey);
      aliasToRillKey.set(fieldName, rillKey);
      projections.push({ outputKey, rillKey, fallbackKey: fieldName });
      continue;
    }

    // 3) Measure aggregation
    const filter =
      "when" in item && item.when
        ? translateVQueryWhereToRillExpression(item.when)
        : undefined;
    const isKnownMetricsViewMeasure = knownMeasures
      ? knownMeasures.has(fieldName)
      : false;

    if (
      aggr.func === "count" &&
      (fieldName === "*" || !isKnownMetricsViewMeasure)
    ) {
      const measureName =
        item.alias ?? (fieldName === "*" ? "__count" : `${fieldName}__count`);
      if (!addedMeasureNames.has(measureName)) {
        measures.push({
          name: measureName,
          builtinMeasure: V1BuiltinMeasure.BUILTIN_MEASURE_COUNT,
          ...(filter ? { filter } : {}),
        });
        addedMeasureNames.add(measureName);
      }
      aliasToRillKey.set(outputKey, measureName);
      fieldToMeasureKey.set(fieldName, measureName);
      projections.push({ outputKey, rillKey: measureName });
      continue;
    }

    if (aggr.func === "count_distinct" && !isKnownMetricsViewMeasure) {
      const measureName = item.alias ?? `${fieldName}__distinct_count`;
      if (!addedMeasureNames.has(measureName)) {
        measures.push({
          name: measureName,
          builtinMeasure: V1BuiltinMeasure.BUILTIN_MEASURE_COUNT_DISTINCT,
          builtinMeasureArgs: [fieldName],
          ...(filter ? { filter } : {}),
        });
        addedMeasureNames.add(measureName);
      }
      aliasToRillKey.set(outputKey, measureName);
      fieldToMeasureKey.set(fieldName, measureName);
      projections.push({ outputKey, rillKey: measureName });
      continue;
    }

    // Native MetricsView measure reference
    const rillMeasureName = fieldName;
    if (!addedMeasureNames.has(rillMeasureName) || filter) {
      measures.push({
        name: rillMeasureName,
        ...(filter ? { filter } : {}),
      });
      addedMeasureNames.add(rillMeasureName);
    }
    aliasToRillKey.set(outputKey, rillMeasureName);
    aliasToRillKey.set(fieldName, rillMeasureName);
    fieldToMeasureKey.set(fieldName, rillMeasureName);
    projections.push({
      outputKey,
      rillKey: rillMeasureName,
      fallbackKey: outputKey,
    });
  }

  const where = combineRillExpressions(
    options.baseWhere,
    options.security?.where,
    translateVQueryWhereToRillExpression(queryDSL.where),
  );
  const whereSql = combineWhereSql(
    options.whereSql,
    options.security?.whereSql,
  );
  const having = combineRillExpressions(
    options.baseHaving,
    translateVQueryHavingToRillExpression(
      queryDSL.having,
      (field) =>
        aliasToRillKey.get(field) ?? fieldToMeasureKey.get(field) ?? field,
    ),
  );

  const sort: V1MetricsViewAggregationSort[] | undefined =
    queryDSL.orderBy && queryDSL.orderBy.length > 0
      ? queryDSL.orderBy.map((order) => {
          const orderField = String(order.field);
          return {
            name: aliasToRillKey.get(orderField) ?? orderField,
            desc: order.order === "desc",
          };
        })
      : undefined;

  const request: Omit<V1MetricsViewAggregationRequest, "instanceId"> = {
    metricsView: options.metricsView,
    ...(dimensions.length > 0 ? { dimensions } : {}),
    ...(measures.length > 0 ? { measures } : {}),
    ...(options.timeRange ? { timeRange: options.timeRange } : {}),
    ...(options.comparisonTimeRange
      ? { comparisonTimeRange: options.comparisonTimeRange }
      : {}),
    ...(where ? { where } : {}),
    ...(whereSql ? { whereSql } : {}),
    ...(having ? { having } : {}),
    ...(sort ? { sort } : {}),
    ...(queryDSL.limit !== undefined ? { limit: String(queryDSL.limit) } : {}),
    ...(options.priority !== undefined ? { priority: options.priority } : {}),
    ...(options.exact !== undefined ? { exact: options.exact } : {}),
  };

  return { request, projections };
}

/**
 * Translates a `VQueryDSL` detail-mode query (`queryMode: "detail"`) + native
 * Rill context into a `V1MetricsViewRowsRequest` and output projection plan.
 */
export function translateVQueryToRillRowsRequest(
  queryDSL: VQueryDSL,
  options: RillMetricsViewVbiConnectorOptions,
): TranslatedRillRowsQuery {
  const projections: RillRowProjection[] = [];
  const aliasToField = new Map<string, string>();

  for (const item of queryDSL.select) {
    if (typeof item === "string") {
      if (item === "*") continue;
      aliasToField.set(item, item);
      projections.push({ outputKey: item, rillKey: item });
      continue;
    }

    if (!isObjectSelectItem(item) || !("field" in item) || !item.field) {
      continue;
    }

    const fieldName = String(item.field);
    if (fieldName === "*") continue;
    const outputKey = item.alias ?? fieldName;
    aliasToField.set(outputKey, fieldName);
    projections.push({ outputKey, rillKey: fieldName, fallbackKey: outputKey });
  }

  const where = combineRillExpressions(
    options.baseWhere,
    options.security?.where,
    translateVQueryWhereToRillExpression(queryDSL.where),
  );

  const sort: V1MetricsViewSort[] | undefined =
    queryDSL.orderBy && queryDSL.orderBy.length > 0
      ? queryDSL.orderBy.map((order) => {
          const orderField = String(order.field);
          return {
            name: aliasToField.get(orderField) ?? orderField,
            ascending: order.order !== "desc",
          };
        })
      : undefined;

  const timeZone = options.timeZone ?? options.timeRange?.timeZone;
  const timeDimension =
    options.timeDimension ?? options.timeRange?.timeDimension;

  const request: Omit<V1MetricsViewRowsRequest, "instanceId"> = {
    metricsViewName: options.metricsView,
    ...(options.timeRange?.start ? { timeStart: options.timeRange.start } : {}),
    ...(options.timeRange?.end ? { timeEnd: options.timeRange.end } : {}),
    ...(timeZone ? { timeZone } : {}),
    ...(timeDimension ? { timeDimension } : {}),
    ...(where ? { where } : {}),
    ...(sort ? { sort } : {}),
    ...(queryDSL.limit !== undefined ? { limit: queryDSL.limit } : {}),
    ...(options.priority !== undefined ? { priority: options.priority } : {}),
  };

  return { request, projections };
}

function normalizeCellValue(
  value: unknown,
  expectNumber: boolean,
): VbiCellValue {
  if (value === null || value === undefined) return null;
  if (value instanceof Date) return value.toISOString();
  if (typeof value === "number" || typeof value === "boolean") {
    return value;
  }
  if (typeof value === "string") {
    if (expectNumber) {
      const coerced = parseSafeNumericString(value);
      if (coerced !== null) return coerced;
    }
    return value;
  }
  return String(value);
}

function projectRillRows(
  rows: readonly Record<string, unknown>[],
  projections: readonly RillRowProjection[],
  numericKeys: ReadonlySet<string>,
): VBIQueryResult["dataset"] {
  if (projections.length === 0) {
    return rows.map((row) => {
      const out: Record<string, VbiCellValue> = {};
      for (const [key, value] of Object.entries(row)) {
        out[key] = normalizeCellValue(value, numericKeys.has(key));
      }
      return out;
    });
  }

  return rows.map((row) => {
    const out: Record<string, VbiCellValue> = {};
    for (const proj of projections) {
      const rawValue =
        proj.rillKey in row
          ? row[proj.rillKey]
          : proj.fallbackKey && proj.fallbackKey in row
            ? row[proj.fallbackKey]
            : row[proj.outputKey];
      const expectNumber =
        numericKeys.has(proj.outputKey) ||
        numericKeys.has(proj.rillKey) ||
        (proj.fallbackKey ? numericKeys.has(proj.fallbackKey) : false);
      out[proj.outputKey] = normalizeCellValue(rawValue, expectNumber);
    }
    return out;
  });
}

function collectNumericKeys(
  vbiSchema: readonly { name: string; type: string }[] | undefined,
  rillSchema: V1StructType | undefined,
): Set<string> {
  const numericKeys = new Set<string>();
  if (vbiSchema) {
    for (const col of vbiSchema) {
      if (col.type === "number") {
        numericKeys.add(col.name);
      }
    }
  }
  if (rillSchema) {
    for (const col of mapRillStructTypeToVbiSchema(rillSchema)) {
      if (col.type === "number") {
        numericKeys.add(col.name);
      }
    }
  }
  return numericKeys;
}

/**
 * Creates a first-class Rill MetricsView `VBIConnector` that executes VBI queries
 * directly against Rill's native OLAP runtime (DuckDB / ClickHouse / Pinot / Druid)
 * using `RuntimeClient`, `queryServiceMetricsViewSchema`,
 * `queryServiceMetricsViewAggregation`, and `queryServiceMetricsViewRows`.
 */
export function createRillMetricsViewVbiConnector(
  options: RillMetricsViewVbiConnectorOptions,
): VBIConnector {
  const explicitSchema = resolveVbiSchemaInput(options.schema);

  return {
    discoverSchema: async () => {
      if (explicitSchema) {
        return explicitSchema.map(({ name, type }) => ({ name, type }));
      }
      const response = await queryServiceMetricsViewSchema(options.client, {
        metricsViewName: options.metricsView,
        ...(options.priority !== undefined
          ? { priority: options.priority }
          : {}),
      });
      return mapRillStructTypeToVbiSchema(response.schema).map(
        ({ name, type }) => ({ name, type }),
      );
    },

    query: async ({ queryDSL, schema, signal }): Promise<VBIQueryResult> => {
      signal?.throwIfAborted();

      if (isDetailVQuery(queryDSL)) {
        const { request, projections } = translateVQueryToRillRowsRequest(
          queryDSL,
          options,
        );
        const response = await queryServiceMetricsViewRows(
          options.client,
          request,
          { signal },
        );
        signal?.throwIfAborted();
        const numericKeys = collectNumericKeys(schema, undefined);
        return {
          dataset: projectRillRows(
            response.data ?? [],
            projections,
            numericKeys,
          ),
        };
      }

      const { request, projections } = translateVQueryToRillAggregationRequest(
        queryDSL,
        options,
      );
      const response = await queryServiceMetricsViewAggregation(
        options.client,
        request,
        { signal },
      );
      signal?.throwIfAborted();
      const numericKeys = collectNumericKeys(schema, response.schema);
      return {
        dataset: projectRillRows(response.data ?? [], projections, numericKeys),
      };
    },
  };
}
