import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type { ChartType } from "@rilldata/web-common/features/components/charts";
import type {
  VbiColumnSchema,
  VbiRow,
  VbiSchemaInput,
} from "@rilldata/web-common/features/components/charts/vbi/types";
import type { V1StructType } from "@rilldata/web-common/runtime-client";
import { MessageContentType } from "../../types";

/**
 * Lightweight, zero-dependency structural descriptor for an opt-in VBI chart payload.
 * Full Zod validation (`validateVbiChartDSL`) runs lazily inside `ChartBlock.svelte`
 * so `@visactor/vbi` is never bundled into core chat chunks unless opted into.
 */
export interface ChartBlockVbiCandidate {
  rawSpec: Record<string, unknown>;
  rows?: VbiRow[];
  schema?: VbiSchemaInput;
  metricsView?: string;
  tableName?: string;
}

/**
 * Lightweight, zero-dependency descriptor identifying whether a standard Rill chat
 * chart can be opened in the interactive Explore / Pivot workbench.
 */
export interface ChartBlockExploreTarget {
  metricsView?: string;
  rows?: VbiRow[];
  schema?: VbiSchemaInput;
  tableName?: string;
}

// =============================================================================
// BACKEND TYPES (mirror runtime/ai tool definitions)
// =============================================================================

/** Arguments for the create_chart tool call */
interface CreateChartCallData {
  chart_type: ChartType;
  spec: unknown;
}

// =============================================================================
// BLOCK TYPE
// =============================================================================

/**
 * Chart block representation.
 * Contains a chart visualization extracted from a create_chart tool call.
 */
export type ChartBlock = {
  type: "chart";
  id: string;
  message: Message;
  resultMessage: Message;
  chartType: ChartType;
  chartSpec: unknown;
  /** Optional raw VBI candidate detected structurally when `spec` carries `vbiSpec` + rows. */
  vbiCandidate?: ChartBlockVbiCandidate;
  /** Optional live metrics view or row payload enabling the Explore / Pivot toggle. */
  exploreTarget?: ChartBlockExploreTarget;
};

/**
 * Creates a chart block from a create_chart tool call message.
 * Returns null if the chart data is invalid or the result indicates an error.
 */
export function createChartBlock(
  message: Message,
  resultMessage: Message | undefined,
): ChartBlock | null {
  if (!resultMessage) return null;
  if (resultMessage.contentType === MessageContentType.ERROR) return null;

  const callData = parseCallData(message.contentData);
  if (!callData) return null;

  const exploreTarget = detectChartExploreTarget(callData.spec);
  const vbiCandidate = detectVbiCandidate(callData.spec, exploreTarget);

  return {
    type: "chart",
    id: `chart-${message.id}`,
    message,
    resultMessage,
    chartType: callData.chart_type,
    chartSpec: callData.spec,
    ...(vbiCandidate ? { vbiCandidate } : {}),
    ...(exploreTarget ? { exploreTarget } : {}),
  };
}

/**
 * Structurally detects whether a chart spec references a Rill metrics view or
 * pre-fetched rows suitable for interactive Explore / Pivot inspection.
 */
export function detectChartExploreTarget(
  spec: unknown,
): ChartBlockExploreTarget | undefined {
  if (!spec || typeof spec !== "object" || Array.isArray(spec)) {
    return undefined;
  }
  const record = spec as Record<string, unknown>;

  const rows = Array.isArray(record.vbiRows)
    ? (record.vbiRows as VbiRow[])
    : Array.isArray(record.vbi_rows)
      ? (record.vbi_rows as VbiRow[])
      : Array.isArray(record.data)
        ? (record.data as VbiRow[])
        : undefined;

  const metricsView =
    typeof record.metrics_view === "string" && record.metrics_view.length > 0
      ? record.metrics_view
      : typeof record.metricsView === "string" && record.metricsView.length > 0
        ? record.metricsView
        : undefined;

  const hasRows = Array.isArray(rows) && rows.length > 0;
  if (!hasRows && !metricsView) {
    return undefined;
  }

  const rawSchema = record.vbiSchema ?? record.vbi_schema ?? record.schema;
  const schema: VbiSchemaInput | undefined = Array.isArray(rawSchema)
    ? (rawSchema as VbiColumnSchema[])
    : rawSchema &&
        typeof rawSchema === "object" &&
        Array.isArray((rawSchema as V1StructType).fields)
      ? (rawSchema as V1StructType)
      : undefined;

  const tableName =
    metricsView ??
    (typeof record.table === "string" && record.table.length > 0
      ? record.table
      : undefined);

  return {
    ...(hasRows ? { rows } : {}),
    ...(schema ? { schema } : {}),
    ...(metricsView ? { metricsView } : {}),
    ...(tableName ? { tableName } : {}),
  };
}

function detectVbiCandidate(
  spec: unknown,
  exploreTarget?: ChartBlockExploreTarget,
): ChartBlockVbiCandidate | undefined {
  if (!spec || typeof spec !== "object" || Array.isArray(spec)) {
    return undefined;
  }
  const record = spec as Record<string, unknown>;
  const rawSpec = record.vbiSpec ?? record.vbi_spec;
  if (!rawSpec || typeof rawSpec !== "object" || Array.isArray(rawSpec)) {
    return undefined;
  }

  const target = exploreTarget ?? detectChartExploreTarget(spec);
  if (!target) {
    return undefined;
  }

  return {
    rawSpec: rawSpec as Record<string, unknown>,
    ...(target.rows ? { rows: target.rows } : {}),
    ...(target.schema ? { schema: target.schema } : {}),
    ...(target.metricsView ? { metricsView: target.metricsView } : {}),
    tableName: target.tableName,
  };
}

// =============================================================================
// HELPERS
// =============================================================================

/**
 * Parses the create_chart tool call data.
 */
function parseCallData(
  contentData: string | undefined,
): CreateChartCallData | null {
  try {
    const parsed =
      typeof contentData === "string" ? JSON.parse(contentData) : contentData;
    if (!parsed?.chart_type) return null;
    return parsed as CreateChartCallData;
  } catch {
    return null;
  }
}
