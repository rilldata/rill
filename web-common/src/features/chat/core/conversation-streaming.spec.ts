import {
  GetConversationResponse,
  ListAIModelsResponse,
  Message,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  getRuntimeServiceGetConversationQueryKey,
  getRuntimeServiceListAIModelsQueryKey,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { get, writable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// =============================================================================
// MOCKS
// =============================================================================

class FakeSSEStream {
  public status = writable("closed");
  public url = "";
  public options: unknown;

  private readonly typedHandlers = new Map<
    string,
    Set<(arg?: unknown) => void>
  >();
  private readonly connectionHandlers = new Map<
    string,
    Set<(arg?: unknown) => void>
  >();

  public start = vi.fn((url: string, opts: unknown) => {
    this.url = url;
    this.options = opts;
  });
  public close = vi.fn();
  public pause = vi.fn();
  public resumeIfPaused = vi.fn(async () => {});
  public cleanup = vi.fn();

  public on = (event: string, listener: (arg?: unknown) => void) => {
    if (!this.typedHandlers.has(event))
      this.typedHandlers.set(event, new Set());
    this.typedHandlers.get(event)!.add(listener);
    return () => this.typedHandlers.get(event)!.delete(listener);
  };
  public once = this.on;

  public onConnection = (event: string, listener: (arg?: unknown) => void) => {
    if (!this.connectionHandlers.has(event)) {
      this.connectionHandlers.set(event, new Set());
    }
    this.connectionHandlers.get(event)!.add(listener);
    return () => this.connectionHandlers.get(event)!.delete(listener);
  };
  public onceConnection = this.onConnection;

  /** Simulate a typed payload event arriving from the transport. */
  public deliver(event: string, payload: unknown) {
    this.typedHandlers.get(event)?.forEach((h) => h(payload));
  }

  public fireConnection(event: string, payload?: unknown) {
    this.connectionHandlers.get(event)?.forEach((h) => h(payload));
  }
}

const fakeStreams: FakeSSEStream[] = [];
let latestCreateOptions:
  | {
      decoders: { message: (data: string) => unknown };
      subscriber?: {
        onParseError?: (
          err: unknown,
          message: { type?: string; data: string },
        ) => void;
      };
    }
  | undefined;

vi.mock("@rilldata/web-common/runtime-client/sse", () => {
  // Defined inside the factory so vi.mock's hoisting doesn't hit a TDZ when
  // resolving this module graph.
  class FakeSSEHttpError extends Error {
    constructor(
      public readonly status: number,
      public readonly statusText: string,
    ) {
      super(`HTTP ${status}: ${statusText}`);
      this.name = "SSEHttpError";
    }
  }

  return {
    createSSEStream: vi.fn((options: unknown) => {
      latestCreateOptions = options as typeof latestCreateOptions;
      const stream = new FakeSSEStream();
      fakeStreams.push(stream);
      return stream;
    }),
    SSEHttpError: FakeSSEHttpError,
    ConnectionStatus: {
      CONNECTING: "connecting",
      OPEN: "open",
      PAUSED: "paused",
      CLOSED: "closed",
    },
  };
});

import { SSEHttpError as MockedSSEHttpError } from "@rilldata/web-common/runtime-client/sse";

import { featureFlags } from "../../feature-flags";
import { Conversation } from "./conversation";
import { rememberModelChoice } from "./model-choice";
import { NEW_CONVERSATION_ID } from "./utils";

const INSTANCE_ID = "test-instance";

const mockRuntimeClient = {
  host: "http://localhost:9009",
  instanceId: INSTANCE_ID,
  getJwt: () => undefined,
} as unknown as RuntimeClient;

function latestConnection() {
  return fakeStreams[fakeStreams.length - 1];
}

function getCachedData(conversationId: string) {
  return queryClient.getQueryData<GetConversationResponse>(
    getRuntimeServiceGetConversationQueryKey(INSTANCE_ID, {
      conversationId,
    }),
  );
}

describe("Conversation streaming", () => {
  beforeEach(() => {
    queryClient.clear();
    fakeStreams.length = 0;
    latestCreateOptions = undefined;
  });

  afterEach(() => {
    queryClient.clear();
  });

  it("routes untagged frames through the 'message' decoder and updates the message cache", async () => {
    queryClient.setQueryData<GetConversationResponse>(
      getRuntimeServiceGetConversationQueryKey(INSTANCE_ID, {
        conversationId: "conv-1",
      }),
      new GetConversationResponse({
        conversation: { id: "conv-1" },
        isOwner: true,
      }),
    );

    const conversation = new Conversation(mockRuntimeClient, "conv-1");
    conversation.draftMessage.set("hi");

    let emittedMessage: unknown;
    conversation.on("message", (msg) => {
      emittedMessage = msg;
    });

    const sendPromise = conversation.sendMessage({}).catch(() => {});
    // Let startStreaming register its listeners.
    await Promise.resolve();
    await Promise.resolve();

    const stream = latestConnection();
    expect(stream).toBeDefined();
    // Untagged frames route through the "message" decoder;
    // decode a raw frame with it and deliver the result.
    stream.deliver(
      "message",
      latestCreateOptions?.decoders.message(
        JSON.stringify({
          conversationId: "conv-1",
          message: {
            id: "assistant-msg-1",
            role: "assistant",
            contentData: "hello from the server",
            createdOn: "2024-01-01T00:00:00Z",
          },
        }),
      ),
    );

    stream.fireConnection("close");
    await sendPromise;

    expect(emittedMessage).toBeInstanceOf(Message);
    expect(emittedMessage).toMatchObject({ id: "assistant-msg-1" });

    // Message was added to the cache.
    const cached = getCachedData("conv-1");
    const cachedIds = (cached?.messages ?? []).map((m) => m.id);
    expect(cachedIds).toContain("assistant-msg-1");
  });

  it("keeps ownership of a new conversation so a follow-up does not fork", async () => {
    const conversation = new Conversation(mockRuntimeClient, "new");
    let forked = false;
    conversation.on("conversation-forked", () => {
      forked = true;
    });

    async function send(prompt: string) {
      conversation.draftMessage.set(prompt);
      const sendPromise = conversation.sendMessage({});
      // Let startStreaming register its listeners.
      await Promise.resolve();
      await Promise.resolve();

      const stream = latestConnection();
      stream.deliver(
        "message",
        latestCreateOptions?.decoders.message(
          JSON.stringify({
            conversationId: "conv-created",
            message: {
              id: `assistant-${prompt}`,
              role: "assistant",
              contentData: "ok",
            },
          }),
        ),
      );
      stream.fireConnection("close");
      await sendPromise;
    }

    await send("first");
    expect(conversation.conversationId).toBe("conv-created");
    expect(getCachedData("conv-created")?.isOwner).toBe(true);

    await send("second");
    expect(forked).toBe(false);
    expect(get(conversation.streamError)).toBeNull();
    expect(conversation.conversationId).toBe("conv-created");
    expect(latestConnection().start).toHaveBeenCalledTimes(2);
  });

  it("surfaces typed 'error' frames through streamError", async () => {
    const conversation = new Conversation(mockRuntimeClient, "conv-1");
    conversation.draftMessage.set("hi");

    const sendPromise = conversation.sendMessage({}).catch(() => {});
    await Promise.resolve();
    await Promise.resolve();

    const stream = latestConnection();
    stream.deliver("error", { code: "internal", error: "boom" });

    stream.fireConnection("close");
    await sendPromise;

    expect(get(conversation.streamError)).toBe("boom");
  });

  it("surfaces transport errors (SSEHttpError) through streamError", async () => {
    const conversation = new Conversation(mockRuntimeClient, "conv-1");
    conversation.draftMessage.set("hi");

    const sendPromise = conversation.sendMessage({}).catch(() => {});
    await Promise.resolve();
    await Promise.resolve();

    const conn = latestConnection();
    conn.fireConnection(
      "error",
      new (MockedSSEHttpError as unknown as new (
        status: number,
        statusText: string,
      ) => Error)(401, "Unauthorized"),
    );
    conn.fireConnection("close");
    await sendPromise;

    const err = get(conversation.streamError);
    expect(err).toMatch(/Authentication failed/);
  });

  it("surfaces decoder parse errors through streamError", async () => {
    const conversation = new Conversation(mockRuntimeClient, "conv-1");
    conversation.draftMessage.set("hi");

    const sendPromise = conversation.sendMessage({}).catch(() => {});
    await Promise.resolve();
    await Promise.resolve();

    latestCreateOptions?.subscriber?.onParseError?.(new Error("invalid json"), {
      type: "message",
      data: "{invalid",
    });

    latestConnection().fireConnection("close");
    await sendPromise;

    expect(get(conversation.streamError)).toBe(
      "Failed to process server response",
    );
  });

  describe("model and effort", () => {
    const models = new ListAIModelsResponse({
      models: [
        { id: "fast", displayName: "Fast", efforts: ["low"] },
        { id: "deep", displayName: "Deep", efforts: ["low", "high"] },
      ],
      defaultModel: "fast",
    });

    afterEach(() => {
      localStorage.clear();
      featureFlags.chatModelPicker.resetToDefault();
    });

    // Sends a prompt and returns the request body the stream was started with.
    // The stream may start a little later when the conversation waits for the models.
    async function send(conversation: Conversation) {
      const streamsBefore = fakeStreams.length;
      conversation.draftMessage.set("hi");
      const sendPromise = conversation.sendMessage({}).catch(() => {});
      await vi.waitFor(() => {
        expect(fakeStreams.length).toBeGreaterThan(streamsBefore);
        expect(latestConnection().start).toHaveBeenCalled();
      });
      const stream = latestConnection();
      stream.fireConnection("close");
      await sendPromise;
      return (stream.options as { body: Record<string, unknown> }).body;
    }

    // A runtime client whose ListAIModels call resolves when the test says so.
    function clientWithModels(response: ListAIModelsResponse) {
      let release = () => {};
      const released = new Promise<void>((resolve) => {
        release = resolve;
      });
      const listAIModels = vi.fn(async () => {
        await released;
        return response;
      });
      const client = {
        ...mockRuntimeClient,
        runtimeService: { listAIModels },
      } as unknown as RuntimeClient;
      return { client, listAIModels, release };
    }

    function existingConversation(client = mockRuntimeClient) {
      queryClient.setQueryData<GetConversationResponse>(
        getRuntimeServiceGetConversationQueryKey(INSTANCE_ID, {
          conversationId: "conv-1",
        }),
        new GetConversationResponse({
          conversation: { id: "conv-1" },
          isOwner: true,
        }),
      );
      return new Conversation(client, "conv-1");
    }

    function offerModels() {
      queryClient.setQueryData(
        getRuntimeServiceListAIModelsQueryKey(INSTANCE_ID, {}),
        models,
      );
    }

    it("sends the picked model and effort with prompts", async () => {
      offerModels();
      const conversation = existingConversation();
      conversation.modelChoice.set({ model: "deep", effort: "high" });
      const body = await send(conversation);
      expect(body).toMatchObject({ model: "deep", effort: "high" });
    });

    it("sends nothing without a pick, so the conversation keeps its choice", async () => {
      offerModels();
      const body = await send(existingConversation());
      expect(body.model).toBeUndefined();
      expect(body.effort).toBeUndefined();
    });

    it("sends nothing when the AI connector offers no choice", async () => {
      const { client, release } = clientWithModels(
        new ListAIModelsResponse({ models: [] }),
      );
      release();
      const conversation = existingConversation(client);
      conversation.modelChoice.set({ model: "deep", effort: "high" });
      const body = await send(conversation);
      expect(body.model).toBeUndefined();
    });

    it("sends nothing when the model picker is turned off", async () => {
      offerModels();
      featureFlags.chatModelPicker.set(false);
      const conversation = existingConversation();
      conversation.modelChoice.set({ model: "deep", effort: "high" });
      const body = await send(conversation);
      expect(body.model).toBeUndefined();
    });

    it("waits for the models before sending a remembered choice", async () => {
      // A dashboard action can send the first message before the picker has loaded the models.
      rememberModelChoice(INSTANCE_ID, { model: "deep", effort: "high" });
      const { client, listAIModels, release } = clientWithModels(models);
      const conversation = new Conversation(client, NEW_CONVERSATION_ID);
      const bodyPromise = send(conversation);
      await vi.waitFor(() => expect(listAIModels).toHaveBeenCalledOnce());
      expect(fakeStreams).toHaveLength(0);
      release();
      expect(await bodyPromise).toMatchObject({
        model: "deep",
        effort: "high",
      });
    });

    it("starts a new conversation with the last choice made in the project", async () => {
      offerModels();
      rememberModelChoice(INSTANCE_ID, { model: "deep", effort: "high" });
      const body = await send(
        new Conversation(mockRuntimeClient, NEW_CONVERSATION_ID),
      );
      expect(body).toMatchObject({ model: "deep", effort: "high" });
    });

    it("doesn't send the choice with feedback", async () => {
      offerModels();
      const conversation = existingConversation();
      conversation.modelChoice.set({ model: "deep", effort: "high" });
      const feedbackPromise = conversation.submitFeedback("msg-1", "positive");
      await Promise.resolve();
      const stream = latestConnection();
      stream.fireConnection("close");
      await feedbackPromise;
      const body = (stream.options as { body: Record<string, unknown> }).body;
      expect(body.feedbackAgentContext).toBeDefined();
      expect(body.model).toBeUndefined();
    });
  });
});
