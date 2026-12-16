import {
  hasModelChoice,
  rememberModelChoice,
  rememberedModelChoice,
  resolveModelChoice,
} from "@rilldata/web-common/features/chat/core/model-choice";
import {
  AIModel,
  ListAIModelsResponse,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { afterEach, describe, expect, it } from "vitest";

const opus = new AIModel({
  id: "claude-opus-5-5",
  displayName: "Opus",
  efforts: ["low", "medium", "high", "xhigh", "max"],
  defaultEffort: "medium",
});
const sonnet = new AIModel({
  id: "claude-sonnet-5-5",
  displayName: "Sonnet",
  efforts: ["low", "medium", "high"],
  defaultEffort: "medium",
});
const haiku = new AIModel({
  id: "claude-haiku-4-5",
  displayName: "claude-haiku-4-5",
  efforts: [],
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

  it("starts a newly picked model at its default effort", () => {
    const resolved = resolveModelChoice(
      models,
      { model: "claude-opus-5-5" },
      { model: "claude-sonnet-5-5", effort: "high" },
    );
    expect(resolved?.model).toBe(opus);
    expect(resolved?.effort).toBe("medium");
  });

  it("falls back to the defaults for a model or effort that isn't offered", () => {
    expect(
      resolveModelChoice(models, {}, { model: "claude-fable-5-2" })?.model,
    ).toBe(sonnet);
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
