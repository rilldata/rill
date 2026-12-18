/**
 * Tool Registry
 *
 * Central configuration for how tool calls render in the chat UI.
 *
 * Note: `router_agent` is NOT in this registry—its output goes to TextBlocks
 * (the main conversation), not tool call UI.
 */

import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { MessageContentType, ToolName } from "../../types";
import { createChartBlock, type ChartBlock } from "../chart/chart-block";
import type { McpAuthRequiredBlock } from "../mcp-auth-required/mcp-auth-required-block";
import {
  createFileDiffBlock,
  type FileDiffBlock,
  type WriteFileCallData,
} from "../file-diff/file-diff-block";
import { addLeadingSlash } from "@rilldata/web-common/features/entity-management/entity-mappers.ts";
import {
  navigateToFile,
  navigateToHome,
} from "@rilldata/web-common/layout/navigation/editor-routing";
import {
  createSimpleTooCall,
  type SimpleToolCall,
} from "@rilldata/web-common/features/chat/core/messages/simple-tool-call/simple-tool-call.ts";
import { isCurrentActivePage } from "@rilldata/web-common/features/file-explorer/utils.ts";
import {
  createMemoryUpdateBlock,
  type MemoryUpdateBlock,
} from "@rilldata/web-common/features/chat/memory/memory-update-block";
import { invalidateAIMemories } from "@rilldata/web-common/features/chat/memory/memory-store";
import { runUIAction } from "../../ui-actions";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { Code, ConnectError } from "@connectrpc/connect";
import { runtimeServiceCompleteUIAction } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";

// =============================================================================
// RENDER MODES
// =============================================================================

/**
 * How a tool call renders in the UI:
 * - "inline": Shown as a collapsible tool call in thinking blocks
 * - "block": Renders as a standalone block with its own header (chart, diff, etc.)
 * - "hidden": Not shown (internal orchestration agents)
 */
export type ToolRenderMode = "inline" | "block" | "hidden";

// =============================================================================
// TOOL CONFIGURATION
// =============================================================================

/** Block types that can be created by tools */
export type ToolBlockType =
  | ChartBlock
  | FileDiffBlock
  | SimpleToolCall
  | MemoryUpdateBlock
  | McpAuthRequiredBlock;

/**
 * Configuration for a tool's rendering behavior.
 */
export interface ToolConfig {
  renderMode: ToolRenderMode;
  /**
   * For block tools: factory function to create the block.
   * Receives the tool call message and its result message (if available).
   */
  createBlock?: (
    callMessage: Message,
    resultMessage: Message | undefined,
  ) => ToolBlockType | null;

  /** Used to process any UI action or side effects from tool calls. */
  onCall?: (
    callMessage: Message,
    client: RuntimeClient,
    conversationId: string,
  ) => void;
  onResult?: (
    callMessage: Message | undefined,
    resultMessage: Message,
    instanceId: string,
  ) => void;
}

/**
 * Default configuration for tools not explicitly registered.
 * Most tools render inline within thinking blocks.
 */
const DEFAULT_TOOL_CONFIG: ToolConfig = {
  renderMode: "inline",
};

/**
 * Tool configurations registry.
 *
 * To add a new block-level tool:
 * 1. Add the tool name to ToolName in types.ts
 * 2. Create the block type and factory in a new directory (e.g., file-diff/)
 * 3. Add an entry here with renderMode: "block" and the createBlock factory
 */
