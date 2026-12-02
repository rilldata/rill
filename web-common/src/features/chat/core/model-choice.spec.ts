import {
  effortForModel,
  extractAnswerDetails,
  formatAnswerDetails,
  hasModelChoice,
  modelChoiceForRequest,
  rememberModelChoice,
  rememberedModelChoice,
  resolveModelChoice,
} from "@rilldata/web-common/features/chat/core/model-choice";
import {
  MessageContentType,
  ToolName,
} from "@rilldata/web-common/features/chat/core/types";
import {
  AIModel,
  ListAIModelsResponse,
  Message,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { afterEach, describe, expect, it } from "vitest";

const opus = new AIModel({
  id: "claude-opus-5-5",
  displayName: "Claude Opus 5.5",
  efforts: ["low", "medium", "high", "xhigh", "max"],
  defaultEffort: "medium",
});
const sonnet = new AIModel({
  id: "claude-sonnet-5-5",
  displayName: "Claude Sonnet 5.5",
  efforts: ["low", "medium", "high", "xhigh", "max"],
  defaultEffort: "medium",
});
const haiku = new AIModel({
  id: "claude-haiku-4-5",
  displayName: "Claude Haiku 4.5",
  efforts: [],
});
const gemini = new AIModel({
  id: "gemini-3.1-pro-preview",
  displayName: "Gemini 3.1 Pro",
  efforts: ["low", "high"],
  defaultEffort: "low",
});
const models = new ListAIModelsResponse({
  models: [opus, sonnet, haiku],
  defaultModel: "claude-sonnet-5-5",
});

describe("hasModelChoice", () => {
  it("is true for several models or several effort levels", () => {
    expect(hasModelChoice(models)).toBe(true);
    expect(hasModelChoice(new ListAIModelsResponse({ models: [sonnet] }))).toBe(
      true,
    );
  });

  it("is false when there is nothing to choose", () => {
    expect(hasModelChoice(undefined)).toBe(false);
    expect(hasModelChoice(new ListAIModelsResponse())).toBe(false);
    expect(hasModelChoice(new ListAIModelsResponse({ models: [haiku] }))).toBe(
      false,
    );
    expect(
      hasModelChoice(
        new ListAIModelsResponse({ models: [{ id: "x", efforts: ["low"] }] }),
      ),
    ).toBe(false);
  });
});

describe("resolveModelChoice", () => {
  it("uses the defaults without a choice", () => {
    expect(resolveModelChoice(models, {}, {})).toEqual({
      model: sonnet,
      effort: "medium",
      unavailableModel: undefined,
    });
  });

  it("prefers the picked choice over the conversation's stored choice", () => {
    const resolved = resolveModelChoice(
      models,
      { model: "claude-opus-5-5", effort: "max" },
      { model: "claude-sonnet-5-5", effort: "low" },
    );
    expect(resolved?.model).toBe(opus);
    expect(resolved?.effort).toBe("max");
  });

  it("uses the conversation's stored choice", () => {
    const resolved = resolveModelChoice(
      models,
      {},
      { model: "claude-opus-5-5", effort: "high" },
    );
    expect(resolved?.model).toBe(opus);
    expect(resolved?.effort).toBe("high");
  });

  it("falls back to the default model when the stored model is no longer offered", () => {
    const resolved = resolveModelChoice(
      models,
      {},
      { model: "claude-fable-5-2" },
    );
    expect(resolved?.model).toBe(sonnet);
    expect(resolved?.unavailableModel).toBe("claude-fable-5-2");
  });

  it("falls back to the model's default effort for an unsupported effort", () => {
    expect(
      resolveModelChoice(
        models,
        { model: "claude-opus-5-5", effort: "none" },
        {},
      )?.effort,
    ).toBe("medium");
    expect(
      resolveModelChoice(
        models,
        { model: "claude-haiku-4-5", effort: "high" },
        {},
      )?.effort,
    ).toBeUndefined();
  });

  it("returns nothing when no models are offered", () => {
    expect(
      resolveModelChoice(new ListAIModelsResponse(), {}, {}),
    ).toBeUndefined();
  });
});

describe("effortForModel", () => {
  it("keeps the current effort when the model supports it", () => {
    expect(effortForModel(opus, "xhigh")).toBe("xhigh");
  });

  it("moves to the nearest level, preferring the lower one on ties", () => {
    expect(effortForModel(gemini, "medium")).toBe("low");
    expect(effortForModel(gemini, "max")).toBe("high");
  });

  it("uses the model's default without a current effort, and nothing for models without effort", () => {
    expect(effortForModel(gemini, undefined)).toBe("low");
    expect(effortForModel(haiku, "high")).toBeUndefined();
  });
});

describe("modelChoiceForRequest", () => {
  it("sends the picked choice, resolved against the offered models", () => {
    expect(
      modelChoiceForRequest(
        models,
        { model: "claude-opus-5-5", effort: "max" },
        undefined,
      ),
    ).toEqual({ model: "claude-opus-5-5", effort: "max" });
  });

  it("sends the remembered choice for a new conversation", () => {
    expect(
      modelChoiceForRequest(models, {}, { model: "claude-haiku-4-5" }),
    ).toEqual({ model: "claude-haiku-4-5", effort: undefined });
  });

  it("replaces a remembered model that is no longer offered with the default", () => {
    expect(
      modelChoiceForRequest(
        models,
        {},
        { model: "claude-fable-5-2", effort: "max" },
      ),
    ).toEqual({ model: "claude-sonnet-5-5", effort: "max" });
  });

  it("sends nothing to keep the conversation's choice", () => {
    expect(modelChoiceForRequest(models, {}, undefined)).toEqual({});
    expect(modelChoiceForRequest(models, {}, {})).toEqual({});
    expect(
      modelChoiceForRequest(undefined, { model: "claude-opus-5-5" }, undefined),
    ).toEqual({});
  });
});

describe("remembered model choice", () => {
  afterEach(() => localStorage.clear());

  it("is scoped to the project's instance", () => {
    rememberModelChoice("inst-a", { model: "claude-opus-5-5", effort: "max" });
    expect(rememberedModelChoice("inst-a")).toEqual({
      model: "claude-opus-5-5",
      effort: "max",
    });
    expect(rememberedModelChoice("inst-b")).toEqual({});
  });

  it("ignores malformed values", () => {
    localStorage.setItem("rill:chat:model-choice:inst-a", "not json");
    expect(rememberedModelChoice("inst-a")).toEqual({});
    localStorage.setItem(
      "rill:chat:model-choice:inst-a",
      JSON.stringify({ model: 42 }),
    );
    expect(rememberedModelChoice("inst-a")).toEqual({
      model: undefined,
      effort: undefined,
    });
  });
});

describe("answer details", () => {
  const routerResult = (content: object) =>
    new Message({
      tool: ToolName.ROUTER_AGENT,
      contentType: MessageContentType.JSON,
      contentData: JSON.stringify(content),
    });

  it("extracts and formats the model, effort and duration", () => {
    const details = extractAnswerDetails(
      routerResult({
        response: "Revenue is up.",
        agent: "analyst_agent",
        model: "claude-sonnet-5-5",
        model_name: "Claude Sonnet 5.5",
        effort: "xhigh",
        duration_ms: 7800,
      }),
    );
    expect(details).toEqual({
      modelId: "claude-sonnet-5-5",
      modelName: "Claude Sonnet 5.5",
      effort: "xhigh",
      durationMs: 7800,
    });
    expect(formatAnswerDetails(details!)).toMatch(
      /^Claude Sonnet 5\.5 · Extra high · 7\.8\s?s$/,
    );
  });

  it("formats answers from models without effort", () => {
    const details = extractAnswerDetails(
      routerResult({
        response: "Done.",
        model: "claude-haiku-4-5",
        duration_ms: 41_600,
      }),
    );
    expect(formatAnswerDetails(details!)).toMatch(
      /^claude-haiku-4-5 · 42\s?s$/,
    );
  });

  it("is missing for answers without a model, such as from Rill's managed AI", () => {
    expect(
      extractAnswerDetails(routerResult({ response: "Done.", agent: "a" })),
    ).toBeUndefined();
    expect(
      extractAnswerDetails(
        new Message({
          tool: ToolName.ROUTER_AGENT,
          contentType: MessageContentType.TEXT,
          contentData: "Done.",
        }),
      ),
    ).toBeUndefined();
  });
});
