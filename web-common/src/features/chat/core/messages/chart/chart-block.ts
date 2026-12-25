import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type { ChartType } from "@rilldata/web-common/features/components/charts";
import { extractVbiPayloadFromChartSpec } from "@rilldata/web-common/features/components/charts/vbi/dsl";
import { MessageContentType } from "../../types";

type ExtractedVbiPayload = NonNullable<
  ReturnType<typeof extractVbiPayloadFromChartSpec>
>;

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
  /** Optional Zod-validated Headless VBI payload when the spec opts into VBI rendering. */
  vbiPayload?: ExtractedVbiPayload;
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

  const vbiPayload = extractVbiPayloadFromChartSpec(callData.spec) ?? undefined;

  return {
    type: "chart",
    id: `chart-${message.id}`,
    message,
    resultMessage,
    chartType: callData.chart_type,
    chartSpec: callData.spec,
    ...(vbiPayload ? { vbiPayload } : {}),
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
