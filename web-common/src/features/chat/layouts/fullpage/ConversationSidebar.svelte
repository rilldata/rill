<script lang="ts">
  import type { Conversation } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import Button from "../../../../components/button/Button.svelte";
  import HideSidebar from "../../../../components/icons/HideSidebar.svelte";
  import PlusIcon from "../../../../components/icons/PlusIcon.svelte";
  import DelayedContent from "../../../entity-management/DelayedContent.svelte";
  import Spinner from "../../../entity-management/Spinner.svelte";
  import { EntityStatus } from "../../../entity-management/types";
  import type { ConversationManager } from "../../core/conversation-manager";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import MemoryButton from "../../memory/MemoryButton.svelte";
  import { formatConversationTitle } from "@rilldata/web-common/features/chat/core/context/conversation-title.ts";
  import { getInlineChatContextMetadata } from "@rilldata/web-common/features/chat/core/context/metadata.ts";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import ConversationSidebarEntry from "@rilldata/web-common/features/chat/layouts/fullpage/ConversationSidebarEntry.svelte";

  export let conversationManager: ConversationManager;
  export let basePath: string;
  export let collapsed = false;
  // Rendered inside the phone drawer: fills it instead of taking the sidebar width.
  export let drawer = false;
  export let onToggle: () => void = () => {};
  export let onConversationClick: () => void = () => {};
  export let onNewConversationClick: () => void = () => {};

  $: currentConversation = conversationManager.getCurrentConversation();
  $: getConversationQuery = $currentConversation?.getConversationQuery();
  $: currentConversationDto = $getConversationQuery?.data?.conversation ?? null;

  $: listConversationsQuery = conversationManager.listConversationsQuery();

  const contextMetadata = getInlineChatContextMetadata(useRuntimeClient());
  // Reactive so that titles are re-rendered once the metadata used for reference labels loads.
  $: getTitle = (conversation: Conversation) =>
    formatConversationTitle(conversation.title ?? "", $contextMetadata) ||
    m.chat_new_conversation();

  $: conversations = ($listConversationsQuery.data?.conversations ?? []).filter(
    (c) => c.userAgent !== "rill/report",
  );
  $: isLoading = $listConversationsQuery.isLoading;
  $: isError = $listConversationsQuery.isError;

  // Handle conversation item clicks (for focus, navigation handled by href)
  function handleConversationItemClick() {
    onConversationClick();
  }

  // Leave the deleted conversation if it was open
  function handleConversationDeleted(conversationId: string | undefined) {
    if (conversationId !== currentConversationDto?.id) return;
    conversationManager.enterNewConversationMode();
  }

  // Handle new conversation button click (for focus, navigation handled by href)
  function handleNewConversationButtonClick() {
    conversationManager.enterNewConversationMode();
    onNewConversationClick();
  }
</script>

<div class="conversation-sidebar" class:collapsed class:drawer>
  {#if collapsed}
    <!-- Collapsed state: icon-only buttons -->
    <div class="collapsed-actions">
      <span title={m.chat_expand_sidebar()}>
        <Button type="secondary" square onClick={onToggle}>
          <HideSidebar side="left" open={false} size="16px" />
        </Button>
      </span>
      <span title={m.chat_new_conversation()}>
        <Button
          type="secondary"
          square
          href={`${basePath}?new=true`}
          onClick={handleNewConversationButtonClick}
        >
          <PlusIcon size="14px" />
        </Button>
      </span>
    </div>

    <div class="collapsed-footer">
      <MemoryButton variant="square" conversationBasePath={basePath} />
      <slot name="collapsed-footer" />
    </div>
  {:else}
    <!-- Expanded state: full sidebar -->
    <div class="conversation-sidebar-header">
      <div class="header-row">
        <span title={m.chat_collapse_sidebar()}>
          <Button type="secondary" square onClick={onToggle}>
            <HideSidebar side="left" open={true} size="16px" />
          </Button>
        </span>
        <Button
          type="secondary"
          href={`${basePath}?new=true`}
          class="new-conversation-btn"
          onClick={handleNewConversationButtonClick}
        >
          <PlusIcon size="12px" />
          {m.chat_new_conversation()}
        </Button>
      </div>
    </div>

    <div class="conversation-list" data-testid="conversation-list">
      {#if isLoading}
        <div class="loading-conversations">
          <DelayedContent visible={isLoading} delay={300}>
            <div class="flex flex-row items-center gap-x-2">
              <Spinner size="1em" status={EntityStatus.Running} />
              {m.chat_loading_conversations()}
            </div>
          </DelayedContent>
        </div>
      {:else if isError}
        <div class="error-conversations">
          {m.chat_error_loading_conversations()}
        </div>
      {:else if conversations.length}
        {#each conversations as conversation (conversation.id)}
          <ConversationSidebarEntry
            {conversation}
            active={conversation.id === currentConversationDto?.id}
            {basePath}
            {getTitle}
            onClick={handleConversationItemClick}
            onDeleted={() => handleConversationDeleted(conversation.id)}
          />
        {/each}
      {:else}
        <div class="no-conversations" data-testid="no-conversations">
          {m.chat_no_conversations()}
        </div>
      {/if}
    </div>

    <!-- Footer: memory manager plus a slot for additional actions (e.g., MCP config button) -->
    <div class="conversation-sidebar-footer">
      <MemoryButton variant="button" conversationBasePath={basePath} />
      <slot name="footer" />
    </div>
  {/if}
</div>

<style lang="postcss">
  .conversation-sidebar {
    @apply flex flex-col shrink-0 min-h-0 overflow-hidden;
    @apply bg-surface-base border-r border-border;
    @apply transition-[width] duration-200 ease-in-out;
    width: 280px;
  }

  .conversation-sidebar.collapsed {
    width: 56px;
  }

  .collapsed-actions {
    @apply flex flex-col gap-2 p-3 items-center;
  }

  .collapsed-footer {
    @apply flex flex-col gap-2 p-3 items-center mt-auto;
  }

  .conversation-sidebar-header {
    @apply p-3 border-b border-border;
  }

  .header-row {
    @apply flex gap-2 items-center;
  }

  :global(.new-conversation-btn) {
    flex: 1 !important;
  }

  .conversation-list {
    @apply flex-1 overflow-y-auto p-1 min-h-0;
  }

  .conversation-sidebar-footer {
    @apply shrink-0 p-3 border-t border-border mt-auto;
    @apply flex flex-col gap-2;
  }

  .loading-conversations {
    @apply p-2 flex justify-center items-center;
  }

  .no-conversations {
    @apply py-6 px-4 text-center text-fg-secondary text-xs;
  }

  /* Responsive behavior */
  @media (max-width: 768px) {
    .conversation-sidebar:not(.collapsed) {
      width: 240px;
    }
  }

  @media (max-width: 640px) {
    /* The layout stacks vertically, so the sidebar divides with a bottom
       border instead of a right one. */
    .conversation-sidebar {
      @apply border-r-0 border-b;
    }

    /* Collapsed: a compact horizontal action bar instead of a vertical
       icon rail, which would otherwise push the chat far down the page. */
    .conversation-sidebar.collapsed {
      @apply flex-row items-center;
      width: 100%;
    }

    .collapsed-actions {
      @apply flex-row;
    }

    .collapsed-footer {
      @apply flex-row mt-0 ml-auto;
    }
  }

  /* After the breakpoints so it wins over their sidebar widths and borders. */
  .conversation-sidebar.drawer {
    @apply size-full border-0;
  }
</style>
