import {
  TypeCode,
  type V1StructType,
} from "@rilldata/web-common/runtime-client";
import {
  getAvailableChartTypes,
  getMissingRequiredChannels,
  getRecommendedDimensionEncodingsForChartType,
  getRecommendedMeasureEncodingsForChartType,
  zVBIChartDSL,
  type VBIChartDSL,
  type VBIChartDSLInput,
  type VBIDimension,
  type VBIFieldType,
  type VBIMeasure,
} from "@visactor/vbi";
import type {
  VbiColumnSchema,
  VbiOptInPayload,
  VbiRow,
  VbiSchemaInput,
  VbiValidationIssue,
  VbiValidationResult,
} from "./types";

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const ISO_DATETIME_RE =
  /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?$/;
/**
 * Strict JSON numeric string matcher:
 * - Allows optional leading `-`, zero or non-zero-leading integer digits, optional fraction, optional exponent.
 * - Rejects leading-zero codes (`"00123"`, `"02138"`), leading `+` phone numbers (`"+14155550199"`),
 *   hex/binary/octal prefixes, NaN/Infinity, and whitespace-only values.
 */
const NUMERIC_STRING_RE = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/;
const MAX_SAFE_INTEGER_DIGITS = 15;

const RILL_NUMERIC_TYPE_CODES = new Set<TypeCode>([
  TypeCode.CODE_INT8,
  TypeCode.CODE_INT16,
  TypeCode.CODE_INT32,
  TypeCode.CODE_INT64,
  TypeCode.CODE_INT128,
  TypeCode.CODE_INT256,
  TypeCode.CODE_UINT8,
  TypeCode.CODE_UINT16,
  TypeCode.CODE_UINT32,
  TypeCode.CODE_UINT64,
  TypeCode.CODE_UINT128,
  TypeCode.CODE_UINT256,
  TypeCode.CODE_FLOAT32,
  TypeCode.CODE_FLOAT64,
  TypeCode.CODE_DECIMAL,
]);

export function flattenDimensions(
  tree: VBIChartDSL["dimensions"],
): VBIDimension[] {
  const result: VBIDimension[] = [];
  for (const node of tree) {
    if ("children" in node) {
      result.push(...flattenDimensions(node.children));
    } else {
      result.push(node);
    }
  }
  return result;
}

export function flattenMeasures(tree: VBIChartDSL["measures"]): VBIMeasure[] {
  const result: VBIMeasure[] = [];
  for (const node of tree) {
    if ("children" in node) {
      result.push(...flattenMeasures(node.children));
    } else {
      result.push(node);
    }
  }
  return result;
}

/**
 * Maps a Rill runtime `TypeCode` enum value to a VBI `VBIFieldType`.
 */
export function mapRillTypeCodeToVbiFieldType(
  code: TypeCode | undefined,
): VBIFieldType {
  if (!code) return "string";
  if (RILL_NUMERIC_TYPE_CODES.has(code)) return "number";
  if (code === TypeCode.CODE_DATE) return "date";
  if (code === TypeCode.CODE_TIMESTAMP) return "timestamp";
  if (code === TypeCode.CODE_TIME) return "datetime";
  return "string";
}

/**
 * Converts a native Rill `V1StructType` schema (from `queryServiceMetricsViewSchema`
 * or `queryServiceMetricsViewAggregation`) into VBI column metadata.
 */
export function mapRillStructTypeToVbiSchema(
  structType: V1StructType | undefined,
): VbiColumnSchema[] {
  const fields = structType?.fields;
  if (!Array.isArray(fields) || fields.length === 0) {
    return [];
  }

  const schema: VbiColumnSchema[] = [];
  for (const field of fields) {
    if (!field?.name) continue;
    schema.push({
      name: field.name,
      type: mapRillTypeCodeToVbiFieldType(field.type?.code),
      label: formatFieldLabel(field.name),
    });
  }
  return schema;
}

