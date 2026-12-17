<script lang="ts">
  import { getEditorPlugins } from "@rilldata/web-common/features/chat/core/context/editor-plugins.svelte.ts";
  import {
    getSkillAgent,
    getSkillsPickerOptions,
  } from "@rilldata/web-common/features/chat/core/context/picker/data/skills.ts";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { chatMounted } from "@rilldata/web-common/features/chat/layouts/sidebar/sidebar-store.ts";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
  import { Editor } from "@tiptap/core";
  import { onMount, tick } from "svelte";
  import { readable } from "svelte/store";
  import IconButton from "../../../../components/button/IconButton.svelte";
  import StopCircle from "../../../../components/icons/StopCircle.svelte";
  import type { ConversationManager } from "../conversation-manager";
  import type { ChatConfig } from "@rilldata/web-common/features/chat/core/types.ts";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ArrowUp } from "lucide-svelte";
  import { getAvailableUIActions } from "../ui-actions";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags.ts";
  import ModelPicker from "./ModelPicker.svelte";

  export let conversationManager: ConversationManager;
  export let onSend: (() => void) | undefined = undefined;
  export let noMargin = false;
  export let height: string | undefined = undefined;
  export let config: ChatConfig;
  export let inline = false;
  // Awaited before a shared conversation is forked (see Conversation.sendMessage).
  export let beforeFork: (() => Promise<void> | void) | undefined = undefined;

  let value = "";

  // The project's skills for this chat's agent can be picked with "/".
  const skillAgent = getSkillAgent(config.agent);
  const skillsStore = skillAgent
    ? getSkillsPickerOptions(useRuntimeClient(), skillAgent)
    : readable([]);
  $: hasSkills = $skillsStore.length > 0;

  // The model and effort can be picked when the project's AI connector offers a choice.
  const { chatModelPicker } = featureFlags;

  $: ({ placeholder, additionalContextStoreGetter } = config);
  $: additionalContextStore = additionalContextStoreGetter();
  // Since additionalContextStore is only used within sendMessage it will not be fetched unless used.
  // So use it immediately to get the correct value during sendMesssage.
  $: additionalContext = $additionalContextStore;

  $: currentConversationStore = conversationManager.getCurrentConversation();
  $: currentConversation = $currentConversationStore;
  $: getConversationQuery = currentConversation.getConversationQuery();
  $: draftMessageStore = currentConversation.draftMessage;
  $: isStreamingStore = currentConversation.isStreaming;

  $: value = $draftMessageStore;
  $: disabled = $getConversationQuery?.isLoading || $isStreamingStore;
  $: canSend = !disabled && value.trim();
  $: canCancel = $isStreamingStore;

  let element: HTMLDivElement;
  let editor: Editor;

  // The editor is destroyed with the component, which can happen while a message is in flight or a focus is pending:
  // e.g. the user leaves the page while the response streams. Running a command on a destroyed editor throws.
  function isEditorAlive() {
    return !!editor && !editor.isDestroyed;
  }

  async function sendMessage() {
    if (!canSend) return;

    // Message handling with input focus
    try {
      await currentConversation.sendMessage(
        {
          ...additionalContext,
          uiActions: getAvailableUIActions(),
        },
        {
          onStreamStart: () => {
            if (isEditorAlive()) editor.commands.setContent("");
          },
          beforeFork,
        },
      );
      onSend?.();
    } catch (error) {
      console.error("Failed to send message:", error);
    }

    // Let the parent component manage the input value
    await tick();
    if (isEditorAlive()) editor.commands.focus();
  }

  function cancelStream() {
    currentConversation.cancelStream();
  }

  // Public method to focus input (can be called from parent)
  export function focusInput() {
    tick().then(() => {
      setTimeout(() => {
        if (isEditorAlive()) editor.commands.focus();
      }, 100);
    });
  }

  function startMention() {
    editor.commands.startMention();
  }

  function startSkill() {
    editor.commands.startSkill();
  }

  function startChat(prompt: string) {
    editor.commands.setContent(prompt);
    // Wait for `value` and `canSend` to update before sending the message.`
    tick().then(sendMessage).catch(console.error);
  }

  onMount(() => {
    editor = new Editor({
      element,
      extensions: getEditorPlugins({
        placeholder,
        onSubmit: () => void sendMessage(),
        skillOptions: skillAgent
          ? (client) => getSkillsPickerOptions(client, skillAgent)
          : undefined,
      }),
      content: "",
      editorProps: {
        attributes: {
          class: config.minChatHeight,
          style: height ? `height: ${height};` : "",
        },
      },
      onTransaction: () => {
        // force re-render so `editor.isActive` works as expected
        editor = editor;
      },
      onUpdate: ({ editor }) => {
        draftMessageStore.set(editor.getText());
      },
    });

    const unsubStartChatEvent = eventBus.on("start-chat", startChat);

    chatMounted.set(true);

    return () => {
      chatMounted.set(false);
      editor.destroy();
      unsubStartChatEvent();
    };
  });
