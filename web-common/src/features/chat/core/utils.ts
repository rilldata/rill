/**
 * Shared utilities for chat functionality
 *
 * Common functions used across ConversationManager and Conversation classes to avoid duplication
 * and maintain consistency in ID generation and message content extraction.
 */
import type { JsonObject } from "@bufbuild/protobuf";
import {
  getOneofValue,
  structToJson,
} from "@rilldata/web-common/lib/proto-utils";
import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient.ts";
import {
  getRuntimeServiceGetConversationQueryOptions,
  getRuntimeServiceListConversationsQueryKey,
  getRuntimeServiceListConversationsQueryOptions,
} from "@rilldata/web-common/runtime-client";
import { MessageContentType, ToolName } from "./types";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { prettyFormatTimeRange } from "@rilldata/web-common/lib/time/ranges/formatter";
import { DateTime, Interval } from "luxon";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { derived } from "svelte/store";
import { createQuery } from "@tanstack/svelte-query";

// =============================================================================
// ID GENERATION
// =============================================================================

export const NEW_CONVERSATION_ID = "new";

const OPTIMISTIC_MESSAGE_ID_PREFIX = "optimistic-message-";

export function getOptimisticMessageId(): string {
  return `${OPTIMISTIC_MESSAGE_ID_PREFIX}${Date.now()}`;
}

// =============================================================================
// MESSAGE CONTENT EXTRACTION
// =============================================================================

/**
 * Returns the input of the tool call in a message's first content block as plain JSON,
 * or undefined if the first block is not a tool call.
 */
export function getToolCallInput(message: Message): JsonObject | undefined {
  const toolCall = getOneofValue(message.content[0], "blockType", "toolCall");
  return structToJson(toolCall?.input);
}

/**
 * Extract text content from a message based on content type
 *
 * Handles all three content types (text, json, error) with special parsing
 * for router_agent JSON messages to extract prompt/response fields.
 */
export function extractMessageText(message: Message): string {
  const rawContent = message.contentData || "";

  switch (message.contentType) {
    case MessageContentType.JSON:
      // For router_agent, parse JSON and extract prompt/response field
      if (message.tool === ToolName.ROUTER_AGENT) {
        try {
          const parsed = JSON.parse(rawContent);
          return (
            describeReportPrompt(parsed) ||
            parsed.prompt ||
            parsed.response ||
            rawContent
          );
        } catch {
          return rawContent;
        }
      }

      // For non-router_agent JSON messages, return raw content
      return rawContent;

    case MessageContentType.TEXT:
      return rawContent;

    case MessageContentType.ERROR:
      return rawContent;

    default:
      return rawContent;
  }
}

/**
 * The router call that opens a scheduled AI report carries the analyst agent's arguments and, optionally, the report's configured prompt.
 * Describe the report's scope (explore and time range) instead of showing the raw arguments, followed by the prompt if there is one.
 * Returns undefined if the message is not a report's opening call.
 */
function describeReportPrompt(routerArgs: {
  prompt?: string;
  analyst_agent_args?: {
    is_report?: boolean;
    explore?: string;
    time_start?: string;
    time_end?: string;
    comparison_time_start?: string;
    comparison_time_end?: string;
  };
}): string | undefined {
  const args = routerArgs.analyst_agent_args;
  if (!args?.is_report) return undefined;

  const explore = args.explore ?? "";
  const timeRange =
    args.time_start && args.time_end
      ? formatReportTimeRange(args.time_start, args.time_end)
      : "";

  let prompt: string;
  if (explore && timeRange) {
    prompt = m.chat_report_prompt_explore_time_range({ explore, timeRange });
  } else if (explore) {
    prompt = m.chat_report_prompt_explore({ explore });
  } else if (timeRange) {
    prompt = m.chat_report_prompt_time_range({ timeRange });
  } else {
    prompt = m.chat_report_prompt();
  }

  if (args.comparison_time_start && args.comparison_time_end) {
    prompt = m.chat_report_prompt_comparison({
      prompt,
      comparisonTimeRange: formatReportTimeRange(
        args.comparison_time_start,
        args.comparison_time_end,
      ),
    });
  }
  return routerArgs.prompt ? `${prompt}\n\n${routerArgs.prompt}` : prompt;
}

// Report time ranges are resolved in the report's time zone and serialized with that zone's offset,
// aligned to day boundaries there. Keep the offset when formatting so the boundaries stay on whole days
// instead of picking up the viewer's offset.
function formatReportTimeRange(start: string, end: string): string {
  return prettyFormatTimeRange(
    Interval.fromDateTimes(
      DateTime.fromISO(start, { setZone: true }),
      DateTime.fromISO(end, { setZone: true }),
    ),
  );
}

export function invalidateConversationsList(instanceId: string) {
  const listConversationsKey = getRuntimeServiceListConversationsQueryKey(
    instanceId,
    {
      userAgentPattern: "rill%",
    },
  );
  return queryClient.invalidateQueries({ queryKey: listConversationsKey });
}

/**
 * Returns the last updated conversation ID.
 */
export function getLatestConversationQueryOptions(client: RuntimeClient) {
  const listConversationsQueryOptions =
    getRuntimeServiceListConversationsQueryOptions(client, {
      // Filter to only show Rill client conversations, excluding MCP conversations
      userAgentPattern: "rill%",
    });
  const lastConversationId = derived(
    createQuery(listConversationsQueryOptions, queryClient),
    (conversationsResp) => {
      const conversations = conversationsResp?.data?.conversations?.filter(
        (c) => c.userAgent !== "rill/report",
      );
      return conversations?.[0]?.id;
    },
  );

  return derived([lastConversationId], ([id]) => {
    return getRuntimeServiceGetConversationQueryOptions(
      client,
      { conversationId: id ?? "" },
      {
        query: {
          enabled: !!id,
        },
      },
    );
  });
}
