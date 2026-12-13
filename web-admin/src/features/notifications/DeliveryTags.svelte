<!--
  One tag per notification channel of a report or alert run: sent, or failed with the error in a tooltip.
-->
<script lang="ts">
  import Tag from "@rilldata/web-common/components/tag/Tag.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import type { V1NotificationDelivery } from "@rilldata/web-common/runtime-client";
  import { deliveryDisplay } from "./deliveries";

  let { deliveries }: { deliveries: V1NotificationDelivery[] } = $props();

  let displays = $derived(
    deliveries.map((d, i) => ({
      key: `${d.channel}-${i}`,
      ...deliveryDisplay(d),
    })),
  );
</script>

{#each displays as display (display.key)}
  {#if display.failed}
    <Tooltip distance={8}>
      <Tag color="red">{display.label}</Tag>
      <TooltipContent slot="tooltip-content" maxWidth="400px">
        {display.tooltip}
      </TooltipContent>
    </Tooltip>
  {:else}
    <Tag color="blue">{display.label}</Tag>
  {/if}
{/each}
