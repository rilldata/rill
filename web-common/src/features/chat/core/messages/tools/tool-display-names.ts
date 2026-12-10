/**
 * Utilities for getting display names from AI tools.
 * Display names are fetched from the ListTools API and stored in tool.meta.
 */

import type { Tool } from "@rilldata/web-common/proto/gen/rill/ai/v1/ai_pb";
import { getOneofValue } from "@rilldata/web-common/lib/proto-utils";
import { isMcpToolName, parseMcpToolName } from "../../../connect/mcp-servers";

// Meta keys for tool invocation display names (matches backend conventions)
const META_KEY_INVOKING = "openai/toolInvocation/invoking";
const META_KEY_INVOKED = "openai/toolInvocation/invoked";

/**
 * Gets the display name for a tool based on its completion state.
 * Uses the tool's meta field from the ListTools API response.
 */
export function getToolDisplayName(
  toolName: string,
  isComplete: boolean,
  tools: Tool[] | undefined,
): string {
  const tool = tools?.find((t) => t.name === toolName);

  // External MCP tools are not in ListTools; label them "<connector>: <tool>" from the name
  if (isMcpToolName(toolName)) {
    const parsed = parseMcpToolName(toolName);
    return `${parsed.connector}: ${parsed.tool}`;
  }

  const metaKey = isComplete ? META_KEY_INVOKED : META_KEY_INVOKING;
  const displayName = getOneofValue(
    tool?.meta?.fields[metaKey],
    "kind",
    "stringValue",
  );
  if (displayName) {
    return displayName;
  }

  // Fallback to formatted tool name if no meta or tool not found
  return formatToolName(toolName);
}

/**
 * Formats a tool name for display when no meta exists.
 * Converts snake_case to Title Case.
 */
function formatToolName(toolName: string): string {
  return toolName
    .split("_")
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(" ");
}
