<script lang="ts">
  import Tag from "@rilldata/web-common/components/tag/Tag.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import DeliveryTags from "@rilldata/web-admin/features/notifications/DeliveryTags.svelte";
  import { runErrorBeyondDeliveries } from "@rilldata/web-admin/features/notifications/deliveries";
  import type { V1NotificationDelivery } from "@rilldata/web-common/runtime-client";
  import { formatRunDate } from "../tableUtils";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let reportTime: string;
  export let timeZone: string;
  export let adhoc: boolean;
  export let errorMessage: string;
  export let deliveries: V1NotificationDelivery[] = [];

  // Runs that got to sending say how each channel went, so their error is only shown if it says more, such as whether the run will retry.
  $: runError = deliveries.length
    ? runErrorBeyondDeliveries(errorMessage, deliveries)
    : errorMessage;
</script>

<div class="flex gap-x-2 items-center px-4 py-[10px]">
  <div class="text-fg-primary text-sm">
    {formatRunDate(reportTime, timeZone)}
  </div>
  {#if deliveries.length}
    <DeliveryTags {deliveries} />
  {:else if errorMessage === ""}
    <Tag color="blue">{m.report_status_sent()}</Tag>
  {/if}
  {#if runError}
    <Tooltip distance={8}>
      <Tag color="red">{m.report_status_failed()}</Tag>
      <TooltipContent slot="tooltip-content">
        {runError}
      </TooltipContent>
    </Tooltip>
  {/if}
  {#if adhoc}
    <Tooltip distance={8}>
      <Tag>{m.report_adhoc()}</Tag>
      <TooltipContent slot="tooltip-content">
        {m.report_adhoc_tooltip()}
      </TooltipContent>
    </Tooltip>
  {/if}
</div>
