<script lang="ts">
  import { Chip } from "@rilldata/web-common/components/chip";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let { attributes }: { attributes: Record<string, unknown> | undefined } =
    $props();

  let attributeEntries = $derived(Object.entries(attributes ?? {}));

  function formatAttributeValue(value: unknown): string {
    return typeof value === "string" ? value : JSON.stringify(value);
  }
</script>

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
