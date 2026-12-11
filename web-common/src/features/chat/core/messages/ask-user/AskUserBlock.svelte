<!--
  Questions the assistant asked with the ask_user tool, with clickable options.
  - One single-choice question: clicking an option submits.
  - Confirmation (one question with one option): one primary button.
  - Several questions or multi-select: a card per question and one Submit button.
  Once answered it shows the chosen options; once stale (a later message exists) it is disabled.
-->
<script lang="ts">
  import { untrack } from "svelte";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { V1AskUserAnswer } from "@rilldata/web-common/runtime-client";
  import {
    ASK_USER_OTHER_OPTION_ID,
    describeAnswer,
    isConfirmation,
    type AskUserBlock,
    type AskUserQuestion,
  } from "./ask-user-block";

  let {
    block,
    disabled = false,
    onSubmit,
  }: {
    block: AskUserBlock;
    /** E.g. while a response is streaming, or for viewers of a shared conversation. */
    disabled?: boolean;
    onSubmit: (answers: V1AskUserAnswer[]) => void;
  } = $props();

  type Draft = {
    selected: string[];
    notes: Record<string, string>;
    noteOpen: Record<string, boolean>;
    otherText: string;
    skipped: boolean;
  };

  // Questions don't change for a block, since blocks are keyed by their call message.
  const drafts: Record<string, Draft> = $state(
    Object.fromEntries(
      untrack(() => block.questions).map((q) => [
        q.id,
        {
          selected: [],
          notes: {},
          noteOpen: {},
          otherText: "",
          skipped: false,
        },
      ]),
    ),
  );

  const inactive = $derived(disabled || block.state !== "pending");
  const confirmation = $derived(isConfirmation(block.questions));
  const simple = $derived(
    block.questions.length === 1 &&
      !block.questions[0].multi_select &&
      !confirmation,
  );

  let simpleOtherOpen = $state(false);

  function answerFor(q: AskUserQuestion): V1AskUserAnswer | null {
    const d = drafts[q.id];
    if (d.skipped || d.selected.length === 0) return null;
    const otherText = d.otherText.trim();
    if (d.selected.includes(ASK_USER_OTHER_OPTION_ID) && !otherText)
      return null;
    return {
      questionCallId: block.callId,
      questionId: q.id,
      selections: d.selected.map((optionId) =>
        optionId === ASK_USER_OTHER_OPTION_ID
          ? { optionId, note: otherText }
          : { optionId, note: d.notes[optionId]?.trim() || undefined },
      ),
    };
  }

  // Svelte tracks the drafts read by answerFor, so this updates as the user edits.
  const formAnswers = $derived(
    block.questions
      .map(answerFor)
      .filter((a): a is V1AskUserAnswer => a !== null),
  );

  function submit(answers: V1AskUserAnswer[]) {
    if (inactive || answers.length === 0) return;
    onSubmit(answers);
  }

  function submitOption(q: AskUserQuestion, optionId: string, note?: string) {
    submit([
      {
        questionCallId: block.callId,
        questionId: q.id,
        selections: [{ optionId, note }],
      },
    ]);
  }

  function toggle(q: AskUserQuestion, optionId: string) {
    const d = drafts[q.id];
    if (q.multi_select) {
      d.selected = d.selected.includes(optionId)
        ? d.selected.filter((id) => id !== optionId)
        : [...d.selected, optionId];
    } else {
      d.selected = [optionId];
    }
    d.skipped = false;
  }
</script>

