<script lang="ts">
  import { beforeNavigate } from "$app/navigation";
  import { onMount } from "svelte";
  import Resizer from "../../../../layout/Resizer.svelte";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { getConversationManager } from "../../core/conversation-manager";
  import ChatInput from "../../core/input/ChatInput.svelte";
  import Messages from "../../core/messages/Messages.svelte";
  import SidebarHeader from "./SidebarHeader.svelte";
  import {
    SIDEBAR_DEFAULTS,
    sidebarWidth,
    type ChatActions,
  } from "./sidebar-store";

  import type {
    ChatConfig,
    ChatSurface,
  } from "@rilldata/web-common/features/chat/core/types.ts";

  export let config: ChatConfig;
  export let actions: ChatActions;
  export let surface: ChatSurface;

  const runtimeClient = useRuntimeClient();

  // Initialize conversation manager with browser storage for conversation management
  $: conversationManager = getConversationManager(runtimeClient, {
    conversationState: "browserStorage",
    agent: config.agent,
    surface,
  });

  let chatInputComponent: ChatInput;

  function onMessageSend() {
    chatInputComponent?.focusInput();
  }

  function onNewConversation() {
    chatInputComponent?.focusInput();
  }

  // Clean up conversation manager resources when switching projects
  beforeNavigate(({ from, to }) => {
    const currentProject = from?.params?.project;
    const targetProject = to?.params?.project;

    // Clear conversation only when switching projects
    if (currentProject !== targetProject) {
      conversationManager.enterNewConversationMode();
    }
  });

  onMount(() => {
    chatInputComponent?.focusInput();
  });
</script>

<div
  class="chat-sidebar"
  data-ai-ignore
  style="--sidebar-width: {$sidebarWidth}px;"
  onclick={(e) => {
    e.stopPropagation();
  }}
  role="presentation"
>
  <Resizer
    min={SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH}
    max={SIDEBAR_DEFAULTS.MAX_SIDEBAR_WIDTH}
    basis={SIDEBAR_DEFAULTS.SIDEBAR_WIDTH}
    dimension={$sidebarWidth}
    direction="EW"
    side="left"
    onUpdate={actions.updateSidebarWidth}
  />
  <div class="chat-sidebar-content">
    <div class="chatbot-header-container">
      <SidebarHeader
        {conversationManager}
        {onNewConversation}
        onClose={actions.closeChat}
      />
    </div>
    <Messages {conversationManager} layout="sidebar" {config} />
    <ChatInput
      {conversationManager}
      bind:this={chatInputComponent}
      onSend={onMessageSend}
      {config}
    />
  </div>
</div>

<style lang="postcss">
  .chat-sidebar {
    @apply flex flex-col relative h-full bg-surface-background chrome-border;
    width: var(--sidebar-width);
  }

  .chat-sidebar-content {
    display: flex;
    flex-direction: column;
    height: 100%;
    overflow: hidden;
    flex: 1;
  }

  .chatbot-header-container {
    position: relative;
    flex-shrink: 0;
  }

  /* On narrow viewports the resizable sidebar takes over the full width rather
     than squeezing the dashboard into an unusable sliver. */
  @media (max-width: 640px) {
    .chat-sidebar {
      width: 100vw;
    }
  }
</style>
