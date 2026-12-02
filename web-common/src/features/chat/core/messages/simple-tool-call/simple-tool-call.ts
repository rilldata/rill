import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";

/**
 * Generic block that doesnt really have specific rendering.
 */
export type SimpleToolCall = {
  type: "simple-tool-call-block";
  id: string;
  message: Message;
  resultMessage: Message;
};

export function createSimpleTooCall(
  message: Message,
  resultMessage: Message | undefined,
): SimpleToolCall | null {
  if (!resultMessage) return null;
  return {
    type: "simple-tool-call-block",
    id: `generic-block-${message.id}`,
    message,
    resultMessage,
  };
}
