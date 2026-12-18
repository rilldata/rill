import { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { describe, expect, it } from "vitest";
import { MessageContentType, MessageType, ToolName } from "../types";
import { transformToBlocks } from "./block-transform";

function routerMessage(
  id: string,
  role: "user" | "assistant",
  text: string,
): Message {
  return new Message({
    id,
    role,
    type: role === "user" ? MessageType.CALL : MessageType.RESULT,
    tool: ToolName.ROUTER_AGENT,
    contentType: MessageContentType.TEXT,
    contentData: text,
  });
}

describe("transformToBlocks", () => {
  it("renders a message that is in the list twice only once", () => {
    const messages = [
      routerMessage("m1", "user", "hi"),
      routerMessage("m2", "assistant", "hello"),
      routerMessage("m2", "assistant", "hello"),
      routerMessage("m3", "user", "bye"),
    ];

    const blocks = transformToBlocks(messages, false, false);

    const ids = blocks.map((block) => block.id);
    expect(ids).toEqual(["m1", "m2", "m3"]);
  });
});

describe("transformToBlocks with ask_user", () => {
  const questions = [
    {
      id: "tables",
      question: "Which tables?",
      options: [
        { id: "orders", label: "Orders" },
        { id: "customers", label: "Customers" },
      ],
      multi_select: true,
    },
    {
      id: "incremental",
      question: "Incremental?",
      options: [
        { id: "yes", label: "Yes" },
        { id: "no", label: "No" },
      ],
    },
  ];

  function askUserMessages(): Message[] {
    return [
      new Message({
        id: "u1",
        role: "user",
        type: MessageType.CALL,
        tool: ToolName.ROUTER_AGENT,
        contentType: MessageContentType.JSON,
        contentData: JSON.stringify({ prompt: "Add a model" }),
      }),
      new Message({
        id: "ask1",
        parentId: "dev1",
        role: "assistant",
        type: MessageType.CALL,
        tool: ToolName.ASK_USER,
        contentType: MessageContentType.JSON,
        contentData: JSON.stringify({ questions }),
      }),
      new Message({
        id: "ask1-result",
        parentId: "ask1",
        role: "assistant",
        type: MessageType.RESULT,
        tool: ToolName.ASK_USER,
        contentType: MessageContentType.JSON,
        contentData: JSON.stringify({ status: "awaiting_answer" }),
      }),
      routerMessage("a1", "assistant", "Please pick an option."),
    ];
  }

  function askUserBlock(blocks: ReturnType<typeof transformToBlocks>) {
    const block = blocks.find((b) => b.type === "ask-user");
    if (block?.type !== "ask-user") throw new Error("no ask-user block");
    return block;
  }

  it("is pending until a later message exists", () => {
    const blocks = transformToBlocks(askUserMessages(), false, false);
    expect(askUserBlock(blocks).state).toBe("pending");
  });

  it("is stale after a later typed message", () => {
    const blocks = transformToBlocks(
      [...askUserMessages(), routerMessage("u2", "user", "never mind")],
      false,
      false,
    );
    expect(askUserBlock(blocks).state).toBe("stale");
  });

  it("is answered and renders the answer turn as the chosen labels", () => {
    const answerTurn = new Message({
      id: "u2",
      role: "user",
      type: MessageType.CALL,
      tool: ToolName.ROUTER_AGENT,
      contentType: MessageContentType.JSON,
      contentData: JSON.stringify({
        prompt: "Answers to your questions: ...",
        ask_user_answers: [
          {
            question_call_id: "ask1",
            question_id: "tables",
            selections: [
              { option_id: "orders" },
              { option_id: "customers", note: "active only" },
              { option_id: "other", note: "refunds" },
            ],
          },
        ],
      }),
    });

    const blocks = transformToBlocks(
      [...askUserMessages(), answerTurn],
      false,
      false,
    );

    const block = askUserBlock(blocks);
    expect(block.state).toBe("answered");
    expect(block.answers.get("tables")?.selections).toHaveLength(3);
    expect(block.answers.has("incremental")).toBe(false);

    const userBlock = blocks.find((b) => b.id === "u2");
    if (userBlock?.type !== "text") throw new Error("no user block");
    expect(JSON.parse(userBlock.message.contentData).prompt).toBe(
      "Orders, Customers (active only), Other: refunds",
    );
  });

  it("does not render a rejected call", () => {
    const messages = askUserMessages();
    messages[2] = new Message({
      ...messages[2],
      contentType: MessageContentType.ERROR,
      contentData: "duplicate option id",
    });
    const blocks = transformToBlocks(messages, false, false);
    expect(blocks.some((b) => b.type === "ask-user")).toBe(false);
  });
});
