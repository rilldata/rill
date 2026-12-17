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
    clampSidebarWidth,
    getMaxSidebarWidth,
    sidebarWidth,
    type ChatActions,
  } from "./sidebar-store";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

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

  let sidebarElement: HTMLDivElement;

  // The width of the row that the chat shares with the page beside it.
  // Until the row is measured, the window's width stands in: the row can't be wider.
  let availableWidth = window.innerWidth;
  $: maxWidth = getMaxSidebarWidth(availableWidth);
  // Only a row narrower than the chat's minimum takes the chat below it.
  $: minWidth = Math.min(SIDEBAR_DEFAULTS.MIN_SIDEBAR_WIDTH, maxWidth);
  // The stored width is the user's choice. Too little room limits what is shown without overwriting it,
  // so the chat returns to the chosen width when there is room again.
  $: width = clampSidebarWidth($sidebarWidth, availableWidth);

  // The chat is laid out as the last item of a flex row, next to the page it belongs to.
  // Wrappers in between, like the dashboard chat's theme boundary, are not rows.
  function findRow(element: HTMLElement) {
    let ancestor = element.parentElement;
    while (ancestor) {
      const { display, flexDirection } = getComputedStyle(ancestor);
      if (display === "flex" && flexDirection === "row") return ancestor;
      ancestor = ancestor.parentElement;
    }
    return document.documentElement;
  }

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

    const row = findRow(sidebarElement);
    // Also reports the row's width right after `observe`.
    const observer = new ResizeObserver(() => {
      availableWidth = row.clientWidth;
    });
    observer.observe(row);
    return () => observer.disconnect();
  });
</script>

<div
  class="chat-sidebar"
  data-ai-ignore
  bind:this={sidebarElement}
  style="--sidebar-width: {width}px;"
  onclick={(e) => {
    e.stopPropagation();
  }}
  role="presentation"
>
  <!-- The handle sits inside the chat (`hang={false}`): the dashboard chat's theme wrapper clips anything outside it. -->
  <Resizer
    min={minWidth}
    max={maxWidth}
    basis={SIDEBAR_DEFAULTS.SIDEBAR_WIDTH}
    dimension={width}
    direction="EW"
    side="left"
    hang={false}
    justify="start"
    label={m.chat_resize_handle()}
    onUpdate={actions.updateSidebarWidth}
  >
    <div class="resize-bar"></div>
  </Resizer>
  <div class="resize-grip" aria-hidden="true"></div>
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

  /* Shown by the resizer along the whole edge on hover, drag and keyboard focus. */
  .resize-bar {
    @apply bg-primary-500 w-1 h-full;
  }

  /* Always visible, so the edge reads as draggable before it is hovered. */
  .resize-grip {
    @apply absolute left-0 top-1/2 -translate-y-1/2;
    @apply w-1 h-8 rounded-r-full bg-gray-400;
    @apply pointer-events-none;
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
</style>
