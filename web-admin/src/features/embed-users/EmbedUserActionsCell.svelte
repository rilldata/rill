<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import ThreeDot from "@rilldata/web-common/components/icons/ThreeDot.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let {
    externalUserId,
    deleting,
    onDelete,
    onRetryDelete,
  }: {
    externalUserId: string;
    deleting: boolean;
    onDelete: () => void;
    onRetryDelete: () => void;
  } = $props();

  let open = $state(false);
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger
    class="flex-none size-6 grid place-items-center rounded text-fg-muted hover:text-fg-secondary hover:bg-surface-background {open
      ? 'bg-surface-active'
      : ''}"
    aria-label={m.embed_users_open_actions({ user: externalUserId })}
  >
    <ThreeDot size="16px" />
  </DropdownMenu.Trigger>
  <DropdownMenu.Content align="end">
    <!-- A deletion can get stuck if its job fails to enqueue or runs out of retries, so offer to re-enqueue it. -->
    {#if deleting}
      <DropdownMenu.Item
        class="font-normal flex items-center"
        onclick={onRetryDelete}
      >
        {m.embed_users_retry_delete()}
      </DropdownMenu.Item>
    {:else}
      <DropdownMenu.Item
        class="font-normal flex items-center"
        type="destructive"
        onclick={onDelete}
      >
        {m.common_delete()}
      </DropdownMenu.Item>
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>
