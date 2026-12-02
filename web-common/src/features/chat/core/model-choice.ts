import type {
  AIModel,
  ListAIModelsResponse,
  Message,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { MessageContentType, ToolName } from "./types";

/**
 * A model and effort for a conversation. Undefined values mean the AI connector's defaults.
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
  /** Undefined if the model has no effort setting. */
  effort: string | undefined;
  /** Set if the conversation's model is no longer offered, so the default model is used instead. */
  unavailableModel?: string;
};

/**
 * Effort levels from the least to the most reasoning. They match the effort levels in runtime/drivers/ai_models.go.
 */
export const EFFORT_LEVELS = [
  "none",
  "minimal",
  "low",
  "medium",
  "high",
  "xhigh",
  "max",
] as const;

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
 * Resolves the model and effort to show and send, in order of precedence:
 * the choice made in the picker, then the conversation's stored choice, then the connector's defaults.
 * A model that is no longer offered falls back to the default model, and an effort the model doesn't support to the model's default effort.
 */
export function resolveModelChoice(
  models: ListAIModelsResponse | undefined,
  choice: ModelChoice,
  stored: ModelChoice,
): ResolvedModelChoice | undefined {
  const list = models?.models ?? [];
  if (!list.length) return undefined;

  const find = (id: string | undefined) =>
    id ? list.find((m) => m.id === id) : undefined;
  const defaultModel = find(models?.defaultModel) ?? list[0];

  const requested = choice.model ?? stored.model;
  let model = find(requested);
  let unavailableModel: string | undefined;
  if (!model) {
    model = defaultModel;
    // Only flag models the conversation stored; a stale remembered choice is silently replaced.
    if (!choice.model && stored.model) unavailableModel = stored.model;
  }

  const efforts = model.efforts ?? [];
  const requestedEffort = choice.effort ?? stored.effort;
  let effort: string | undefined;
  if (efforts.length) {
    effort =
      requestedEffort && efforts.includes(requestedEffort)
        ? requestedEffort
        : model.defaultEffort || efforts[0];
  }

  return { model, effort, unavailableModel };
}

/**
 * Returns the model and effort to send with a message.
 * It sends the choice picked in the picker, or for a new conversation the last choice made in the project, resolved against the offered models.
 * It sends nothing otherwise, so the conversation keeps its stored choice.
 */
export function modelChoiceForRequest(
  models: ListAIModelsResponse | undefined,
  choice: ModelChoice,
  remembered: ModelChoice | undefined,
): ModelChoice {
  const requested = choice.model || choice.effort ? choice : remembered;
  if (!requested?.model && !requested?.effort) return {};
  const resolved = resolveModelChoice(models, requested, {});
  if (!resolved) return {};
  return { model: resolved.model.id, effort: resolved.effort };
}

/**
 * Picks the effort for a newly selected model: the current effort if the model supports it, else the closest level it has.
 * Ties go to the lower level, which is faster and cheaper.
 */
export function effortForModel(
  model: AIModel,
  current: string | undefined,
): string | undefined {
  const efforts = model.efforts ?? [];
  if (!efforts.length) return undefined;
  if (!current) return model.defaultEffort || efforts[0];
  if (efforts.includes(current)) return current;

  const target = EFFORT_LEVELS.indexOf(
    current as (typeof EFFORT_LEVELS)[number],
  );
  let best = efforts[0];
  let bestDistance = Infinity;
  for (const effort of efforts) {
    const distance = Math.abs(
      EFFORT_LEVELS.indexOf(effort as (typeof EFFORT_LEVELS)[number]) - target,
    );
    if (distance < bestDistance) {
      best = effort;
      bestDistance = distance;
    }
  }
  return best;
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

/**
 * The model that answered a message and how long it took.
 */
export type AnswerDetails = {
  modelId: string;
  modelName: string;
  effort?: string;
  durationMs?: number;
};

/**
 * Extracts the answer details from a router_agent result. They are missing for Rill's managed AI and older answers.
 */
export function extractAnswerDetails(
  message: Message,
): AnswerDetails | undefined {
  if (
    message.tool !== ToolName.ROUTER_AGENT ||
    message.contentType !== MessageContentType.JSON
  ) {
    return undefined;
  }
  try {
    const parsed = JSON.parse(message.contentData ?? "") as Record<
      string,
      unknown
    >;
    if (typeof parsed.model !== "string" || !parsed.model) return undefined;
    return {
      modelId: parsed.model,
      modelName:
        typeof parsed.model_name === "string" && parsed.model_name
          ? parsed.model_name
          : parsed.model,
      effort:
        typeof parsed.effort === "string" && parsed.effort
          ? parsed.effort
          : undefined,
      durationMs:
        typeof parsed.duration_ms === "number" ? parsed.duration_ms : undefined,
    };
  } catch {
    return undefined;
  }
}

/**
 * Formats answer details for display, e.g. "Claude Sonnet 5.5 · Medium · 7.8s".
 */
export function formatAnswerDetails(details: AnswerDetails): string {
  const duration =
    details.durationMs !== undefined
      ? new Intl.NumberFormat(undefined, {
          style: "unit",
          unit: "second",
          unitDisplay: "narrow",
          maximumFractionDigits: details.durationMs < 10_000 ? 1 : 0,
        }).format(details.durationMs / 1000)
      : undefined;

  if (details.effort && duration) {
    return m.chat_answer_details_effort_duration({
      model: details.modelName,
      effort: effortLabel(details.effort),
      duration,
    });
  }
  if (details.effort) {
    return m.chat_answer_details_effort({
      model: details.modelName,
      effort: effortLabel(details.effort),
    });
  }
  if (duration) {
    return m.chat_answer_details_duration({
      model: details.modelName,
      duration,
    });
  }
  return details.modelName;
}
