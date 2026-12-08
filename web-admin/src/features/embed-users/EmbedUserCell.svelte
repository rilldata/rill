<script lang="ts">
  import { Chip } from "@rilldata/web-common/components/chip";
  import Tag from "@rilldata/web-common/components/tag/Tag.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let {
    externalUserId,
    email,
    attributes,
    deleting,
  }: {
    externalUserId: string;
    email: string | undefined;
    attributes: Record<string, unknown> | undefined;
    deleting: boolean;
  } = $props();

  let attributeEntries = $derived(Object.entries(attributes ?? {}));

  function formatAttributeValue(value: unknown): string {
    return typeof value === "string" ? value : JSON.stringify(value);
  }
</script>

<div class="flex items-center gap-x-2 min-w-0">
  <div class="flex flex-col min-w-0">
    <span class="text-sm font-medium text-fg-primary truncate">
      {externalUserId}
    </span>
    {#if email}
      <span class="text-xs text-fg-secondary truncate">{email}</span>
    {/if}
  </div>
  {#if deleting}
    <Tag color="red" text={m.embed_users_deleting()} />
  {/if}
  {#if attributeEntries.length > 0}
    <Tooltip location="right" alignment="start" distance={8}>
      <Chip
        type="dimension"
        label={m.users_attributes_count({ count: attributeEntries.length })}
        compact
        readOnly
      >
        <svelte:fragment slot="body">
          {m.users_attributes_count({ count: attributeEntries.length })}
        </svelte:fragment>
      </Chip>
      <TooltipContent slot="tooltip-content">
        <ul>
          {#each attributeEntries as [key, value] (key)}
            <li class="text-xs py-0.5">{key}: {formatAttributeValue(value)}</li>
          {/each}
        </ul>
      </TooltipContent>
    </Tooltip>
  {/if}
</div>