<div class="ask-user" class:inactive>
  {#if block.state === "answered"}
    {#each block.questions as q (q.id)}
      {@const answer = block.answers.get(q.id)}
      <div class="question">
        <div class="question-text">{q.question}</div>
        {#if answer}
          <ul class="answer-list">
            {#each describeAnswer(q, answer, m.chat_ask_user_other()) as line, i (i)}
              <li>{line}</li>
            {/each}
          </ul>
        {:else}
          <div class="skipped">{m.chat_ask_user_skipped()}</div>
        {/if}
      </div>
    {/each}
  {:else if confirmation}
    {@const q = block.questions[0]}
    {@const option = q.options[0]}
    <div class="question">
      <div class="question-text">{q.question}</div>
      {#if option.description}
        <div class="option-description">{option.description}</div>
      {/if}
      <div>
        <Button
          type="primary"
          small
          disabled={inactive}
          onClick={() => submitOption(q, option.id)}
        >
          {option.label}
        </Button>
      </div>
    </div>
  {:else if simple}
    {@const q = block.questions[0]}
    <div class="question">
      <div class="question-text">{q.question}</div>
      <div class="option-buttons">
        {#each q.options as option (option.id)}
          <button
            class="option-button"
            disabled={inactive}
            title={option.description}
            onclick={() => submitOption(q, option.id)}
          >
            <span class="option-label">{option.label}</span>
            {#if option.description}
              <span class="option-description">{option.description}</span>
            {/if}
          </button>
        {/each}
        <button
          class="option-button"
          disabled={inactive}
          onclick={() => (simpleOtherOpen = !simpleOtherOpen)}
        >
          <span class="option-label">{m.chat_ask_user_other()}</span>
        </button>
      </div>
      {#if simpleOtherOpen}
        {@const d = drafts[q.id]}
        <div class="other-row">
          <input
            class="text-input"
            placeholder={m.chat_ask_user_other_placeholder()}
            disabled={inactive}
            bind:value={d.otherText}
            onkeydown={(e) => {
              if (e.key === "Enter" && d.otherText.trim()) {
                submitOption(q, ASK_USER_OTHER_OPTION_ID, d.otherText.trim());
              }
            }}
          />
          <Button
            type="primary"
            small
            disabled={inactive || !d.otherText.trim()}
            onClick={() =>
              submitOption(q, ASK_USER_OTHER_OPTION_ID, d.otherText.trim())}
          >
            {m.chat_ask_user_submit()}
          </Button>
        </div>
      {/if}
    </div>
  {:else}
    {#each block.questions as q (q.id)}
      {@const d = drafts[q.id]}
      {@const inputType = q.multi_select ? "checkbox" : "radio"}
      <div class="question card" class:skipped-card={d.skipped}>
        <div class="question-header">
          <div class="question-text">{q.question}</div>
          {#if block.questions.length > 1}
            <label class="skip-toggle">
              <input
                type="checkbox"
                disabled={inactive}
                bind:checked={d.skipped}
              />
              {m.chat_ask_user_skip()}
            </label>
          {/if}
        </div>
        {#each q.options as option (option.id)}
          {@const checked = d.selected.includes(option.id)}
          <div class="option-row">
            <label class="option">
              <input
                type={inputType}
                name={`${block.id}-${q.id}`}
                {checked}
                disabled={inactive || d.skipped}
                onchange={() => toggle(q, option.id)}
              />
              <span class="option-label">{option.label}</span>
              {#if option.description}
                <span class="option-description">{option.description}</span>
              {/if}
            </label>
            {#if checked && !d.skipped}
              {#if d.noteOpen[option.id]}
                <input
                  class="text-input note-input"
                  placeholder={m.chat_ask_user_note_placeholder()}
                  disabled={inactive}
                  bind:value={d.notes[option.id]}
                />
              {:else}
                <button
                  class="add-note"
                  disabled={inactive}
                  onclick={() => (d.noteOpen[option.id] = true)}
                >
                  {m.chat_ask_user_add_note()}
                </button>
              {/if}
            {/if}
          </div>
        {/each}
        <div class="option-row">
          <label class="option">
            <input
              type={inputType}
              name={`${block.id}-${q.id}`}
              checked={d.selected.includes(ASK_USER_OTHER_OPTION_ID)}
              disabled={inactive || d.skipped}
              onchange={() => toggle(q, ASK_USER_OTHER_OPTION_ID)}
            />
            <span class="option-label">{m.chat_ask_user_other()}</span>
          </label>
          {#if d.selected.includes(ASK_USER_OTHER_OPTION_ID) && !d.skipped}
            <input
              class="text-input note-input"
              placeholder={m.chat_ask_user_other_placeholder()}
              disabled={inactive}
              bind:value={d.otherText}
            />
          {/if}
        </div>
      </div>
    {/each}
    <div>
      <Button
        type="primary"
        small
        disabled={inactive || formAnswers.length === 0}
        onClick={() => submit(formAnswers)}
      >
        {m.chat_ask_user_submit()}
      </Button>
    </div>
  {/if}
</div>

<style lang="postcss">
  .ask-user {
    @apply flex w-full flex-col gap-y-2 self-start;
  }

  .ask-user.inactive {
    @apply opacity-80;
  }

  .question {
    @apply flex flex-col gap-y-2;
  }

  .card {
    @apply rounded-md border border-border p-3;
  }

  .skipped-card {
    @apply opacity-60;
  }

  .question-header {
    @apply flex items-start justify-between gap-x-2;
  }

  .question-text {
    @apply text-sm font-medium text-fg-primary;
  }

  .skip-toggle {
    @apply flex shrink-0 items-center gap-x-1 text-xs text-fg-secondary;
  }

  .option-buttons {
    @apply flex flex-wrap gap-2;
  }

  .option-button {
    @apply flex flex-col items-start rounded-md border border-border px-3 py-1.5 text-left;
    @apply text-sm text-fg-primary;
  }

  .option-button:not(:disabled):hover {
    @apply border-primary-400 bg-primary-50;
  }

  .option-button:disabled {
    @apply cursor-not-allowed text-fg-secondary;
  }

  .option-row {
    @apply flex flex-col gap-y-1;
  }

  .option {
    @apply flex items-baseline gap-x-2 text-sm text-fg-primary;
  }

  .option-label {
    @apply text-sm;
  }

  .option-description {
    @apply text-xs text-fg-secondary;
  }

  .other-row {
    @apply flex items-center gap-x-2;
  }

  .text-input {
    @apply flex-1 rounded-md border border-border bg-surface-background px-2 py-1 text-sm;
  }

  .note-input {
    @apply ml-6;
  }

  .add-note {
    @apply ml-6 self-start text-xs text-primary-600;
  }

  .answer-list {
    @apply list-disc pl-5 text-sm text-fg-secondary;
  }

  .skipped {
    @apply text-sm italic text-fg-secondary;
  }
</style>