/** Type guard checking whether a schema input is a native Rill `V1StructType`. */
export function isRillStructType(
  schema: VbiSchemaInput | unknown,
): schema is V1StructType {
  return (
    !!schema &&
    typeof schema === "object" &&
    !Array.isArray(schema) &&
    Array.isArray((schema as V1StructType).fields)
  );
}

/**
 * Normalizes either a `VbiColumnSchema[]` array or a native Rill `V1StructType`
 * into a cloned `VbiColumnSchema[]`, or returns `undefined` if empty/absent.
 */
export function resolveVbiSchemaInput(
  schema?: VbiSchemaInput,
): VbiColumnSchema[] | undefined {
  if (!schema) return undefined;
  if (Array.isArray(schema)) {
    return schema.length > 0 ? schema.map((col) => ({ ...col })) : undefined;
  }
  if (isRillStructType(schema)) {
    const mapped = mapRillStructTypeToVbiSchema(schema);
    return mapped.length > 0 ? mapped : undefined;
  }
  return undefined;
}

/**
 * Safely parses DuckDB/ClickHouse/Postgres JSON string-encoded numbers
 * (`INT64`, `UINT64`, `DECIMAL`, `NUMERIC`, e.g. `"42.50"` or `"-100"`) into
 * finite JS numbers while protecting leading-zero string codes (`"00123"`,
 * `"02138"`) and >15-digit unsafe integer IDs (`"9007199254740993"`).
 */
export function parseSafeNumericString(value: string): number | null {
  const trimmed = value.trim();
  if (!trimmed || !NUMERIC_STRING_RE.test(trimmed)) {
    return null;
  }

  const unsigned = trimmed.startsWith("-") ? trimmed.slice(1) : trimmed;
  const intPart = unsigned.split(/[.eE]/, 1)[0];
  if (intPart.length > MAX_SAFE_INTEGER_DIGITS) {
    return null;
  }

  const parsed = Number(trimmed);
  if (!Number.isFinite(parsed)) {
    return null;
  }

  const isPlainInteger = !trimmed.includes(".") && !/[eE]/.test(trimmed);
  if (isPlainInteger && !Number.isSafeInteger(parsed)) {
    return null;
  }

  return Object.is(parsed, -0) ? 0 : parsed;
}

/**
 * Validates an untrusted or LLM-generated object against VBI's Zod schema (`zVBIChartDSL`)
 * and verifies that `chartType` is a registered VBI chart type.
 *
 * Uses VBI's bundled Zod v4 schema internally so host Zod v3 types remain completely isolated.
 */
export function validateVbiChartDSL(input: unknown): VbiValidationResult {
  if (!input || typeof input !== "object" || Array.isArray(input)) {
    return {
      ok: false,
      error: "VBI chart spec must be a non-null JSON object.",
      issues: [{ path: "", message: "Expected object" }],
    };
  }

  const parsed = zVBIChartDSL.safeParse(input);
  if (!parsed.success) {
    const issues: VbiValidationIssue[] = parsed.error.issues.map((issue) => ({
      path: issue.path.map(String).join("."),
      message: issue.message,
    }));
    const summary = issues
      .map((i) => (i.path ? `${i.path}: ${i.message}` : i.message))
      .join("; ");
    return {
      ok: false,
      error: `Invalid VBI chart DSL: ${summary}`,
      issues,
    };
  }

  const dsl = parsed.data;
  const availableTypes = new Set(getAvailableChartTypes());
  if (typeof dsl.chartType !== "string" || !availableTypes.has(dsl.chartType)) {
    return {
      ok: false,
      error: `Unsupported VBI chartType "${String(dsl.chartType)}".`,
      issues: [
        {
          path: "chartType",
          message: `Expected one of ${availableTypes.size} registered VBI chart types`,
        },
      ],
    };
  }

  const missing = getMissingRequiredChannels(dsl.chartType, {
    dimensions: flattenDimensions(dsl.dimensions),
    measures: flattenMeasures(dsl.measures),
    calculations: dsl.calculations,
  });

  const warnings: string[] = [];
  if (missing.dimensions.length > 0) {
    warnings.push(
      `Missing required dimension channel(s) for ${dsl.chartType}: ${missing.dimensions.join(", ")}`,
    );
  }
  if (missing.measures.length > 0) {
    warnings.push(
      `Missing required measure channel(s) for ${dsl.chartType}: ${missing.measures.join(", ")}`,
    );
  }

  return { ok: true, dsl, warnings };
}

