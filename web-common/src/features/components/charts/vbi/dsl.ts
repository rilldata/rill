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
  VbiValidationIssue,
  VbiValidationResult,
} from "./types";

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const ISO_DATETIME_RE =
  /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?$/;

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
 * Infers a VQuery/VBI column schema from a sample of query result rows.
 * Explicit schema entries always take precedence over heuristics.
 */
export function inferSchemaFromRows(
  rows: readonly VbiRow[],
  explicitSchema?: readonly VbiColumnSchema[],
): VbiColumnSchema[] {
  if (explicitSchema && explicitSchema.length > 0) {
    return explicitSchema.map((col) => ({ ...col }));
  }
  if (rows.length === 0) return [];

  const columnNames = new Set<string>();
  const sampleSize = Math.min(rows.length, 50);
  for (let i = 0; i < sampleSize; i += 1) {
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

    for (let i = 0; i < sampleSize; i += 1) {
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
        } else {
          seenOther = true;
        }
      } else {
        seenOther = true;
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

/**
 * Generates a channel-valid default `VBIChartDSL` from arbitrary query rows.
 * Useful for instant ad-hoc visualization of Rill SQL / metrics_sql result sets.
 */
export function createDefaultVbiDSLFromRows(
  rows: readonly VbiRow[],
  options: {
    chartType?: string;
    connectorId?: string;
    theme?: "light" | "dark";
    locale?: "en-US" | "zh-CN";
    schema?: readonly VbiColumnSchema[];
    maxDimensions?: number;
    maxMeasures?: number;
  } = {},
): VBIChartDSL {
  const schema = inferSchemaFromRows(rows, options.schema);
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

  const schema = Array.isArray(record.vbiSchema)
    ? (record.vbiSchema as VbiColumnSchema[])
    : Array.isArray(record.vbi_schema)
      ? (record.vbi_schema as VbiColumnSchema[])
      : undefined;

  const tableName =
    typeof record.metrics_view === "string"
      ? record.metrics_view
      : typeof record.table === "string"
        ? record.table
        : undefined;

  return {
    dsl: candidate as VBIChartDSLInput,
    validatedDSL: validation.dsl,
    rows,
    schema,
    tableName,
  };
}
