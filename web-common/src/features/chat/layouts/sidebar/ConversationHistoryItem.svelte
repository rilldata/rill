<script lang="ts">
  import type { Conversation } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import * as DropdownMenu from "../../../../components/dropdown-menu";
  import { getRelativeTime } from "../../../../lib/time/relative-time";
  import { formatConversationTitle } from "../../core/context/conversation-title";
  import type { InlineContextMetadata } from "../../core/context/metadata";

  export let conversation: Conversation;
  export let contextMetadata: InlineContextMetadata;
  export let isCurrentChat: boolean = false;
  export let showRelativeTime: boolean = false;
  export let onSelect: (conversation: Conversation) => void;

  $: relativeTime = showRelativeTime
    ? getRelativeTime(
        (conversation.updatedOn ?? conversation.createdOn)?.toDate() ?? "",
      )
    : "";

  function handleClick() {
    onSelect(conversation);
  }
</script>

<DropdownMenu.Item
  class="flex items-center gap-2 p-1 cursor-pointer"
  onclick={handleClick}
>
  <div class="min-w-0">
    <div class="text-xs text-fg-primary truncate">
      {formatConversationTitle(conversation.title ?? "", contextMetadata) ||
        "New Conversation"}
    </div>
  </div>
  <div class="flex items-center gap-2 flex-shrink-0">
    {#if relativeTime && !isCurrentChat}
      <span class="text-xs text-fg-secondary">{relativeTime}</span>
    {/if}
    {#if isCurrentChat}
      <span class="text-xs text-fg-secondary">Current chat</span>
    {/if}
  </div>
</DropdownMenu.Item>
