/**
 * Type constants and definitions for chat functionality
 *
 * Shared type constants that correspond to backend enums in runtime/ai/ai.go
 */
import type {
  RuntimeServiceCompleteStreamingBody,
  V1AIPrompt,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { Readable } from "svelte/store";

// =============================================================================
// MESSAGE TYPE CONSTANTS
// =============================================================================

/**
 * Message types from the backend AI system
 * These correspond to MessageType enum in runtime/ai/ai.go
 */
export const MessageType = {
  CALL: "call",
  RESULT: "result",
  PROGRESS: "progress",
} as const;

/**
 * Message content types
 * These correspond to MessageContentType enum in runtime/ai/ai.go
 */
export const MessageContentType = {
  TEXT: "text",
  JSON: "json",
  ERROR: "error",
} as const;

/**
 * Tool names for agent and tool invocations
 */
export const ToolName = {
  ROUTER_AGENT: "router_agent",

  // Analyst Agent tools
  ANALYST_AGENT: "analyst_agent",
  LIST_METRICS_VIEWS: "list_metrics_views",
  GET_METRICS_VIEW: "get_metrics_view",
  QUERY_METRICS_VIEW_SUMMARY: "query_metrics_view_summary",
  QUERY_METRICS_VIEW: "query_metrics_view",
  CREATE_CHART: "create_chart",

  // Developer Agent tools
  DEVELOPER_AGENT: "developer_agent",
  DEVELOP_MODEL: "develop_model",
  DEVELOP_METRICS_VIEW: "develop_metrics_view",
  LIST_FILES: "list_files",
  SEARCH_FILES: "search_files",
  READ_FILE: "read_file",
  WRITE_FILE: "write_file",

  // Feedback agent
  FEEDBACK_AGENT: "feedback_agent",

  // Memory tool
  UPDATE_MEMORY: "update_memory",

  // Personal dashboard tool
  DEVELOP_PERSONAL_CANVAS: "develop_personal_canvas",

  // Common tools
  NAVIGATE: "navigate",
  CLICK_UI: "click_ui",
  LIST_SKILLS: "list_skills",
  LOAD_SKILL: "load_skill",
} as const;

// =============================================================================
// CHAT CONFIG
// =============================================================================

/**
 * The two AI surfaces in a Rill workspace. Used to scope sidebar-chat sessionStorage
 * (open state, conversation ID) so a Cloud Rill Developer (`/-/edit/...`) session
 * does not leak into the production tab opened on Publish.
 */
export type ChatSurface = "developer" | "dashboard";

export type ChatConfig = {
  agent: string;
  additionalContextStoreGetter: () => Readable<
    Partial<RuntimeServiceCompleteStreamingBody>
  >;
  // Starter prompts shown in the empty chat. Picking one sends it as a message.
  suggestedPromptsStoreGetter?: (
    client: RuntimeClient,
  ) => Readable<V1AIPrompt[]>;
  emptyChatLabel: string;
  placeholder: string;
  minChatHeight: string;
};
