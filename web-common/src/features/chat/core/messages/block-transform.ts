/**
 * Block Transformation
 *
 * Transforms raw API messages (Message) into UI blocks (Block).
 *
 * This module is the single source of truth for how messages become UI elements.
 * It handles:
 * - Routing messages to appropriate block types (text, thinking, chart, etc.)
 * - Filtering hidden messages (internal tools, results shown inline)
 * - Extracting feedback data and attaching it to assistant messages
 * - Correlating tool calls with their results
 */

import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { dedupe } from "@rilldata/web-common/lib/arrayUtils";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type { V1AskUserAnswer } from "@rilldata/web-common/runtime-client";
import {
  describeAnswer,
  parseAskUserQuestions,
  type AskUserBlock,
  type AskUserQuestion,
} from "./ask-user/ask-user-block";
import { MessageContentType, MessageType, ToolName } from "../types";
import { type ChartBlock } from "./chart/chart-block";
import { type FileDiffBlock } from "./file-diff/file-diff-block";
import {
  createTextBlock,
  type FeedbackData,
  type TextBlock,
} from "./text/text-block";
import {
  createThinkingBlock,
  type ThinkingBlock,
} from "./thinking/thinking-block";
import {
  getToolConfig,
  isHiddenTool,
  type ToolConfig,
} from "./tools/tool-registry";
import { shouldShowWorking, type WorkingBlock } from "./working/working-block";
import type { SimpleToolCall } from "@rilldata/web-common/features/chat/core/messages/simple-tool-call/simple-tool-call.ts";
import type { MemoryUpdateBlock } from "@rilldata/web-common/features/chat/memory/memory-update-block";
import {
  createMcpAuthRequiredBlock,
  type McpAuthRequiredBlock,
} from "./mcp-auth-required/mcp-auth-required-block";
import {
  isMcpToolName,
  parseMcpAuthorizationRequired,
} from "../../connect/mcp-servers";

// =============================================================================
// TYPES
// =============================================================================

export type Block =
  | TextBlock
  | ThinkingBlock
  | ChartBlock
  | FileDiffBlock
  | WorkingBlock
  | SimpleToolCall
  | MemoryUpdateBlock
  | McpAuthRequiredBlock
  | AskUserBlock;

export type {
  AskUserBlock,
  ChartBlock,
  FileDiffBlock,
  TextBlock,
  ThinkingBlock,
  WorkingBlock,
  SimpleToolCall,
  MemoryUpdateBlock,
  McpAuthRequiredBlock,
};

// =============================================================================
// TRANSFORMATION
// =============================================================================

/**
 * Transforms raw chat messages into a list of UI blocks.
 */
export function transformToBlocks(
  messages: Message[],
  isStreaming: boolean,
  isConversationLoading: boolean,
): Block[] {
  const blocks: Block[] = [];

  // Block ids derive from message ids and the rendered list is keyed by them,
  // so a message that is in the list twice is only transformed once.
  const uniqueMessages = dedupe(messages, (msg) => msg.id);

  // Build lookup maps.
  // Feedback is pre-built (unlike other blocks) because it attaches to a different
  // message — the target assistant message appears before its feedback CALL/RESULT
  // messages in the array, so we need the data ready before we encounter the target.
  const resultMap = buildResultMessageMap(uniqueMessages);
  const feedbackMap = buildFeedbackMap(uniqueMessages);
  const askUser = buildAskUserData(uniqueMessages);

  // Accumulator for messages going into the current thinking block
  let thinkingMessages: Message[] = [];

  function flushThinking(isComplete: boolean): void {
    if (thinkingMessages.length > 0) {
      blocks.push(
        createThinkingBlock(
          thinkingMessages,
          resultMap,
          `thinking-${blocks.length}`,
          isComplete,
        ),
      );
      thinkingMessages = [];
    }
  }

  // Process each message
  for (const msg of uniqueMessages) {
    const routing = getBlockRoute(msg, resultMap);

    switch (routing.route) {
      case "text": {
        flushThinking(true);
        // Attach feedback for assistant messages (router_agent results)
        const feedback =
          msg.role === "assistant" ? feedbackMap.get(msg.id) : undefined;
        blocks.push(
          createTextBlock(askUser.answerMessages.get(msg.id) ?? msg, feedback),
        );
        break;
      }

      case "thinking":
        thinkingMessages.push(msg);
        break;

      case "block": {
        flushThinking(true);
        const block = routing.config.createBlock?.(msg, resultMap.get(msg.id));
        if (block?.type === "ask-user") {
          applyAskUserState(block, askUser, uniqueMessages.indexOf(msg));
        }
        if (block) {
          blocks.push(block);
        }
        break;
      }

      case "skip":
        break;
    }
  }

  // Flush remaining thinking messages
  flushThinking(!isStreaming && !isConversationLoading);

  // Add working indicator if AI is still processing
  if (shouldShowWorking(blocks, isStreaming, isConversationLoading)) {
    blocks.push({ type: "working", id: "working-indicator" });
  }

  return blocks;
}

