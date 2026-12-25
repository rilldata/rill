import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type { ChartType } from "@rilldata/web-common/features/components/charts";
import type {
  VbiColumnSchema,
  VbiRow,
} from "@rilldata/web-common/features/components/charts/vbi/types";
import { MessageContentType } from "../../types";

/**
 * Lightweight, zero-dependency structural descriptor for an opt-in VBI chart payload.
 * Full Zod validation (`validateVbiChartDSL`) runs lazily inside `ChartBlock.svelte`
 * so `@visactor/vbi` is never bundled into core chat chunks unless opted into.
 */
export interface ChartBlockVbiCandidate {
  rawSpec: Record<string, unknown>;
  rows: VbiRow[];
  schema?: VbiColumnSchema[];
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

  const vbiCandidate = detectVbiCandidate(callData.spec);

  return {
    type: "chart",
    id: `chart-${message.id}`,
    message,
    resultMessage,
    chartType: callData.chart_type,
    chartSpec: callData.spec,
    ...(vbiCandidate ? { vbiCandidate } : {}),
  };
}

function detectVbiCandidate(spec: unknown): ChartBlockVbiCandidate | undefined {
  if (!spec || typeof spec !== "object" || Array.isArray(spec)) {
    return undefined;
  }
  const record = spec as Record<string, unknown>;
  const rawSpec = record.vbiSpec ?? record.vbi_spec;
  if (!rawSpec || typeof rawSpec !== "object" || Array.isArray(rawSpec)) {
    return undefined;
  }

  const rows = Array.isArray(record.vbiRows)
    ? (record.vbiRows as VbiRow[])
    : Array.isArray(record.vbi_rows)
      ? (record.vbi_rows as VbiRow[])
      : Array.isArray(record.data)
        ? (record.data as VbiRow[])
        : undefined;

  if (!rows || rows.length === 0) {
    return undefined;
  }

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
    rawSpec: rawSpec as Record<string, unknown>,
    rows,
    schema,
    tableName,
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
