<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import Export from "@rilldata/web-common/components/icons/Export.svelte";
  import LoadingSpinner from "@rilldata/web-common/components/icons/LoadingSpinner.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import {
    featureFlags,
    reportsEnabled,
  } from "@rilldata/web-common/features/feature-flags";
  import {
    createQueryServiceExportMutation,
    V1ExportFormat,
    type V1Query,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { onMount } from "svelte";
  import type TScheduledReportDialog from "../scheduled-reports/ScheduledReportDialog.svelte";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { extractErrorMessage } from "@rilldata/web-common/lib/errors";
  import { downloadExport } from "./download";

  const runtimeClient = useRuntimeClient();

  export let disabled: boolean = false;
  export let workspace = false;
  export let label: string;
  export let includeScheduledReport = false;
  export let getQuery: (isScheduled: boolean) => V1Query | undefined;
  export let exploreName: string | undefined = undefined;

  // Public URLs authenticate with a magic token that only grants viewing and exporting.
  // Creating a scheduled report from one fails with a 403, so the option is hidden there.
  const onPublicURL = runtimeClient.authContext === "magic";

  let showScheduledReportDialog = false;
  let open = false;
  // The browser shows a fetched download only once the whole file has arrived,
  // so until then the trigger shows a spinner and can't start another export.
  let exporting = false;

  let exportQuery: V1Query | undefined;
  let scheduledReportQuery: V1Query | undefined;

  // Get the query when the dialog is opened.
  // (Note: it might be better to pass pre-computed queries into the `ExportMenu` component.)
  $: if (open) {
    exportQuery = getQuery(false);
    scheduledReportQuery = getQuery(true);
  }

  const exportDash = createQueryServiceExportMutation(runtimeClient);
  const { adminServer, exportHeader } = featureFlags;

  async function handleExport(options: {
    format: V1ExportFormat;
    includeHeader?: boolean;
  }) {
    const { format, includeHeader = false } = options;
    // A model's native download doesn't report back, so there is no progress to show.
    exporting = !workspace;
    // A failure stays up until dismissed, so clear it when the user tries again.
    eventBus.emit("clear-all-notifications");
    try {
      const result = await $exportDash.mutateAsync({
        query: exportQuery as any,
        format: format as any,
        includeHeader,
        // Include metadata for CSV/XLSX exports in Cloud context.
        ...(includeHeader &&
          $adminServer && {
            originDashboard: { name: exploreName, kind: ResourceKind.Explore },
            originUrl: window.location.href,
          }),
      });
      const downloadUrl = `${runtimeClient.host}${result.downloadUrlPath}`;
      if (workspace) {
        // Model exports have no size limit, so let the browser stream them to disk.
        window.open(downloadUrl, "_self");
      } else {
        await downloadExport(downloadUrl);
      }
    } catch (err) {
      eventBus.emit("notification", {
        message: `Export failed: ${extractErrorMessage(err)}`,
        type: "error",
        options: { persisted: true },
      });
    } finally {
      exporting = false;
    }
  }

  // Only import the Scheduled Report dialog if reports are available (Cloud or embed with an admin token).
  // This ensures Rill Developer doesn't try and fail to import the admin-client.
  let ScheduledReportDialog: typeof TScheduledReportDialog;
  onMount(async () => {
    if (includeScheduledReport && $reportsEnabled && !onPublicURL) {
      ({ default: ScheduledReportDialog } = await import(
        "../scheduled-reports/ScheduledReportDialog.svelte"
      ));
    }
  });
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      {#if workspace}
        <Tooltip distance={8} suppress={open}>
          <Button {...props} {label} {disabled} type="secondary" square>
            <Export size="15px" />
          </Button>
          <TooltipContent slot="tooltip-content">Export model</TooltipContent>
        </Tooltip>
      {:else}
        <Button
          {...props}
          {label}
          disabled={disabled || exporting}
          type="toolbar"
        >
          {#if exporting}
            <LoadingSpinner size="15px" />
          {:else}
            <Export size="15px" />
          {/if}
          <span class="export-label">Export</span>
          <CaretDownIcon
            className="transition-transform {open && '-rotate-180'}"
            size="10px"
          />
        </Button>
      {/if}
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="start">
    <DropdownMenu.Item
      onclick={() => handleExport({ format: V1ExportFormat.EXPORT_FORMAT_CSV })}
      disabled={!exportQuery}
    >
      Export as CSV
    </DropdownMenu.Item>
    {#if !workspace && $exportHeader}
      <DropdownMenu.Item
        onclick={() =>
          handleExport({
            format: V1ExportFormat.EXPORT_FORMAT_CSV,
            includeHeader: true,
          })}
        disabled={!exportQuery}
      >
        Export as CSV with metadata
      </DropdownMenu.Item>
    {/if}
    <DropdownMenu.Item
      onclick={() =>
        handleExport({ format: V1ExportFormat.EXPORT_FORMAT_PARQUET })}
      disabled={!exportQuery}
    >
      Export as Parquet
    </DropdownMenu.Item>

    <DropdownMenu.Item
      onclick={() =>
        handleExport({ format: V1ExportFormat.EXPORT_FORMAT_XLSX })}
      disabled={!exportQuery}
    >
      Export as XLSX
    </DropdownMenu.Item>
    {#if !workspace && $exportHeader}
      <DropdownMenu.Item
        onclick={() =>
          handleExport({
            format: V1ExportFormat.EXPORT_FORMAT_XLSX,
            includeHeader: true,
          })}
        disabled={!exportQuery}
      >
        Export as XLSX with metadata
      </DropdownMenu.Item>
    {/if}
    {#if includeScheduledReport && !onPublicURL && $reportsEnabled && exploreName}
      <DropdownMenu.Item
        onclick={() => (showScheduledReportDialog = true)}
        disabled={!scheduledReportQuery}
      >
        Create scheduled report...
      </DropdownMenu.Item>
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>

{#if includeScheduledReport && ScheduledReportDialog && showScheduledReportDialog && scheduledReportQuery && exploreName}
  <svelte:component
    this={ScheduledReportDialog}
    bind:open={showScheduledReportDialog}
    props={{
      mode: "create",
      query: scheduledReportQuery,
      exploreName,
    }}
  />
{/if}
