<!--
  Shown on a report or alert page when the emails of its latest run weren't sent:
  which connector failed and why, who didn't get them, and how to send them again.
-->
<script lang="ts">
  import Callout from "@rilldata/web-common/components/callout/Callout.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { V1NotificationDelivery } from "@rilldata/web-common/runtime-client";
  import { formatRunDate } from "../scheduled-reports/tableUtils";
  import { formatNextRunOn } from "../scheduled-reports/metadata/utils";
  import { failedEmailDelivery } from "./deliveries";

  let {
    kind,
    runTime,
    timeZone,
    deliveries,
    nextRunOn = "",
  }: {
    kind: "report" | "alert";
    /** When the latest run was scheduled for. */
    runTime: string;
    timeZone: string;
    /** Deliveries of the latest run. */
    deliveries: V1NotificationDelivery[] | undefined;
    nextRunOn?: string;
  } = $props();

  let failed = $derived(failedEmailDelivery(deliveries));
  let date = $derived(runTime ? formatRunDate(runTime, timeZone) : "");
</script>

{#if failed}
  {@const total = Number(failed.recipientCount ?? 0)}
  {@const missed = total - Number(failed.sentCount ?? 0)}
  <div class="w-full" role="alert">
    <Callout level="error">
      <div class="flex flex-col gap-y-1 text-sm">
        <span class="font-semibold">
          {kind === "report"
            ? m.notifications_failure_title_report({ date })
            : m.notifications_failure_title_alert({ date })}
        </span>
        <span class="break-words">
          {failed.connector
            ? m.notifications_failure_connector({
                connector: failed.connector,
                error: failed.errorMessage ?? "",
              })
            : failed.errorMessage}
        </span>
        {#if total > 0}
          <span>
            {missed === total
              ? m.notifications_failure_recipients_all({ count: total })
              : m.notifications_failure_recipients({ missed, count: total })}
          </span>
        {/if}
        <span>
          {#if kind === "report"}
            {m.notifications_failure_fix_report()}
            {#if nextRunOn}
              {m.notifications_failure_next_run({
                date: formatNextRunOn(nextRunOn, timeZone),
              })}
            {/if}
          {:else}
            {m.notifications_failure_fix_alert()}
          {/if}
        </span>
      </div>
    </Callout>
  </div>
{/if}
