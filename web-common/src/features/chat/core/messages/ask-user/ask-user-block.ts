import type { Message } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import type { V1AskUserAnswer } from "@rilldata/web-common/runtime-client";
import { MessageContentType } from "../../types";

/** Reserved option ID for a free-text answer; mirrors AskUserOtherOptionID in runtime/ai/ask_user.go. */
export const ASK_USER_OTHER_OPTION_ID = "other";

export interface AskUserOption {
  id: string;
  label: string;
  description?: string;
}

export interface AskUserQuestion {
  id: string;
  question: string;
  options: AskUserOption[];
  multi_select?: boolean;
}

/**
 * - pending: can be answered
 * - answered: a later turn carried answers to it
 * - stale: a later turn exists that did not answer it
 */
export type AskUserState = "pending" | "answered" | "stale";

export type AskUserBlock = {
  type: "ask-user";
  id: string;
  callId: string;
  questions: AskUserQuestion[];
  state: AskUserState;
  /** Answers keyed by question ID; only set when answered. */
  answers: Map<string, V1AskUserAnswer>;
};

export function createAskUserBlock(
  callMessage: Message,
  resultMessage: Message | undefined,
): AskUserBlock | null {
  // A rejected call was never meant for the user; the model retries or explains.
  if (resultMessage?.contentType === MessageContentType.ERROR) return null;

  const questions = parseAskUserQuestions(callMessage);
  if (!questions.length) return null;

  return {
    type: "ask-user",
    id: `ask-user-${callMessage.id}`,
    callId: callMessage.id,
    questions,
    state: "pending",
    answers: new Map(),
  };
}

export function parseAskUserQuestions(callMessage: Message): AskUserQuestion[] {
  try {
    const content = JSON.parse(callMessage.contentData || "") as {
      questions?: AskUserQuestion[];
    };
    return content.questions ?? [];
  } catch {
    return [];
  }
}

/** A single question with one option is a one-click confirmation. */
export function isConfirmation(questions: AskUserQuestion[]): boolean {
  return questions.length === 1 && questions[0].options.length === 1;
}

/**
 * Returns the labels of an answer's selections, with notes, for display.
 */
export function describeAnswer(
  question: AskUserQuestion,
  answer: V1AskUserAnswer,
  otherLabel: string,
): string[] {
  return (answer.selections ?? []).map((sel) => {
    if (sel.optionId === ASK_USER_OTHER_OPTION_ID) {
      return `${otherLabel}: ${sel.note ?? ""}`;
    }
    const label =
      question.options.find((o) => o.id === sel.optionId)?.label ??
      sel.optionId ??
      "";
    return sel.note ? `${label} (${sel.note})` : label;
  });
}
