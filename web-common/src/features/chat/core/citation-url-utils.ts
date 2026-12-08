import {
  GetAIMessageResponse,
  type Message,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type {
  Schema as MetricsResolverQuery,
  TimeRange,
} from "@rilldata/web-common/runtime-client/gen/resolvers/metrics/schema.ts";
import {
  MessageType,
  ToolName,
} from "@rilldata/web-common/features/chat/core/types.ts";
import { getToolCallInput } from "@rilldata/web-common/features/chat/core/utils.ts";
import {
  type ChartFieldKind,
  isFlintCreateChartArgs,
  mapChartSpecToMetricsResolverQuery,
  mapFlintChartArgsToMetricsResolverQuery,
  type RillCreateChartArgs,
} from "@rilldata/web-common/features/explore-mappers/map-chart-spec-to-metrics-resolver-query.ts";
import { error } from "@sveltejs/kit";

interface RuntimeInfo {
  host: string;
  instanceId: string;
  jwt?: { token: string } | undefined;
}

export async function fetchMessage(
  runtime: RuntimeInfo,
  conversationId: string,
  messageId: string,
) {
  try {
    const headers: Record<string, string> = {};
    if (runtime.jwt) {
      headers["Authorization"] = `Bearer ${runtime.jwt.token}`;
    }
    const resp = await fetch(
      `${runtime.host}/v1/instances/${runtime.instanceId}/ai/conversations/${conversationId}/messages/${messageId}`,
      { headers },
    );
    if (!resp.ok) {
      const data = await resp.json().catch(() => ({}));
      throw { response: { status: resp.status, data } };
    }
    const toolCallResp = GetAIMessageResponse.fromJson(await resp.json(), {
      ignoreUnknownFields: true,
    });

    // 200 response should always have a message.
    return {
      message: toolCallResp.message!,
      result: toolCallResp.result,
    };
  } catch (e) {
    const apiError = e.response?.data?.message;
    // Rethrow api error. Top level message will just be InternalError
    if (apiError) throw error(400, new Error(apiError));
    throw e;
  }
}

/**
 * Returns the metrics resolver query a tool call message stands for: the arguments of a
 * `query_metrics_view` call as is, or the spec of a `create_chart` call mapped onto a query.
 * Both open as an explore through `openQuery`. A Flint-shaped `create_chart` call only names
 * its fields, so the call's result message tells which of them are measures and the time dimension.
 */
export function maybeGetMetricsResolverQueryFromMessage(
  message: Message,
  resultMessage?: Message,
): MetricsResolverQuery {
  const isOpenableCall =
    message.type === MessageType.CALL &&
    (message.tool === ToolName.QUERY_METRICS_VIEW ||
      message.tool === ToolName.CREATE_CHART);
  if (!isOpenableCall) {
    throw error(
      400,
      new Error(
        "Failed to get metrics resolver query, is not a metrics view query or create chart tool call.",
      ),
    );
  }

  const rawJson = getToolCallInput(message);
  if (!rawJson) {
    throw error(
      400,
      new Error(
        "Failed to get metrics resolver query, message has no content.",
      ),
    );
  }

  if (message.tool === ToolName.CREATE_CHART) {
    if (isFlintCreateChartArgs(rawJson)) {
      return mapFlintChartArgsToMetricsResolverQuery(
        rawJson,
        getFieldKindsFromMessage(resultMessage),
      );
    }
    const spec = (rawJson as Partial<RillCreateChartArgs>).spec;
    if (!spec || typeof spec !== "object") {
      throw error(
        400,
        new Error(
          "Failed to get metrics resolver query, create chart call has no spec.",
        ),
      );
    }
    return mapChartSpecToMetricsResolverQuery(spec);
  }

  return rawJson as MetricsResolverQuery;
}

/** The kind of every field a `create_chart` result describes, keyed by name. */
export function getFieldKindsFromMessage(
  resultMessage: Message | undefined,
): Record<string, ChartFieldKind> {
  if (!resultMessage?.contentData) return {};
  try {
    const fields = JSON.parse(resultMessage.contentData)?.fields;
    if (!fields || typeof fields !== "object") return {};
    return Object.fromEntries(
      Object.entries(fields as Record<string, { kind?: ChartFieldKind }>)
        .filter(([, field]) => !!field?.kind)
        .map(([name, field]) => [name, field.kind as ChartFieldKind]),
    );
  } catch (e) {
    console.error("Failed to parse result message JSON", e);
  }
  return {};
}

export function getResolvedTimeRangesFromMessage(
  resultMessage: Message | undefined,
): {
  resolvedTimeRange?: TimeRange;
  resolvedComparisonTimeRange?: TimeRange;
} {
  if (!resultMessage?.contentData) return {};
  try {
    const resultData = JSON.parse(resultMessage.contentData);
    return {
      resolvedTimeRange: resultData.resolved_time_range,
      resolvedComparisonTimeRange: resultData.resolved_comparison_time_range,
    };
  } catch (e) {
    console.error("Failed to parse result message JSON", e);
  }
  return {};
}

const closingRoundBracketRegex = /\)$/;
const closingCurlyBracketRegex = /}$/;

// We sometimes see citation urls have an additional closing bracket. Here we try to parse by removing a trailing bracket.
// This is only relevant for older citation urls that had query as url param. New ones will reference the query metrics view call id.
export function getQueryFromUrl(url: URL) {
  // Get the JSON-encoded query parameters
  const queryJSON = url.searchParams.get("query");
  if (!queryJSON) {
    throw new Error("query parameter is required");
  }

  // Parse and validate the query with proper type safety
  let query: MetricsResolverQuery;
  try {
    // Try to parse the query as is
    query = JSON.parse(queryJSON) as MetricsResolverQuery;
  } catch (e) {
    // Next, try to parse the query with a trailing curly bracket removed
    try {
      query = JSON.parse(
        queryJSON.replace(closingCurlyBracketRegex, ""),
      ) as MetricsResolverQuery;
      return query;
    } catch {
      // no-op
    }

    // Finally, try to parse the query with a trailing round bracket removed
    try {
      query = JSON.parse(
        queryJSON.replace(closingRoundBracketRegex, ""),
      ) as MetricsResolverQuery;
      return query;
    } catch {
      // no-op
    }

    // If all else fails, throw the error from the original parse attempt
    throw new Error(`Invalid query: ${e.message}`);
  }

  return query;
}