const TOOL_CONFIGS: Partial<Record<string, ToolConfig>> = {
  // Hidden tools - internal orchestration agents, not shown in UI
  // Note: router_agent is NOT here—it produces text, not thinking content
  [ToolName.ANALYST_AGENT]: { renderMode: "hidden" },
  [ToolName.DEVELOPER_AGENT]: { renderMode: "hidden" },
  [ToolName.DEVELOP_MODEL]: { renderMode: "hidden" },
  [ToolName.DEVELOP_METRICS_VIEW]: { renderMode: "hidden" },

  // Block tools - render as standalone blocks with their own header
  [ToolName.CREATE_CHART]: {
    renderMode: "block",
    createBlock: createChartBlock,
  },
  [ToolName.WRITE_FILE]: {
    renderMode: "block",
    createBlock: createFileDiffBlock,
    onResult: handleWriteFilesToolResult,
  },
  // Feedback agent: hidden - the AI text response handles acknowledgment
  [ToolName.FEEDBACK_AGENT]: {
    renderMode: "hidden",
  },

  [ToolName.NAVIGATE]: {
    renderMode: "block",
    createBlock: createSimpleTooCall,
    onCall: handleNavigateToolCall,
  },
  [ToolName.CLICK_UI]: {
    renderMode: "block",
    createBlock: createSimpleTooCall,
    onCall: handleClickUIToolCall,
  },

  // Memory: render as a "Memory updated" notice and refresh the memory list when the call completes
  [ToolName.UPDATE_MEMORY]: {
    renderMode: "block",
    createBlock: createMemoryUpdateBlock,
    onResult: handleMemoryToolResult,
  },

  // All other tools default to "inline" (shown in thinking blocks)
};

// =============================================================================
// PUBLIC API
// =============================================================================

/**
 * Get the configuration for a tool.
 */
export function getToolConfig(toolName: string | undefined): ToolConfig {
  if (!toolName) return DEFAULT_TOOL_CONFIG;
  return TOOL_CONFIGS[toolName] ?? DEFAULT_TOOL_CONFIG;
}

/**
 * Check if a tool is hidden from the UI.
 * Hidden tools are internal orchestration agents whose calls shouldn't be displayed.
 */
export function isHiddenTool(toolName: string | undefined): boolean {
  return getToolConfig(toolName).renderMode === "hidden";
}

function handleNavigateToolCall(callMessage: Message) {
  if (!callMessage.contentData) return;
  try {
    const content = JSON.parse(callMessage.contentData);
    if (!content.kind || !content.name) return;
    switch (content.kind) {
      case "file":
        void navigateToFile(addLeadingSlash(content.name));
    }
  } catch (err) {
    console.error(err);
  }
}

const UI_ACTION_REPORT_RETRIES = 3;

/**
 * Runs the requested UI action and reports its outcome to the runtime,
 * where the click_ui tool call is waiting for it.
 */
function handleClickUIToolCall(
  callMessage: Message,
  client: RuntimeClient,
  conversationId: string,
) {
  if (!callMessage.id || !callMessage.contentData) return;
  const callMessageId = callMessage.id;
  void (async () => {
    let error = "";
    try {
      const content = JSON.parse(callMessage.contentData) as {
        action_id?: string;
      };
      await runUIAction(content.action_id ?? "");
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
    // The runtime streams the call message before click_ui starts waiting for the outcome,
    // so a fast report can arrive first and get NotFound. Retry briefly for that case.
    for (let attempt = 0; ; attempt++) {
      try {
        await runtimeServiceCompleteUIAction(client, {
          conversationId,
          callMessageId,
          // The runtime caps the reported error's length.
          error: error.slice(0, 1024),
        });
        return;
      } catch (err) {
        if (
          err instanceof ConnectError &&
          err.code === Code.NotFound &&
          attempt < UI_ACTION_REPORT_RETRIES
        ) {
          await new Promise((resolve) => setTimeout(resolve, 200));
          continue;
        }
        console.error("[AI UI action] Failed to report outcome", err);
        return;
      }
    }
  })();
}

/**
 * If a file is successfully removed and the removed file was the active page, navigate to the home page.
 * @param callMessage
 * @param resultMessage
 */
function handleWriteFilesToolResult(
  callMessage: Message,
  resultMessage: Message,
) {
  if (
    !callMessage.contentData ||
    resultMessage.contentType === MessageContentType.ERROR
  )
    return;
  try {
    const content = JSON.parse(callMessage.contentData) as WriteFileCallData;
    if (!content.remove) return;
    const filePath = addLeadingSlash(content.path);
    if (isCurrentActivePage(filePath, false)) {
      void navigateToHome();
    }
  } catch (err) {
    console.error(err);
  }
}

function handleMemoryToolResult(
  _callMessage: Message | undefined,
  _resultMessage: Message,
  instanceId: string,
) {
  void invalidateAIMemories(instanceId);
}
