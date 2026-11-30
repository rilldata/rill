<!-- Renders assistant responses from router_agent. -->
<script lang="ts">
  import { enhanceCitationLinks } from "@rilldata/web-common/features/chat/core/messages/text/enhance-citation-links.ts";
  import Markdown from "../../../../../components/markdown/Markdown.svelte";
  import type { Conversation } from "../../conversation";
  import FeedbackButtons from "../../feedback/FeedbackButtons.svelte";
  import { extractMessageText } from "../../utils";
  import {
    extractAnswerDetails,
    formatAnswerDetails,
  } from "../../model-choice";
  import type { TextBlock } from "./text-block";

  export let block: TextBlock;
  export let conversation: Conversation;
  export let onDownvote: (messageId: string) => void;

  $: message = block.message;
  $: messageId = message.id ?? "";

  // Safety net: strip wrapper if the LLM wraps the entire response in ```markdown fences
  $: content = extractMessageText(message).replace(
    /^```markdown\n([\s\S]*)\n```$/,
    "$1",
  );

  // The model that answered, when the project's AI connector lets people choose it.
  $: answerDetails = extractAnswerDetails(message);
</script>

<div class="chat-message">
  <div class="chat-message-content" use:enhanceCitationLinks={conversation}>
    <Markdown {content} />
  </div>
  <div class="chat-message-actions">
    <FeedbackButtons
      {messageId}
      {conversation}
      feedback={block.feedback}
      {onDownvote}
    />
    {#if answerDetails}
      <span class="answer-details" title={answerDetails.modelId}>
        {formatAnswerDetails(answerDetails)}
      </span>
    {/if}
  </div>
</div>

<style lang="postcss">
  .chat-message {
    @apply max-w-full;
  }

  .chat-message-content {
    @apply py-2;
    @apply text-sm leading-relaxed break-words;
    @apply text-fg-primary;
  }

  .chat-message-actions {
    @apply flex items-start gap-x-1.5 pb-2;
  }

  .answer-details {
    @apply text-xs leading-6 text-fg-muted truncate;
  }
</style>
