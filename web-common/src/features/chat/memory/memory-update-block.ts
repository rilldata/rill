import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { MessageContentType } from "../core/types";

// =============================================================================
// BACKEND TYPES (mirror runtime/ai/memory_update.go)
// =============================================================================

/** The outcome of an update_memory call: the applied operation, or a noop with the reason it was rejected. */
export interface MemoryUpdateResult {
  op: "add" | "update" | "delete" | "noop";
  memory_id?: number;
  content?: string;
  reason?: string;
}

// =============================================================================
// BLOCK TYPE
// =============================================================================

/** A "Memory updated" notice: the memory operation the AI applied during a turn. */
export type MemoryUpdateBlock = {
  type: "memory-update";
  id: string;
  message: Message;
  resultMessage: Message;
  /** The applied operation (never a noop) */
  result: MemoryUpdateResult;
};

/**
 * Creates a memory update block from an update_memory tool call.
 * Returns null while the result is pending, when the call failed, or when nothing changed.
 */
export function createMemoryUpdateBlock(
  message: Message,
  resultMessage: Message | undefined,
): MemoryUpdateBlock | null {
  if (!resultMessage) return null;
  if (resultMessage.contentType === MessageContentType.ERROR) return null;

  const result = parseAppliedResult(resultMessage.contentData);
  if (!result) return null;

  return {
    type: "memory-update",
    id: `memory-update-${message.id}`,
    message,
    resultMessage,
    result,
  };
}

function parseAppliedResult(
  contentData: string | undefined,
): MemoryUpdateResult | null {
  if (!contentData) return null;
  try {
    const result = JSON.parse(contentData) as MemoryUpdateResult;
    if (result.op === "noop" || !result.memory_id) return null;
    return result;
  } catch {
    return null;
  }
}
