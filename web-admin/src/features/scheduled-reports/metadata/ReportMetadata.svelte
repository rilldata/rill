<script lang="ts">
  import { goto } from "$app/navigation";
  import { isNotFoundError } from "@rilldata/web-common/lib/errors";
  import MetadataList from "@rilldata/web-admin/features/scheduled-reports/metadata/MetadataList.svelte";
  import { extractNotifier } from "@rilldata/web-admin/features/scheduled-reports/metadata/notifiers-utils";
  import IconButton from "@rilldata/web-common/components/button/IconButton.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import ThreeDot from "@rilldata/web-common/components/icons/ThreeDot.svelte";
  import { hasValidMetricsViewTimeRange } from "@rilldata/web-common/features/dashboards/selectors.ts";
  import type { AIResolverProps } from "@rilldata/web-common/features/explore-mappers/map-ai-resolver-props-to-metrics-resolver-query.ts";
  import {
    getDashboardPath,
    getSpecQuery,
  } from "@rilldata/web-common/features/explore-mappers/utils";
  import { useExploreValidSpec } from "@rilldata/web-common/features/explores/selectors";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store.ts";
  import ScheduledReportDialog from "@rilldata/web-common/features/scheduled-reports/ScheduledReportDialog.svelte";
  import {
    isAIReportSpec,
    stripInternalReportParams,
  } from "@rilldata/web-common/features/scheduled-reports/utils";
  import {
    ResourceKind,
    useResource,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import {
    getRuntimeServiceListResourcesQueryKey,
    V1ExportFormat,
    type V1Resource,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { createQuery, useQueryClient } from "@tanstack/svelte-query";
  import { createMutationFromFactory } from "@rilldata/web-common/features/scheduled-reports/FormMetadataProvider.svelte.ts";
  import { reportDeleteMutationFactory } from "@rilldata/web-common/features/scheduled-reports/ReportFormMetadataProvider.ts";
  import ProjectAccessControls from "../../projects/ProjectAccessControls.svelte";
  import {
    useIsReportCreatedByCode,
    useReport,
    useReportDashboardName,
  } from "../selectors";
  import DashboardMetadataValue from "./DashboardMetadataValue.svelte";
  import MetadataLabel from "./MetadataLabel.svelte";
  import MetadataValue from "./MetadataValue.svelte";
  import NotificationTemplateMetadata from "./NotificationTemplateMetadata.svelte";
  import ReportOwnerBlock from "./ReportOwnerBlock.svelte";
  import RunNowButton from "./RunNowButton.svelte";
  import DeliveryFailureBanner from "@rilldata/web-admin/features/notifications/DeliveryFailureBanner.svelte";
  import {
    exportFormatToPrettyString,
    formatNextRunOn,
    formatRefreshSchedule,
  } from "./utils";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import {
    getMappedExploreUrlQueryOptions,
    type MappedExploreUrlSource,
  } from "@rilldata/web-common/features/explore-mappers/url-mappers/get-mapped-url.ts";

  export let organization: string;
  export let project: string;
  export let report: string;

  const runtimeClient = useRuntimeClient();
  // Embed users have no Rill session, so dashboard links must stay within the embed.
  const embedded = EmbedStore.isEmbedded();

  $: reportQuery = useReport(runtimeClient, report);
  $: isReportCreatedByCode = useIsReportCreatedByCode(runtimeClient, report);

  $: reportSpec = $reportQuery.data?.resource?.report?.spec;
  $: reportState = $reportQuery.data?.resource?.report?.state;
  $: latestRun = reportState?.executionHistory?.[0];
  $: isCanvasReport = !!reportSpec?.annotations?.canvas;
  $: isAIReport = !!reportSpec && isAIReportSpec(reportSpec);

  // Get dashboard
  $: dashboardName = useReportDashboardName(runtimeClient, report);
  $: validSpecResp = useExploreValidSpec(
    runtimeClient,
    isCanvasReport ? "" : ($dashboardName.data ?? ""),
  );
  $: exploreSpec = $validSpecResp.data?.explore;
  $: canvasQuery = useResource<V1Resource>(
    runtimeClient,
    isCanvasReport ? ($dashboardName.data ?? "") : "",
    ResourceKind.Canvas,
  );
  $: canvasValidSpec = $canvasQuery.data?.canvas?.state?.validSpec;
  $: dashboardTitle = isCanvasReport
    ? canvasValidSpec?.displayName || $dashboardName.data
    : exploreSpec?.displayName || $dashboardName.data;
  $: dashboardDoesNotExist = isCanvasReport
    ? $canvasQuery.isError && isNotFoundError($canvasQuery.error)
    : $validSpecResp.isError && isNotFoundError($validSpecResp.error);

  $: exploreIsValid = hasValidMetricsViewTimeRange(
    runtimeClient,
    isCanvasReport ? "" : ($dashboardName.data ?? ""),
  );
  $: dashboardIsValid = isCanvasReport ? !!canvasValidSpec : $exploreIsValid;
  $: dashboardIsPending = isCanvasReport
    ? $canvasQuery.isPending
    : $validSpecResp.isPending;

  // Get human-readable frequency
  $: humanReadableFrequency = reportSpec?.refreshSchedule?.cron
    ? formatRefreshSchedule(reportSpec.refreshSchedule.cron)
    : "";

  $: emailNotifier = extractNotifier(reportSpec?.notifiers, "email");
  $: slackNotifier = extractNotifier(reportSpec?.notifiers, "slack");

  $: ({ queryName, queryArgsJson } = getSpecQuery(reportSpec ?? {}));

  // AI reports link to the explore they analyze, with the report's scope (dimensions, measures, time ranges, filter) applied.
  $: exploreUrlSource = (
    isAIReport
      ? {
          type: "ai",
          exploreName: $dashboardName.data ?? "",
          props: (reportSpec?.resolverProperties ?? {}) as AIResolverProps,
        }
      : {
          type: "query",
          request: {
            // Canvas reports link to the canvas instead; an empty query keeps this disabled.
            exploreName: isCanvasReport ? "" : ($dashboardName.data ?? ""),
            queryName: isCanvasReport ? "" : queryName,
            queryArgsJson: isCanvasReport ? "" : queryArgsJson,
          },
          options: {
            exploreProtoState: reportSpec?.annotations?.web_open_state,
            forceOpenPivot: true,
          },
        }
  ) as MappedExploreUrlSource;
  $: exploreUrlQueryOptions = getMappedExploreUrlQueryOptions(
    runtimeClient,
    exploreUrlSource,
    { organization, project, embedded },
  );
  // Until the explore name loads, the url would fall back to the metrics view's name.
  $: exploreUrlQuery = createQuery({
    ...exploreUrlQueryOptions,
    enabled:
      exploreUrlQueryOptions.enabled && $dashboardName.data !== undefined,
  });

  // Canvas reports link to the canvas page with the captured state applied.
  $: canvasUrl = (() => {
    if (!$dashboardName.data) return "";
    const path = embedded
      ? `/-/embed/canvas/${$dashboardName.data}`
      : `/${organization}/${project}/canvas/${$dashboardName.data}`;
    const search = stripInternalReportParams(
      new URLSearchParams(reportSpec?.annotations?.web_open_state ?? ""),
    ).toString();
    return search ? `${path}?${search}` : path;
  })();
  // The link is shown once the url is mapped; if mapping fails it still opens the explore, without the report's state.
  $: exploreUrlFailed = !isCanvasReport && $exploreUrlQuery.isError;
  $: dashboardUrl = isCanvasReport
    ? canvasUrl
    : exploreUrlFailed
      ? getDashboardPath(
          { organization, project, embedded },
          "explore",
          $dashboardName.data ?? "",
        )
      : $exploreUrlQuery.data;

  // Actions
  const queryClient = useQueryClient();
  const deleteReport = createMutationFromFactory(reportDeleteMutationFactory);

  let showEditReportDialog = false;
  function handleEditReport() {
    showEditReportDialog = true;
  }

  async function handleDeleteReport() {
    await $deleteReport.mutateAsync({
      org: organization,
      project,
      name: $reportQuery.data.resource.meta.name.name,
    });
    queryClient.invalidateQueries({
      queryKey: getRuntimeServiceListResourcesQueryKey(
        runtimeClient.instanceId,
      ),
    });
    goto(
      embedded ? "/-/embed/reports" : `/${organization}/${project}/-/reports`,
    );
  }
</script>

{#if reportSpec}
  <div class="flex flex-col gap-y-9 w-full max-w-full 2xl:max-w-[1200px]">
    <div class="flex flex-col gap-y-2">
      <!-- Header row 1 -->
      <div class="uppercase text-xs text-fg-secondary font-semibold">
        <!-- Author -->
        <ProjectAccessControls {organization} {project}>
          <svelte:fragment slot="manage-project">
            <ReportOwnerBlock
              {organization}
              {project}
              ownerId={reportSpec.annotations["admin_owner_user_id"]}
              embedOwnerId={reportSpec.annotations["admin_embed_owner_id"]}
            />
          </svelte:fragment>
        </ProjectAccessControls>
        <!-- Format and limit (not applicable to AI reports, which deliver a conversation instead of an export) -->
        {#if !isAIReport}
          <span>
            {exportFormatToPrettyString(reportSpec.exportFormat)}
          </span>
          <!-- Limit (not applicable to PDF exports) -->
          {#if reportSpec.exportFormat !== V1ExportFormat.EXPORT_FORMAT_PDF}
            <span>
              • {reportSpec.exportLimit === "0"
                ? m.report_no_row_limit()
                : m.report_row_limit({ count: reportSpec.exportLimit })}
            </span>
          {/if}
          {#if reportSpec.exportAttach}
            <span>• {m.report_attached_to_emails()}</span>
          {/if}
        {/if}
      </div>
      <div class="flex gap-x-2 items-center">
        <h1
          class="text-fg-primary text-lg font-bold"
          aria-label={m.report_metadata_name_aria()}
        >
          {reportSpec.displayName}
        </h1>
        <div class="grow"></div>
        <RunNowButton {organization} {project} {report} />
        {#if !$isReportCreatedByCode.data}
          <DropdownMenu.Root>
            <DropdownMenu.Trigger>
              <IconButton ariaLabel={m.report_context_menu_aria()}>
                <ThreeDot size="16px" />
              </IconButton>
            </DropdownMenu.Trigger>
            <DropdownMenu.Content align="start">
              <!-- The dialog only edits an export's query, so saving an AI report from it would drop its analysis -->
              {#if !isAIReport}
                <DropdownMenu.Item
                  onclick={handleEditReport}
                  disabled={!dashboardIsValid}
                >
                  {m.report_edit()}
                </DropdownMenu.Item>
              {/if}
              <DropdownMenu.Item onclick={handleDeleteReport}>
                {m.report_delete()}
              </DropdownMenu.Item>
            </DropdownMenu.Content>
          </DropdownMenu.Root>
        {/if}
      </div>
      {#if latestRun}
        <DeliveryFailureBanner
          kind="report"
          runTime={latestRun.reportTime ?? ""}
          timeZone={reportSpec.refreshSchedule?.timeZone ?? ""}
          deliveries={latestRun.deliveries}
          nextRunOn={reportState?.nextRunOn ?? ""}
        />
      {/if}
    </div>

    <!-- Three columns of metadata -->
    <div class="flex flex-wrap gap-x-16 gap-y-6">
      <!-- Dashboard -->
      <div
        class="flex flex-col gap-y-3"
        aria-label={m.report_metadata_dashboard_name_aria()}
      >
        {#if dashboardTitle}
          <MetadataLabel>{m.report_dashboard()}</MetadataLabel>
          <DashboardMetadataValue
            title={dashboardTitle}
            href={dashboardUrl}
            state={dashboardDoesNotExist
              ? "missing"
              : exploreUrlFailed
                ? "stateLoadFailed"
                : "ok"}
            notExistMessage={m.report_dashboard_not_exist()}
            stateLoadFailedMessage={m.report_dashboard_state_load_failed()}
            openWithoutStateLabel={m.report_dashboard_open_without_filters()}
          />
        {:else}
          <MetadataLabel>{m.report_name_label()}</MetadataLabel>
          <MetadataValue>
            {$reportQuery.data?.resource?.meta?.name?.name}
          </MetadataValue>
        {/if}
      </div>

      <!-- Frequency -->
      <div
        class="flex flex-col gap-y-3"
        aria-label={m.report_metadata_schedule_aria()}
      >
        <MetadataLabel>{m.report_repeats()}</MetadataLabel>
        <MetadataValue>
          {humanReadableFrequency}
        </MetadataValue>
      </div>

      <!-- Next run -->
      <div class="flex flex-col gap-y-3">
        <MetadataLabel>{m.report_next_run()}</MetadataLabel>
        <MetadataValue>
          {formatNextRunOn(
            $reportQuery.data.resource.report.state.nextRunOn,
            reportSpec?.refreshSchedule?.timeZone,
          )}
        </MetadataValue>
      </div>

      <NotificationTemplateMetadata
        kind="report"
        template={reportSpec?.notifyTemplate ?? ""}
      />
    </div>
    <!-- Slack recipients -->
    {#if slackNotifier}
      <MetadataList
        data={[...slackNotifier.channels, ...slackNotifier.users]}
        label={m.report_slack_recipients()}
      />
    {/if}

    <!-- Email recipients -->
    {#if emailNotifier}
      <MetadataList
        data={emailNotifier.recipients}
        label={m.report_email_recipients()}
      />
    {/if}
  </div>
{/if}

{#if reportSpec && dashboardIsValid && !dashboardIsPending && showEditReportDialog}
  <ScheduledReportDialog
    bind:open={showEditReportDialog}
    props={{
      mode: "edit",
      reportSpec,
    }}
  />
{/if}
