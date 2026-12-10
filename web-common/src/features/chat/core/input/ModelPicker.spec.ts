import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { ListAIModelsResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { getRuntimeServiceListAIModelsQueryKey } from "@rilldata/web-common/runtime-client";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { tick } from "svelte";
import { get, readable, writable } from "svelte/store";
import { afterEach, describe, expect, it } from "vitest";
import type { Conversation } from "../conversation";
import type { ModelChoice } from "../model-choice";
import ModelPicker from "./ModelPicker.svelte";

const INSTANCE_ID = "picker-instance";

const models = new ListAIModelsResponse({
  models: [
    {
      id: "fast",
      displayName: "Fast",
      efforts: ["low", "medium"],
      defaultEffort: "low",
    },
    {
      id: "deep",
      displayName: "Deep",
      efforts: ["low", "medium", "high"],
      defaultEffort: "low",
    },
  ],
  defaultModel: "fast",
});

function renderPicker() {
  queryClient.setQueryData(
    getRuntimeServiceListAIModelsQueryKey(INSTANCE_ID, {}),
    models,
  );
  const modelChoice = writable<ModelChoice>({});
  const conversation = {
    runtimeClient: { instanceId: INSTANCE_ID },
    conversationId: "conv-1",
    modelChoice,
    getConversationQuery: () =>
      readable({ data: { conversation: { id: "conv-1" } } }),
  } as unknown as Conversation;
  render(ModelPicker, { props: { conversation } });
  return { modelChoice };
}

describe("ModelPicker", () => {
  afterEach(() => {
    queryClient.clear();
    localStorage.clear();
  });

  it("makes each group one tab stop that the arrow keys move through", async () => {
    const { modelChoice } = renderPicker();
    await tick();

    await fireEvent.click(
      screen.getByRole("button", { name: "Model and effort" }),
    );
    await tick();

    // Each group is one tab stop: only its checked option is focusable.
    const fast = screen.getByRole("radio", { name: "Fast" });
    const deep = screen.getByRole("radio", { name: "Deep" });
    expect(fast.getAttribute("tabindex")).toBe("0");
    expect(deep.getAttribute("tabindex")).toBe("-1");

    // The arrow keys move to and pick the next model, which starts at its default effort.
    fast.focus();
    await fireEvent.keyDown(fast, { key: "ArrowDown" });
    await tick();
    expect(document.activeElement).toBe(deep);
    expect(get(modelChoice)).toEqual({ model: "deep", effort: undefined });

    // In the horizontal effort group, the default is checked and the right arrow picks the next level.
    const low = screen.getByRole("radio", { name: "Low" });
    expect(low.getAttribute("tabindex")).toBe("0");
    low.focus();
    await fireEvent.keyDown(low, { key: "ArrowRight" });
    await tick();
    expect(document.activeElement).toBe(
      screen.getByRole("radio", { name: "Medium" }),
    );
    expect(get(modelChoice)).toEqual({ model: "deep", effort: "medium" });
  });
});
