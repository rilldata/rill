<!--
  Preview of the emails a notification template produces, next to its YAML.
  It renders the template's last valid version through the runtime, so it follows each save once the file is reconciled.
-->
<script lang="ts">
  import { keepPreviousData } from "@tanstack/svelte-query";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import {
    Tabs,
    UnderlineTabsList,
    UnderlineTabsTrigger,
  } from "@rilldata/web-common/components/tabs";
  import * as Tooltip from "@rilldata/web-common/components/tooltip-v2";
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { extractErrorMessage } from "@rilldata/web-common/lib/errors";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { V1Resource } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import {
    createRuntimeServiceRenderNotificationTemplate,
    createRuntimeServiceSendTestNotificationMutation,
    getRuntimeServiceRenderNotificationTemplateQueryKey,
  } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import { AlertTriangle } from "lucide-svelte";
  import {
    activePreviewTab,
    previewSample,
    previewTabs,
    type PreviewTab,
  } from "./preview-state";

  let {
    templateName,
    resource,
  }: { templateName: string; resource: V1Resource | undefined } = $props();

  const runtimeClient = useRuntimeClient();
  const { adminServer } = featureFlags;

  const reportsQuery = useFilteredResources(runtimeClient, ResourceKind.Report);
  const alertsQuery = useFilteredResources(runtimeClient, ResourceKind.Alert);
  const exploresQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.Explore,
  );
  const canvasesQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.Canvas,
  );

  const tabLabels: Record<PreviewTab, () => string> = {
    report: m.notification_template_preview_tab_report,
    alert: m.notification_template_preview_tab_alert,
    recovered: m.notification_template_preview_tab_recovered,
    error: m.notification_template_preview_tab_error,
  };

  let selectedTab = $state<PreviewTab>("report");
  // Name of the report or alert the preview takes its values from; empty for sample values.
  let sampleName = $state("");

  let validSpec = $derived(resource?.notificationTemplate?.state?.validSpec);
  let tabs = $derived(
    previewTabs(validSpec ?? resource?.notificationTemplate?.spec),
  );
  let tab = $derived(activePreviewTab(tabs, selectedTab) ?? "report");

  let reports = $derived($reportsQuery.data ?? []);
  let alerts = $derived($alertsQuery.data ?? []);
  let dashboards = $derived([
    ...($exploresQuery.data ?? []),
    ...($canvasesQuery.data ?? []),
  ]);
  let sampleOptions = $derived([
    { value: "", label: m.notification_template_preview_sample_values() },
    ...(tab === "report" ? reports : alerts).map((r) => ({
      value: r.meta?.name?.name ?? "",
      label:
        (tab === "report"
          ? r.report?.spec?.displayName
          : r.alert?.spec?.displayName) ||
        r.meta?.name?.name ||
        "",
      description: r.meta?.filePaths?.[0],
    })),
  ]);
  let sampleResource = $derived(
    (tab === "report" ? reports : alerts).find(
      (r) => r.meta?.name?.name === sampleName,
    ),
  );
  let sample = $derived(previewSample(tab, sampleResource, dashboards));

  // The key includes the template's state version, so the preview renders again after each reconcile.
  let request = $derived({ template: templateName, sample });
  let renderQuery = $derived(
    createRuntimeServiceRenderNotificationTemplate(runtimeClient, request, {
      query: {
        queryKey: [
          ...getRuntimeServiceRenderNotificationTemplateQueryKey(
            runtimeClient.instanceId,
            request,
          ),
          resource?.meta?.stateVersion,
        ],
        enabled: !!validSpec,
        placeholderData: keepPreviousData,
      },
    }),
  );
  let rendered = $derived($renderQuery.data);
  let renderError = $derived($renderQuery.error);

  const sendTest =
    createRuntimeServiceSendTestNotificationMutation(runtimeClient);

  async function onSendTest() {
    try {
      const res = await $sendTest.mutateAsync({
        template: templateName,
        sample,
      });
      eventBus.emit("notification", {
        message: m.notification_template_preview_test_sent({
          email: res.toEmail,
        }),
      });
    } catch (err) {
      eventBus.emit("notification", {
        type: "error",
        message: m.notification_template_preview_test_failed({
          error: extractErrorMessage(err),
        }),
      });
    }
  }
