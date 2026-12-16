<!--
  Side panel for connector files with `driver: smtp`.
  Shows the connection check, what sends through the connector, and a test send.
-->
<script lang="ts">
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import {
    createRuntimeServiceGetInstance,
    V1ReconcileStatus,
    type V1ListResourcesResponse,
    type V1Notifier,
    type V1Resource,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { AlertCircle, CheckCircle2, Loader2Icon, Mail } from "lucide-svelte";
  import SmtpSendTest from "./SmtpSendTest.svelte";

  let {
    resource,
    connectorName,
  }: { resource: V1Resource | undefined; connectorName: string } = $props();

  const runtimeClient = useRuntimeClient();
  const instanceQuery = createRuntimeServiceGetInstance(runtimeClient, {
    sensitive: true,
  });
  const reportsQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.Report,
    (data) => countEmailing(data, (r) => r.report?.spec?.notifiers),
  );
  const alertsQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.Alert,
    (data) => countEmailing(data, (r) => r.alert?.spec?.notifiers),
  );

  let properties = $derived(
    (resource?.connector?.spec?.properties ?? {}) as Record<string, unknown>,
  );
  let from = $derived(stringProperty(properties.from));
  let fromName = $derived(stringProperty(properties.from_name));
  let host = $derived(stringProperty(properties.host));
  let reconcileError = $derived(resource?.meta?.reconcileError ?? "");
  // The connection is checked when the connector reconciles, so its result is only known once that's done.
  let checking = $derived(
    resource?.meta?.reconcileStatus !== V1ReconcileStatus.RECONCILE_STATUS_IDLE,
  );
  let { data: reportCount } = $derived($reportsQuery);
  let { data: alertCount } = $derived($alertsQuery);
  let isProjectDefault = $derived(
    !!connectorName &&
      $instanceQuery.data?.instance?.emailConnector === connectorName,
  );

  function stringProperty(value: unknown): string {
    return typeof value === "string" ? value : "";
  }

  // Counts the resources that send emails to at least one recipient.
  function countEmailing(
    data: V1ListResourcesResponse,
    notifiers: (r: V1Resource) => V1Notifier[] | undefined,
  ): number {
    return (data.resources ?? []).filter((r) =>
      (notifiers(r) ?? []).some((n) => {
        const recipients = (n.properties as { recipients?: unknown[] })
          ?.recipients;
        return n.connector === "email" && !!recipients?.length;
      }),
    ).length;
  }
</script>

<div class="smtp-inspector">
  <div class="smtp-section">
    <div class="smtp-heading">
      <Mail size="14px" />
      <span>{m.smtp_inspector_title()}</span>
    </div>
    {#if from}
      <div class="smtp-name">
        {fromName ? `${fromName} <${from}>` : from}
      </div>
    {/if}
    {#if host}
      <div class="smtp-hint">{host}</div>
    {/if}
  </div>

  <div class="smtp-section">
    <div class="smtp-label">{m.smtp_inspector_status()}</div>
    {#if checking}
      <div class="smtp-status">
        <Loader2Icon size="14px" class="animate-spin text-fg-secondary" />
        <span>{m.smtp_inspector_status_checking()}</span>
      </div>
    {:else if reconcileError}
      <div class="smtp-status error">
        <AlertCircle size="14px" />
        <span>{m.smtp_inspector_status_error()}</span>
      </div>
      <pre class="smtp-error">{reconcileError}</pre>
    {:else}
      <div class="smtp-status">
        <CheckCircle2 size="14px" class="text-green-600" />
        <span>{m.smtp_inspector_status_ok()}</span>
      </div>
    {/if}
  </div>

  <div class="smtp-section">
    <div class="smtp-label">{m.smtp_inspector_used_by()}</div>
    {#if isProjectDefault}
      <div class="smtp-row">
        <span class="text-fg-primary">
          {m.smtp_inspector_project_default()}
        </span>
        <span class="smtp-hint">{m.smtp_inspector_project_default_hint()}</span>
      </div>
      <div class="smtp-row">
        <span class="text-fg-primary">
          {m.smtp_inspector_reports({ count: String(reportCount ?? 0) })}
        </span>
        <span class="text-fg-primary">
          {m.smtp_inspector_alerts({ count: String(alertCount ?? 0) })}
        </span>
      </div>
    {:else}
      <div class="smtp-hint">
        {m.smtp_inspector_not_default({ name: connectorName })}
      </div>
    {/if}
  </div>

  <div class="smtp-section">
    <div class="smtp-label">{m.smtp_inspector_send_test()}</div>
    <SmtpSendTest connector={connectorName} disabled={!connectorName} />
  </div>
</div>

<style lang="postcss">
  .smtp-inspector {
    @apply flex h-full w-full flex-col gap-y-4 overflow-y-auto p-4;
    @apply border-l bg-surface-background;
  }

  .smtp-section {
    @apply flex flex-col gap-y-1;
  }

  .smtp-heading {
    @apply flex items-center gap-x-1.5 text-xs font-semibold uppercase text-fg-muted;
  }

  .smtp-name {
    @apply break-words text-sm font-medium text-fg-primary;
  }

  .smtp-label {
    @apply text-xs font-semibold text-fg-secondary;
  }

  .smtp-row {
    @apply flex flex-col text-sm;
  }

  .smtp-hint {
    @apply text-xs text-fg-muted;
  }

  .smtp-status {
    @apply flex items-center gap-x-1.5 text-sm text-fg-secondary;
  }

  .smtp-status.error {
    @apply text-red-600;
  }

  .smtp-error {
    @apply whitespace-pre-wrap break-words rounded bg-surface-subtle p-2 text-xs text-red-600;
  }
</style>
