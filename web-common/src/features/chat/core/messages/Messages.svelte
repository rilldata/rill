<script lang="ts">
  import { createQuery } from "@tanstack/svelte-query";
  import { afterUpdate } from "svelte";
  import { getRuntimeServiceListToolsQueryOptions } from "../../../../runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import DelayedSpinner from "../../../entity-management/DelayedSpinner.svelte";
  import type { ConversationManager } from "../conversation-manager";
  import FeedbackModal from "../feedback/FeedbackModal.svelte";
  import { type ChatConfig } from "../types";
  import ChartBlock from "./chart/ChartBlock.svelte";
  import Error from "./Error.svelte";
  import FileDiffBlock from "./file-diff/FileDiffBlock.svelte";
  import AssistantMessage from "./text/AssistantMessage.svelte";
  import UserMessage from "./text/UserMessage.svelte";
  import ThinkingBlock from "./thinking/ThinkingBlock.svelte";
  import WorkingBlock from "./working/WorkingBlock.svelte";
  import SimpleToolCallBlock from "@rilldata/web-common/features/chat/core/messages/simple-tool-call/SimpleToolCallBlock.svelte";
  import ErrorMessage from "@rilldata/web-common/features/chat/core/messages/error/ErrorMessage.svelte";
  import McpAuthRequiredBlock from "./mcp-auth-required/McpAuthRequiredBlock.svelte";
  import AskUserBlock from "./ask-user/AskUserBlock.svelte";
  import { getAvailableUIActions } from "../ui-actions";
  import type { V1AskUserAnswer } from "@rilldata/web-common/runtime-client";
  import SuggestedPrompts from "@rilldata/web-common/features/chat/core/suggested-prompts/SuggestedPrompts.svelte";
  import MemoryUpdateChip from "@rilldata/web-common/features/chat/memory/MemoryUpdateChip.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { readable } from "svelte/store";

  export let conversationManager: ConversationManager;
  export let layout: "sidebar" | "fullpage";
  export let config: ChatConfig;

  // Feedback modal state (UI concern - stays here)
  let feedbackModalOpen = false;
  let pendingFeedbackMessageId: string | null = null;

  const runtimeClient = useRuntimeClient();

  // Prefetch tools metadata for tool call display names
  const listToolsQueryOptionsStore = getRuntimeServiceListToolsQueryOptions(
    runtimeClient,
    {},
  );
  const listToolsQuery = createQuery(listToolsQueryOptionsStore);
  $: tools = $listToolsQuery.data?.tools;

  let messagesContainer: HTMLDivElement;

  $: currentConversationStore = conversationManager.getCurrentConversation();
  $: currentConversation = $currentConversationStore;
  $: getConversationQuery = currentConversation.getConversationQuery();

  // Error handling
  $: conversationQueryError = currentConversation.getConversationQueryError();
  $: hasConversationLoadError = !!$conversationQueryError;
  $: streamErrorStore = currentConversation.streamError;
  $: hasStreamError = !!$streamErrorStore;

  // Message blocks for display
  $: blocksStore = currentConversation.getBlocks();
  $: blocks = $blocksStore;

  // Answers to ask_user questions are sent with the same context as a typed message.
  // Only the owner can answer, since forking a shared conversation changes its message IDs.
  $: additionalContextStore = config.additionalContextStoreGetter();
  $: additionalContext = $additionalContextStore;
  $: isStreaming = $isStreamingStore;
  $: isStreamingStore = currentConversation.isStreaming;
  $: canAnswer = !isStreaming && ($getConversationQuery.data?.isOwner ?? true);

  function answerQuestions(answers: V1AskUserAnswer[]) {
    void currentConversation.answerQuestions(answers, {
      ...additionalContext,
      uiActions: getAvailableUIActions(),
    });
  }

  // Check if conversation is empty (for empty state display)
  $: isConversationEmpty =
    ($getConversationQuery.data?.messages?.length ?? 0) === 0;

  // Starter prompts for the empty state
  $: suggestedPromptsStore =
    config.suggestedPromptsStoreGetter?.(runtimeClient) ?? readable([]);
  $: suggestedPrompts = $suggestedPromptsStore;

  // Track previous block count to detect new content and previous block type to detect block changing.
  // This is used to determine whether to scroll to bottom of messages container or not.
  let previousBlockCount = 0;
  let previousBlockType = "";

  // Auto-scroll behavior:
  // - Always scroll when new blocks are added or if the last block changes (new message sent or response started)
  // - Only scroll during streaming if user is near the bottom (respect scroll position)
  afterUpdate(() => {
    const currentBlockCount = blocks.length;
    const currentBlockType = blocks[currentBlockCount - 1]?.type ?? "";
    const hasBlockChanged =
      currentBlockCount > previousBlockCount ||
      currentBlockType !== previousBlockType;
    previousBlockCount = currentBlockCount;
    previousBlockType = currentBlockType;

    if (messagesContainer && layout === "sidebar") {
      if (hasBlockChanged || isNearBottom(messagesContainer)) {
        scrollToBottom(messagesContainer);
      }
    } else if (layout === "fullpage") {
      const parentWrapper = messagesContainer.closest(".chat-messages-wrapper");
      if (parentWrapper && (hasBlockChanged || isNearBottom(parentWrapper))) {
        scrollToBottom(parentWrapper);
      }
    }
  });

  // Feedback modal handlers
  function handleDownvote(messageId: string) {
    pendingFeedbackMessageId = messageId;
    feedbackModalOpen = true;
  }

  function handleFeedbackModalClose() {
    feedbackModalOpen = false;
    pendingFeedbackMessageId = null;
  }

  function isNearBottom(element: Element, threshold = 100): boolean {
    const { scrollTop, scrollHeight, clientHeight } = element;
    return scrollHeight - scrollTop - clientHeight <= threshold;
  }

  function scrollToBottom(element: Element) {
    element.scrollTop = element.scrollHeight;
  }
