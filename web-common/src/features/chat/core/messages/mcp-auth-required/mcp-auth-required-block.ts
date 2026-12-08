import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type { McpAuthorizationRequired } from "../../../connect/mcp-servers";

/**
 * Block shown when an external MCP tool call failed because the user has not authorized the server.
 * It renders a Connect card that opens the external servers popover; once the user authorizes the server, they send their message again.
 */
export type McpAuthRequiredBlock = {
  type: "mcp-auth-required";
  id: string;
  message: Message;
  resultMessage: Message;
  connector: string;
  displayName: string;
};

export function createMcpAuthRequiredBlock(
  message: Message,
  resultMessage: Message,
  auth: McpAuthorizationRequired,
): McpAuthRequiredBlock {
  return {
    type: "mcp-auth-required",
    id: `mcp-auth-${message.id}`,
    message,
    resultMessage,
    connector: auth.connector,
    displayName: auth.displayName,
  };
}
