import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import AskUserBlock from "./AskUserBlock.svelte";
import type {
  AskUserBlock as AskUserBlockType,
  AskUserQuestion,
} from "./ask-user-block";

function renderBlock(questions: AskUserQuestion[]) {
  const onSubmit = vi.fn();
  const block: AskUserBlockType = {
    type: "ask-user",
    id: "ask-user-call1",
    callId: "call1",
    questions,
    state: "pending",
    answers: new Map(),
  };
  render(AskUserBlock, { props: { block, onSubmit } });
  return onSubmit;
}

const incremental: AskUserQuestion = {
  id: "incremental",
  question: "Incremental?",
  options: [
    { id: "yes", label: "Yes" },
    { id: "no", label: "No" },
  ],
};

const tables: AskUserQuestion = {
  id: "tables",
  question: "Which tables?",
  options: [
    { id: "orders", label: "Orders" },
    { id: "customers", label: "Customers" },
  ],
  multi_select: true,
};

describe("AskUserBlock", () => {
  it("submits a single-choice question on click", async () => {
    const onSubmit = renderBlock([incremental]);

    await fireEvent.click(screen.getByText("No"));

    expect(onSubmit).toHaveBeenCalledWith([
      {
        questionCallId: "call1",
        questionId: "incremental",
        selections: [{ optionId: "no", note: undefined }],
      },
    ]);
  });

  it("submits a confirmation with one click", async () => {
    const onSubmit = renderBlock([
      {
        id: "confirm",
        question: "Delete the orders model?",
        options: [{ id: "delete", label: "Delete it" }],
      },
    ]);

    expect(screen.queryByText("Other")).toBeNull();
    await fireEvent.click(screen.getByText("Delete it"));

    expect(onSubmit).toHaveBeenCalledWith([
      {
        questionCallId: "call1",
        questionId: "confirm",
        selections: [{ optionId: "delete", note: undefined }],
      },
    ]);
  });

  it("submits several questions with one skipped", async () => {
    const onSubmit = renderBlock([tables, incremental]);
    const submit = screen.getByText("Submit").closest("button")!;
    expect(submit.disabled).toBe(true);

    await fireEvent.click(screen.getByLabelText("Orders"));
    await fireEvent.click(screen.getByLabelText("Customers"));
    await fireEvent.click(screen.getAllByLabelText("Skip")[1]);
    expect(submit.disabled).toBe(false);
    await fireEvent.click(submit);

    expect(onSubmit).toHaveBeenCalledWith([
      {
        questionCallId: "call1",
        questionId: "tables",
        selections: [
          { optionId: "orders", note: undefined },
          { optionId: "customers", note: undefined },
        ],
      },
    ]);
  });

  it("requires text for Other", async () => {
    const onSubmit = renderBlock([tables, incremental]);
    const submit = screen.getByText("Submit").closest("button")!;

    await fireEvent.click(screen.getAllByLabelText("Other")[0]);
    expect(submit.disabled).toBe(true);

    await fireEvent.input(screen.getByPlaceholderText("Type your answer"), {
      target: { value: "refunds" },
    });
    expect(submit.disabled).toBe(false);
    await fireEvent.click(submit);

    expect(onSubmit).toHaveBeenCalledWith([
      {
        questionCallId: "call1",
        questionId: "tables",
        selections: [{ optionId: "other", note: "refunds" }],
      },
    ]);
  });
});