// =============================================================================
// HELPERS
// =============================================================================

// ----- Routing -----

type BlockRoute =
  | { route: "text" }
  | { route: "thinking" }
  | { route: "block"; config: ToolConfig }
  | { route: "skip" };

/**
 * Determines where a message should be routed for rendering.
 */
function getBlockRoute(
  msg: Message,
  resultMap: Map<string | undefined, Message>,
): BlockRoute {
  // Visibility check
  if (shouldHideMessage(msg)) {
    return { route: "skip" };
  }

  // Router agent → text (main conversation)
  if (msg.tool === ToolName.ROUTER_AGENT) {
    return { route: "text" };
  }

  // Progress → thinking
  if (msg.type === MessageType.PROGRESS) {
    return { route: "thinking" };
  }

  // External MCP tool call that needs the user to authorize the server → standalone Connect card.
  // Other external tool calls render inline like built-in tools.
  if (msg.type === MessageType.CALL && isMcpToolName(msg.tool)) {
    const result = resultMap.get(msg.id);
    const auth =
      result?.contentType === MessageContentType.ERROR
        ? parseMcpAuthorizationRequired(result.contentData)
        : null;
    if (result && auth) {
      return {
        route: "block",
        config: {
          renderMode: "block",
          createBlock: (callMessage) =>
            createMcpAuthRequiredBlock(callMessage, result, auth),
        },
      };
    }
  }

  // Tool calls → consult registry for block vs inline
  if (msg.type === MessageType.CALL) {
    const config = getToolConfig(msg.tool);
    return config.renderMode === "block"
      ? { route: "block", config }
      : { route: "thinking" };
  }

  return { route: "skip" };
}

// ----- Visibility -----
//
// "Hidden" messages are still rendered, just in different UI locations:
// - Internal tools (analyst_agent, feedback_agent, etc.) → thinking blocks
// - Tool results → inside their parent tool call's collapsible UI
// - Feedback-related router_agent messages → feedback shown inline on target message
//
// Exception: router_agent results are the AI's text responses and ARE shown
// as main chat blocks (unless they're feedback-related).

function shouldHideMessage(msg: Message): boolean {
  // Internal tools → rendered in thinking blocks (see tool-registry.ts)
  if (msg.tool !== ToolName.ROUTER_AGENT && isHiddenTool(msg.tool)) {
    return true;
  }

  // Tool results → rendered inside parent tool call's UI
  if (msg.type === MessageType.RESULT && msg.tool !== ToolName.ROUTER_AGENT) {
    return true;
  }

  // Feedback goes through router_agent, producing both feedback_agent messages (hidden by
  // the registry above) AND router_agent wrapper messages. Without this check, those wrapper
  // messages would render as text blocks since router_agent is normally the main conversation.
  if (msg.tool === ToolName.ROUTER_AGENT && isFeedbackRouterMessage(msg)) {
    return true;
  }

  return false;
}

/**
 * Check if a router_agent message is feedback-related.
 * The backend marks these with agent: "feedback_agent" in the content.
 */
function isFeedbackRouterMessage(msg: Message): boolean {
  if (!msg.contentData) return false;
  try {
    const content = JSON.parse(msg.contentData);
    return content.agent === ToolName.FEEDBACK_AGENT;
  } catch {
    return false;
  }
}

// ----- Result Correlation -----

/**
 * Build a map from tool call message IDs to their result messages.
 */
function buildResultMessageMap(
  messages: Message[],
): Map<string | undefined, Message> {
  return new Map(
    messages
      .filter(
        (msg) =>
          msg.type === MessageType.RESULT && msg.tool !== ToolName.ROUTER_AGENT,
      )
      .map((msg) => [msg.parentId, msg]),
  );
}

// ----- Feedback Extraction -----

/** Structure of feedback call content stored in messages */
interface FeedbackCallContent {
  target_message_id: string;
  sentiment: "positive" | "negative";
  categories?: string[];
  comment?: string;
}