/** Type guard checking whether an unknown payload is a valid VBIChartDSL. */
export function isVbiChartDSL(input: unknown): input is VBIChartDSL {
  return validateVbiChartDSL(input).ok;
}

/**
 * Infers a VQuery/VBI column schema by scanning ALL rows.
 * Explicit schema entries (either `VbiColumnSchema[]` or Rill `V1StructType`)
 * always take precedence over heuristics.
 */
export function inferSchemaFromRows(
  rows: readonly VbiRow[],
  explicitSchema?: VbiSchemaInput,
): VbiColumnSchema[] {
  const resolvedExplicit = resolveVbiSchemaInput(explicitSchema);
  if (resolvedExplicit) {
    return resolvedExplicit;
  }
  if (rows.length === 0) return [];

  const columnNames = new Set<string>();
  for (let i = 0; i < rows.length; i += 1) {
    const row = rows[i];
    if (row && typeof row === "object") {
      for (const key of Object.keys(row)) {
        columnNames.add(key);
      }
    }
  }

  const inferred: VbiColumnSchema[] = [];
  for (const name of columnNames) {
    let seenNumber = false;
    let seenDate = false;
    let seenDatetime = false;
    let seenOther = false;

    for (let i = 0; i < rows.length; i += 1) {
      const value = rows[i]?.[name];
      if (value === null || value === undefined || value === "") continue;

      if (typeof value === "number" && Number.isFinite(value)) {
        seenNumber = true;
      } else if (value instanceof Date) {
        seenDatetime = true;
      } else if (typeof value === "string") {
        if (ISO_DATE_RE.test(value)) {
          seenDate = true;
        } else if (ISO_DATETIME_RE.test(value)) {
          seenDatetime = true;
        } else if (parseSafeNumericString(value) !== null) {
          seenNumber = true;
        } else {
          seenOther = true;
        }
      } else {
        seenOther = true;
      }

      if (seenOther) {
        break;
      }
    }

    let type: VBIFieldType = "string";
    if (!seenOther && seenNumber && !seenDate && !seenDatetime) {
      type = "number";
    } else if (!seenOther && !seenNumber && seenDatetime) {
      type = "datetime";
    } else if (!seenOther && !seenNumber && seenDate) {
      type = "date";
    }

    inferred.push({
      name,
      type,
      label: formatFieldLabel(name),
    });
  }

  return inferred;
}

function formatFieldLabel(field: string): string {
  return field
    .replace(/[_-]+/g, " ")
    .replace(/\b\w/g, (ch) => ch.toUpperCase());
}

export interface DefaultVbiDslOptions {
  chartType?: string;
  connectorId?: string;
  theme?: "light" | "dark";
  locale?: "en-US" | "zh-CN";
  maxDimensions?: number;
  maxMeasures?: number;
}

/**
 * Generates a channel-valid default `VBIChartDSL` directly from a resolved column schema.
 * Useful when binding to a live `VBIConnector` (e.g. Rill MetricsView) via `discoverSchema()`.
 */
