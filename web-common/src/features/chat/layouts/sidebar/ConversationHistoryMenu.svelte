<script lang="ts">
  import type { Conversation } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { HistoryIcon } from "lucide-svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import IconButton from "../../../../components/button/IconButton.svelte";
  import * as DropdownMenu from "../../../../components/dropdown-menu";
  import type { InlineContextMetadata } from "../../core/context/metadata";
  import ConversationHistoryItem from "./ConversationHistoryItem.svelte";
  import {
    GROUP_ORDER,
    getGroupLabel,
    groupConversationsByDate,
  } from "./conversation-grouping";

  export let conversations: Conversation[] = [];
  export let currentConversationId: string | undefined = undefined;
  export let contextMetadata: InlineContextMetadata;
  export let onSelect: (conversation: Conversation) => void;

  let currentConversationIdSnapshot: string | undefined = currentConversationId;
  let isOpen = false;

  $: groupedConversations = groupConversationsByDate(conversations);

  function handleOpenChange(open: boolean) {
    isOpen = open;
    if (open) {
      // Using this snapshot prevents the "Current chat" label from jumping during selection
      currentConversationIdSnapshot = currentConversationId;
    }
  }
</script>

<DropdownMenu.Root onOpenChange={handleOpenChange}>
  <DropdownMenu.Trigger>
    <IconButton
      ariaLabel={m.chat_conversation_history()}
      bgGray
      active={isOpen}
      disableTooltip={isOpen}
    >
      <HistoryIcon size="16px" class="text-fg-muted" />
      <svelte:fragment slot="tooltip-content"
        >{m.chat_conversation_history()}</svelte:fragment
      >
    </IconButton>
  </DropdownMenu.Trigger>

  <DropdownMenu.Content
    class="max-h-80 max-w-[calc(100vw-2rem)] overflow-y-auto flex flex-col gap-y-1"
    align="end"
  >
    {#if conversations.length === 0}
      <div class="px-3 py-4 text-center text-fg-secondary text-sm">
        {m.chat_no_conversations()}
      </div>
    {:else}
      {#each GROUP_ORDER as groupKey}
        {#if groupedConversations[groupKey] && groupedConversations[groupKey].length > 0}
          <DropdownMenu.Group>
            <DropdownMenu.Label class="px-1 text-xs text-fg-secondary">
              {getGroupLabel(groupKey)}
            </DropdownMenu.Label>
            {#each groupedConversations[groupKey] as conv}
              <ConversationHistoryItem
                conversation={conv}
                {contextMetadata}
                isCurrentChat={conv.id === currentConversationIdSnapshot}
                showRelativeTime={groupKey === "Today"}
                {onSelect}
              />
            {/each}
          </DropdownMenu.Group>
        {/if}
      {/each}
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>
