<script lang="ts">
  import AlertHistoryStatusChip from "@rilldata/web-admin/features/alerts/history/AlertHistoryStatusChip.svelte";
  import DeliveryTags from "@rilldata/web-admin/features/notifications/DeliveryTags.svelte";
  import { formatRunDate } from "@rilldata/web-admin/features/scheduled-reports/tableUtils";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import {
    V1AssertionStatus,
    type V1AlertExecution,
    type V1AssertionResult,
    type V1NotificationDelivery,
  } from "@rilldata/web-common/runtime-client/gen/index.schemas";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let alertTime: string;
  export let timeZone: string;
  export let currentExecution: V1AlertExecution | null;
  export let result: V1AssertionResult;
  export let deliveries: V1NotificationDelivery[] = [];

  const { smtpConnectors } = featureFlags;

  // The fail row of an AI alert's check is the AI's verdict: its reason and the conversation behind it.
  $: reason =
    result.status === V1AssertionStatus.ASSERTION_STATUS_FAIL &&
    result.failRow?.ai_session_id
      ? String(result.failRow.reason ?? "")
      : "";
</script>

<div class="flex gap-x-2 items-center px-4 py-[10px]">
  <div class="text-fg-primary text-sm flex-shrink-0">
    {currentExecution ? m.alert_status_checking() : m.alert_status_checked()}
    {formatRunDate(alertTime, timeZone)}
  </div>
  <AlertHistoryStatusChip {currentExecution} {result} />
  {#if $smtpConnectors}
    <DeliveryTags {deliveries} />
  {/if}
  {#if result.status === V1AssertionStatus.ASSERTION_STATUS_ERROR}
    <span class="text-red-600">{result.errorMessage}</span>
  {:else if reason}
    <span class="text-fg-secondary text-sm truncate">{reason}</span>
  {/if}
</div>