</script>

<div
  class="chat-messages"
  class:sidebar={layout === "sidebar"}
  class:fullpage={layout === "fullpage"}
  bind:this={messagesContainer}
>
  {#if $getConversationQuery.isLoading}
    <div class="chat-loading">
      <DelayedSpinner isLoading={$getConversationQuery.isLoading} size="24px" />
    </div>
  {:else if hasConversationLoadError}
    <Error headline={m.chat_unable_to_load()} error={$conversationQueryError} />
  {:else if isConversationEmpty}
    <div class="chat-empty">
      <!-- <div class="chat-empty-icon">💬</div> -->
      <div class="chat-empty-title">{m.chat_how_can_i_help()}</div>
      <div class="chat-empty-subtitle">
        {config.emptyChatLabel}
      </div>
      {#if suggestedPrompts.length > 0}
        <SuggestedPrompts prompts={suggestedPrompts} {layout} />
      {/if}
    </div>
  {:else}
    {#each blocks as block (block.id)}
      {#if block.type === "text"}
        {#if block.isError}
          <ErrorMessage message={block.message} />
        {:else if block.message.role === "user"}
          <UserMessage message={block.message} />
        {:else if block.message.role === "assistant"}
          <AssistantMessage
            {block}
            conversation={currentConversation}
            onDownvote={handleDownvote}
          />
        {/if}
      {:else if block.type === "thinking"}
        <ThinkingBlock {block} {tools} />
      {:else if block.type === "working"}
        <WorkingBlock />
      {:else if block.type === "chart"}
        <ChartBlock {block} {tools} />
      {:else if block.type === "file-diff"}
        <FileDiffBlock {block} {tools} />
      {:else if block.type === "simple-tool-call-block"}
        <SimpleToolCallBlock {block} {tools} />
      {:else if block.type === "memory-update"}
        <MemoryUpdateChip {block} />
      {:else if block.type === "mcp-auth-required"}
        <McpAuthRequiredBlock {block} />
      {:else if block.type === "ask-user"}
        <AskUserBlock
          {block}
          disabled={!canAnswer}
          onSubmit={answerQuestions}
        />
      {/if}
    {/each}
  {/if}
  {#if hasStreamError}
    <Error headline={m.chat_failed_to_generate()} error={$streamErrorStore} />
  {/if}
</div>

<FeedbackModal
  open={feedbackModalOpen}
  messageId={pendingFeedbackMessageId}
  conversation={currentConversation}
  agent={config.agent}
  onClose={handleFeedbackModalClose}
/>

<style lang="postcss">
  .chat-messages {
    @apply flex-1;
    @apply flex flex-col gap-2 py-3 pb-12;
  }

  .chat-messages.sidebar {
    @apply overflow-y-auto;
    @apply px-4;
  }

  .chat-messages.fullpage {
    @apply p-4;
    @apply max-w-3xl mx-auto w-full;
    @apply min-h-full;
  }

  .chat-empty {
    @apply flex flex-col;
    @apply items-center justify-center;
    @apply h-full text-center;
    @apply text-fg-secondary;
  }

  .chat-messages.fullpage .chat-empty {
    @apply py-16 px-8;
  }

  .chat-empty-title {
    @apply text-base font-semibold;
    @apply text-fg-secondary mb-1;
  }

  .chat-messages.fullpage .chat-empty-title {
    @apply text-2xl font-semibold;
    @apply text-fg-primary mb-2;
  }

  .chat-empty-subtitle {
    @apply text-xs text-fg-secondary;
  }

  .chat-messages.fullpage .chat-empty-subtitle {
    @apply text-base text-fg-secondary;
  }

  @media (max-width: 640px) {
    .chat-messages.fullpage .chat-empty {
      padding-top: 2rem;
      padding-bottom: 2rem;
      padding-left: 1rem;
      padding-right: 1rem;
    }

    .chat-messages.fullpage .chat-empty-title {
      font-size: 1.25rem;
      line-height: 1.75rem;
    }

    .chat-messages.fullpage .chat-empty-subtitle {
      font-size: 0.875rem;
      line-height: 1.25rem;
    }
  }
</style>