export function createDefaultVbiDSLFromSchema(
  schema: readonly VbiColumnSchema[],
  options: DefaultVbiDslOptions = {},
): VBIChartDSL {
  const chartType = options.chartType ?? "columnParallel";
  const maxDimensions = options.maxDimensions ?? 2;
  const maxMeasures = options.maxMeasures ?? 2;

  const dimensionColumns = schema
    .filter((col) => col.type !== "number")
    .slice(0, maxDimensions);
  const measureColumns = schema
    .filter((col) => col.type === "number")
    .slice(0, maxMeasures);

  // Fallback: if all columns are numeric, promote the first column to a dimension.
  if (dimensionColumns.length === 0 && schema.length > 1) {
    dimensionColumns.push(schema[0]);
  }

  const dimEncodings = getRecommendedDimensionEncodingsForChartType(
    chartType,
    dimensionColumns.length,
  );
  const measureEncodings = getRecommendedMeasureEncodingsForChartType(
    chartType,
    measureColumns.length,
  );

  const raw: VBIChartDSLInput = {
    connectorId: options.connectorId ?? "rill-in-memory",
    chartType,
    dimensions: dimensionColumns.map((col, idx) => ({
      id: `dim_${idx}_${col.name}`,
      field: col.name,
      alias: col.label ?? formatFieldLabel(col.name),
      encoding: dimEncodings[idx],
    })),
    measures: measureColumns.map((col, idx) => ({
      id: `mea_${idx}_${col.name}`,
      field: col.name,
      alias: col.label ?? formatFieldLabel(col.name),
      encoding: measureEncodings[idx],
      aggregate: { func: "sum" },
    })),
    theme: options.theme ?? "light",
    locale: options.locale ?? "en-US",
    version: 0,
  };

  return zVBIChartDSL.parse(raw);
}

/**
 * Generates a channel-valid default `VBIChartDSL` from arbitrary query rows.
 * Useful for instant ad-hoc visualization of Rill SQL / metrics_sql result sets.
 */
export function createDefaultVbiDSLFromRows(
  rows: readonly VbiRow[],
  options: DefaultVbiDslOptions & {
    schema?: VbiSchemaInput;
  } = {},
): VBIChartDSL {
  const schema = inferSchemaFromRows(rows, options.schema);
  return createDefaultVbiDSLFromSchema(schema, options);
}

/**
 * Safely extracts an opt-in VBI payload from an untyped `chartSpec` (such as an AI chat
 * `create_chart` tool payload). Returns `null` for all standard Rill Vega-Lite chart specs,
 * guaranteeing zero impact on default Vega-Lite rendering paths.
 */
export function extractVbiPayloadFromChartSpec(
  chartSpec: unknown,
): (VbiOptInPayload & { validatedDSL: VBIChartDSL }) | null {
  if (!chartSpec || typeof chartSpec !== "object" || Array.isArray(chartSpec)) {
    return null;
  }

  const record = chartSpec as Record<string, unknown>;
  const candidate = record.vbiSpec ?? record.vbi_spec;
  if (!candidate) {
    return null;
  }

  const validation = validateVbiChartDSL(candidate);
  if (!validation.ok) {
    return null;
  }

  const rows = Array.isArray(record.vbiRows)
    ? (record.vbiRows as VbiRow[])
    : Array.isArray(record.vbi_rows)
      ? (record.vbi_rows as VbiRow[])
      : Array.isArray(record.data)
        ? (record.data as VbiRow[])
        : undefined;

  const rawSchema = record.vbiSchema ?? record.vbi_schema ?? record.schema;
  const schema: VbiSchemaInput | undefined = Array.isArray(rawSchema)
    ? (rawSchema as VbiColumnSchema[])
    : isRillStructType(rawSchema)
      ? rawSchema
      : undefined;

  const metricsView =
    typeof record.metrics_view === "string"
      ? record.metrics_view
      : typeof record.metricsView === "string"
        ? record.metricsView
        : undefined;

  const tableName =
    metricsView ??
    (typeof record.table === "string" ? record.table : undefined);

  return {
    dsl: candidate as VBIChartDSLInput,
    validatedDSL: validation.dsl,
    rows,
    schema,
    metricsView,
    tableName,
  };
}
