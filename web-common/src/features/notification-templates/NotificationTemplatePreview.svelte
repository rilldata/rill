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
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { V1Resource } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import {
    createRuntimeServiceRenderNotificationTemplate,
    getRuntimeServiceRenderNotificationTemplateQueryKey,
  } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import {
    activePreviewTab,
    makePreviewSample,
    previewTabs,
    type PreviewTab,
  } from "./preview-state";
  import RenderedEmail from "./RenderedEmail.svelte";
  import SendTestButton from "./SendTestButton.svelte";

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
  // Select shows no label for an empty value, so sample values have their own option value.
  const SAMPLE_VALUES = "__sample_values__";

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
    {
      value: SAMPLE_VALUES,
      label: m.notification_template_preview_sample_values(),
    },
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
  let sample = $derived(makePreviewSample(tab, sampleResource, dashboards));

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
      <SendTestButton
        template={templateName}
        {sample}
        label={m.notification_template_preview_send_test()}
        version={resource?.meta?.stateVersion}
        disabled={!validSpec}
      />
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
    value={sampleName || SAMPLE_VALUES}
    options={sampleOptions}
    size="md"
    full
    onChange={(v) => (sampleName = v === SAMPLE_VALUES ? "" : v)}
  />

  {#if !validSpec}
    <div class="preview-message">
      {m.notification_template_preview_no_valid_version()}
    </div>
  {:else}
    <RenderedEmail rendered={$renderQuery.data} error={$renderQuery.error} />
  {/if}
</div>

<style lang="postcss">
  .preview-message {
    @apply text-sm text-fg-secondary p-4;
  }
</style>
