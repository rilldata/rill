<script lang="ts">
  import { Chip } from "@rilldata/web-common/components/chip";
  import * as Popover from "@rilldata/web-common/components/popover";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let { attributes }: { attributes: Record<string, unknown> | undefined } =
    $props();

  let open = $state(false);
  let attributeEntries = $derived(Object.entries(attributes ?? {}));

  function formatAttributeValue(value: unknown): string {
    return typeof value === "string" ? value : JSON.stringify(value);
  }
</script>

{#if attributeEntries.length > 0}
  <Popover.Root bind:open>
    <Popover.Trigger>
      {#snippet child({ props })}
        <Chip
          type="dimension"
          label={m.users_attributes_count({ count: attributeEntries.length })}
          compact
          active={open}
          triggerProps={props}
        >
          <svelte:fragment slot="body">
            {m.users_attributes_count({ count: attributeEntries.length })}
          </svelte:fragment>
        </Chip>
      {/snippet}
    </Popover.Trigger>
    <Popover.Content
      align="start"
      padding="2"
      class="w-fit max-w-sm max-h-[var(--bits-floating-available-height)]"
    >
      <ul>
        {#each attributeEntries as [key, value] (key)}
          <li class="text-xs py-0.5 break-all">
            {key}: {formatAttributeValue(value)}
          </li>
        {/each}
      </ul>
    </Popover.Content>
  </Popover.Root>
{/if}
