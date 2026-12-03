import type {
  AIModel,
  ListAIModelsResponse,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

/**
 * A model and effort for a conversation. Undefined values mean the AI connector's defaults.
 * A model without an effort means the model's default effort.
 */
export type ModelChoice = {
  model?: string;
  effort?: string;
};

/**
 * The model and effort a conversation uses, resolved against the models the AI connector offers.
 */
export type ResolvedModelChoice = {
  model: AIModel;
  /** Undefined if no effort is sent, so the provider's default applies. */
  effort: string | undefined;
};

/**
 * Returns true if the AI connector offers something to choose: several models, or several effort levels.
 */
export function hasModelChoice(
  models: ListAIModelsResponse | undefined,
): boolean {
  const list = models?.models ?? [];
  return list.length > 1 || list.some((m) => (m.efforts?.length ?? 0) > 1);
}

/**
 * Resolves the model and effort to show in the picker: the choice made in the picker, else the conversation's stored choice.
 * It falls back like the server does when it stores the choice:
 * a model that isn't offered to the default model, and an effort the model doesn't offer to the model's default effort.
 */
export function resolveModelChoice(
  models: ListAIModelsResponse | undefined,
  choice: ModelChoice,
  stored: ModelChoice,
): ResolvedModelChoice | undefined {
  const list = models?.models ?? [];
  if (!list.length) return undefined;

  const requested = choice.model ? choice : stored;
  const find = (id: string | undefined) =>
    id ? list.find((m) => m.id === id) : undefined;
  const model = find(requested.model) ?? find(models?.defaultModel) ?? list[0];
  const effort =
    requested.effort && model.efforts.includes(requested.effort)
      ? requested.effort
      : model.defaultEffort || undefined;
  return { model, effort };
}

/**
 * Returns the label of an effort level, e.g. "Extra high" for "xhigh".
 */
export function effortLabel(effort: string): string {
  switch (effort) {
    case "none":
      return m.chat_effort_none();
    case "minimal":
      return m.chat_effort_minimal();
    case "low":
      return m.chat_effort_low();
    case "medium":
      return m.chat_effort_medium();
    case "high":
      return m.chat_effort_high();
    case "xhigh":
      return m.chat_effort_xhigh();
    case "max":
      return m.chat_effort_max();
    default:
      return effort;
  }
}

/**
 * Returns a short label of an effort level for the segmented control, e.g. "X-high" for "xhigh".
 */
export function effortShortLabel(effort: string): string {
  return effort === "xhigh" ? m.chat_effort_xhigh_short() : effortLabel(effort);
}

const rememberedChoiceKey = (instanceId: string) =>
  `rill:chat:model-choice:${instanceId}`;

/**
 * Remembers the last model and effort picked in a project, so new conversations start with them.
 */
export function rememberModelChoice(
  instanceId: string,
  choice: ModelChoice,
): void {
  try {
    localStorage.setItem(
      rememberedChoiceKey(instanceId),
      JSON.stringify(choice),
    );
  } catch {
    // Storage may be unavailable (e.g. in some embeds); remembering the choice is best-effort.
  }
}

/**
 * Returns the last model and effort picked in a project, if any.
 */
export function rememberedModelChoice(instanceId: string): ModelChoice {
  try {
    const raw = localStorage.getItem(rememberedChoiceKey(instanceId));
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return {};
    const { model, effort } = parsed as Record<string, unknown>;
    return {
      model: typeof model === "string" ? model : undefined,
      effort: typeof effort === "string" ? effort : undefined,
    };
  } catch {
    return {};
  }
}