</script>

<form
  class:inline
  class="chat-input-form"
  class:no-margin={noMargin}
  onsubmit={(e) => {
    e.preventDefault();
    sendMessage();
  }}
>
  <div class="chat-input-container" bind:this={element}></div>
  <div class="chat-input-footer">
    <button
      class="text-base text-fg-muted"
      type="button"
      onclick={startMention}
    >
      @
    </button>
    {#if hasSkills}
      <button
        class="text-base text-fg-muted"
        type="button"
        aria-label={m.chat_insert_skill()}
        onclick={startSkill}
      >
        /
      </button>
    {/if}
    <div class="grow"></div>
    {#if $chatModelPicker}
      <ModelPicker
        conversation={currentConversation}
        disabled={$isStreamingStore}
      />
    {/if}
    <div>
      {#if canCancel}
        <IconButton
          ariaLabel={m.chat_cancel_streaming()}
          disableHover
          onclick={cancelStream}
        >
          <span class="stop-icon">
            <StopCircle size="1.2em" />
          </span>
        </IconButton>
      {:else}
        <Button
          type="primary"
          label={m.chat_send_message()}
          disabled={!canSend}
          square
          onClick={sendMessage}
        >
          <ArrowUp size="16px" />
        </Button>
      {/if}
    </div>
  </div>
</form>

<style lang="postcss">
  .chat-input-form {
    @apply flex flex-col gap-1 p-3 mx-4 mb-4;
    @apply border rounded-md bg-input;
    transition: border-color 0.2s;
  }

  .chat-input-form:focus-within {
    @apply border-ring-focus;
  }

  .chat-input-form.no-margin {
    margin: 0;
  }

  :global(.tiptap) {
    @apply outline-none;
    @apply text-sm leading-relaxed;
  }

  .chat-input-container {
    @apply relative w-full max-h-32 overflow-auto;
  }

  /* iOS Safari zooms into a focused field whose text is under 16px,
     so the composer stays at 16px on phones. */
  .chat-input-container :global(.tiptap) {
    @apply max-sm:text-[16px];
  }

  :global(.tiptap p.is-editor-empty:first-child::before) {
    content: attr(data-placeholder);
    @apply text-fg-muted pointer-events-none absolute;
  }

  /* The placeholder is absolute, so it adds no height: a wrapped one had its
     second line cut off by the one-line field. It keeps to one line instead,
     and the @ and / buttons below still show what it describes. */
  .chat-input-container :global(.tiptap p.is-editor-empty:first-child::before) {
    @apply inset-x-0 truncate;
  }

  .stop-icon {
    color: #9ca3af; /* gray-400 base */
    display: flex;
    align-items: center;
    justify-content: center;
    transition:
      transform 120ms ease,
      color 160ms ease,
      filter 160ms ease;
    will-change: transform;
  }
  .stop-icon:hover {
    color: #6b7280; /* gray-500 on hover */
    transform: scale(1.04);
    filter: drop-shadow(0 1px 0 rgba(0, 0, 0, 0.02));
  }
  .stop-icon:active {
    transform: scale(0.97);
  }

  .chat-input-footer {
    @apply flex flex-row items-center gap-x-2 min-w-0;
  }

  /* Comfortable touch targets on mobile; desktop sizing is unchanged. */
  @media (max-width: 640px) {
    .chat-input-footer :global(button) {
      @apply inline-flex items-center justify-center min-h-[44px] min-w-[44px];
    }

    /* The @ and / glyphs sit at the start of their 44px targets, so @ lines up
       with the text above; the second one cancels the footer gap so the two
       glyphs don't drift apart. */
    .chat-input-footer > button {
      @apply justify-start;
    }

    .chat-input-footer > button + button {
      @apply -ml-2;
    }
  }
</style>