/**
 * Build a map of feedback data keyed by target message ID.
 * Scans for feedback_agent CALL and RESULT messages.
 */
function buildFeedbackMap(messages: Message[]): Map<string, FeedbackData> {
  const feedbackMap = new Map<string, FeedbackData>();

  for (const msg of messages) {
    const isFeedbackCall =
      msg.tool === ToolName.FEEDBACK_AGENT && msg.type === MessageType.CALL;
    if (!isFeedbackCall) continue;

    try {
      const content = JSON.parse(msg.contentData || "") as FeedbackCallContent;

      if (!content.target_message_id || !content.sentiment) continue;

      // Find the corresponding RESULT
      const resultMsg = messages.find(
        (m) =>
          m.tool === ToolName.FEEDBACK_AGENT &&
          m.type === MessageType.RESULT &&
          m.parentId === msg.id,
      );

      let response: string | null = null;
      if (resultMsg) {
        try {
          const resultContent = JSON.parse(resultMsg.contentData || "");
          response = resultContent.response || null;
        } catch {
          // Skip malformed result
        }
      }

      feedbackMap.set(content.target_message_id, {
        sentiment: content.sentiment,
        response,
        isPending: !resultMsg,
      });
    } catch {
      // Skip malformed feedback messages
    }
  }

  return feedbackMap;
}

// ----- Ask User -----

/** Answers as stored in a router_agent call's args (see AskUserAnswerArgs in runtime/ai/ask_user.go). */
interface AskUserAnswerContent {
  question_call_id: string;
  question_id: string;
  selections?: { option_id: string; note?: string }[];
}

interface AskUserData {
  /** Answers keyed by ask_user call ID, then question ID. */
  answers: Map<string, Map<string, V1AskUserAnswer>>;
  /** Position of the last user turn in the message list, or -1. */
  lastUserTurnIndex: number;
  /** User turns that carry answers, re-written to show the chosen options instead of the server-built prompt. */
  answerMessages: Map<string, Message>;
}

/**
 * Collects the answers to ask_user questions, which are carried by later router_agent calls.
 * An answered or stale question can no longer be answered.
 */
function buildAskUserData(messages: Message[]): AskUserData {
  const questionsByCall = new Map<string, AskUserQuestion[]>();
  const data: AskUserData = {
    answers: new Map(),
    lastUserTurnIndex: -1,
    answerMessages: new Map(),
  };

  messages.forEach((msg, i) => {
    if (msg.type !== MessageType.CALL) return;
    if (msg.tool === ToolName.ASK_USER) {
      questionsByCall.set(msg.id, parseAskUserQuestions(msg));
      return;
    }
    if (msg.tool !== ToolName.ROUTER_AGENT || msg.role !== "user") return;
    data.lastUserTurnIndex = i;

    const answers = parseAnswerContent(msg);
    if (!answers.length) return;
    const lines: string[] = [];
    for (const a of answers) {
      const answer: V1AskUserAnswer = {
        questionCallId: a.question_call_id,
        questionId: a.question_id,
        selections: (a.selections ?? []).map((sel) => ({
          optionId: sel.option_id,
          note: sel.note,
        })),
      };
      let byQuestion = data.answers.get(a.question_call_id);
      if (!byQuestion) {
        byQuestion = new Map();
        data.answers.set(a.question_call_id, byQuestion);
      }
      byQuestion.set(a.question_id, answer);

      const question = questionsByCall
        .get(a.question_call_id)
        ?.find((q) => q.id === a.question_id);
      if (question) {
        lines.push(
          describeAnswer(question, answer, m.chat_ask_user_other()).join(", "),
        );
      }
    }

    const display = msg.clone();
    display.contentData = JSON.stringify({ prompt: lines.join("; ") });
    display.contentType = MessageContentType.JSON;
    data.answerMessages.set(msg.id, display);
  });

  return data;
}

function parseAnswerContent(msg: Message): AskUserAnswerContent[] {
  if (msg.contentType !== MessageContentType.JSON) return [];
  try {
    const content = JSON.parse(msg.contentData || "") as {
      ask_user_answers?: AskUserAnswerContent[];
    };
    return content.ask_user_answers ?? [];
  } catch {
    return [];
  }
}

function applyAskUserState(
  block: AskUserBlock,
  data: AskUserData,
  callIndex: number,
): void {
  const answers = data.answers.get(block.callId);
  if (answers) {
    block.state = "answered";
    block.answers = answers;
  } else if (data.lastUserTurnIndex > callIndex) {
    block.state = "stale";
  }
}