</script>

<div class="flex flex-col size-full gap-y-2 overflow-hidden">
  <div class="flex items-center gap-x-2">
    <Tabs
      value={tab}
      onValueChange={(v) => (selectedTab = v as PreviewTab)}
      class="flex-1 min-w-0"
    >
      <UnderlineTabsList>
        {#each tabs as t (t)}
          <UnderlineTabsTrigger value={t}>{tabLabels[t]()}</UnderlineTabsTrigger
          >
        {/each}
      </UnderlineTabsList>
    </Tabs>
    {#if $adminServer}
      <Button
        type="secondary"
        onClick={onSendTest}
        loading={$sendTest.isPending}
        disabled={!validSpec}
      >
        {m.notification_template_preview_send_test()}
      </Button>
    {:else}
      <Tooltip.Root>
        <Tooltip.Trigger>
          {#snippet child({ props })}
            <!-- A disabled button gets no pointer events, so the span shows the tooltip. -->
            <span {...props}>
              <Button type="secondary" disabled>
                {m.notification_template_preview_send_test()}
              </Button>
            </span>
          {/snippet}
        </Tooltip.Trigger>
        <Tooltip.Content>
          {m.notification_template_preview_send_test_cloud_only()}
        </Tooltip.Content>
      </Tooltip.Root>
    {/if}
  </div>

  <Select
    id="notification-template-sample"
    label={m.notification_template_preview_sample()}
    value={sampleName}
    options={sampleOptions}
    size="md"
    full
    onChange={(v) => (sampleName = v)}
  />

  {#if !validSpec}
    <div class="preview-message">
      {m.notification_template_preview_no_valid_version()}
    </div>
  {:else if renderError}
    <div class="preview-message text-red-600">
      {extractErrorMessage(renderError)}
    </div>
  {:else if rendered}
    <dl class="envelope">
      <dt>{m.notification_template_preview_from()}</dt>
      <dd>
        {rendered.fromName || m.notification_template_preview_default_sender()}
        {#if rendered.replyTo}
          <span class="text-fg-secondary">
            {m.notification_template_preview_reply_to({
              email: rendered.replyTo,
            })}
          </span>
        {/if}
      </dd>
      <dt>{m.notification_template_preview_subject()}</dt>
      <dd class="font-medium" data-testid="notification-template-subject">
        {rendered.subject}
      </dd>
    </dl>
    {#if rendered.warnings.length > 0}
      <ul
        class="warnings"
        aria-label={m.notification_template_preview_warnings()}
      >
        {#each rendered.warnings as warning (warning)}
          <li>
            <AlertTriangle size="14px" class="flex-none mt-0.5" />
            <span>{warning}</span>
          </li>
        {/each}
      </ul>
    {/if}
    <!-- The email's HTML comes from the runtime; the sandbox keeps it from running scripts or navigating the editor. -->
    <iframe
      class="email"
      title={m.notification_template_preview_email_title()}
      sandbox="allow-popups allow-popups-to-escape-sandbox"
      srcdoc={rendered.html}
    ></iframe>
  {:else}
    <div class="preview-message">{m.common_loading()}</div>
  {/if}
</div>

<style lang="postcss">
  .preview-message {
    @apply text-sm text-fg-secondary p-4;
  }

  .envelope {
    @apply grid gap-x-3 gap-y-1 text-sm;
    grid-template-columns: max-content 1fr;
  }

  .envelope dt {
    @apply text-fg-secondary;
  }

  .warnings {
    @apply flex flex-col gap-y-1 text-xs text-yellow-800 bg-yellow-50 border border-yellow-200 rounded-sm p-2;
  }

  .warnings li {
    @apply flex gap-x-1.5;
  }

  .email {
    @apply w-full flex-1 min-h-0 border rounded-sm bg-white;
  }
</style>
