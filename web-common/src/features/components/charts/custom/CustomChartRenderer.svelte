<script lang="ts">
  import type { PartialMessage, Struct } from "@bufbuild/protobuf";
  import FieldSwitcher from "@rilldata/web-common/components/forms/FieldSwitcher.svelte";
  import PreviewTable from "@rilldata/web-common/components/preview-table/PreviewTable.svelte";
  import { scaleVegaText } from "@rilldata/web-common/components/vega/text-scale";
  import { getRillTheme } from "@rilldata/web-common/components/vega/vega-config";
  import VegaLiteRenderer from "@rilldata/web-common/components/vega/VegaLiteRenderer.svelte";
  import type { VirtualizedTableColumns } from "@rilldata/web-common/components/virtualized-table/types";
  import ComponentError from "@rilldata/web-common/features/components/ComponentError.svelte";
  import ReconcilingSpinner from "@rilldata/web-common/features/entity-management/ReconcilingSpinner.svelte";
  import { getThemeChartFont } from "@rilldata/web-common/features/themes/theme-font";
  import {
    createRuntimeServiceQueryResolver,
    type V1Expression,
    type V1ThemeChartStyle,
    type V1TimeRange,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import type { View, VisualizationSpec } from "svelte-vega";
  import { derived, get } from "svelte/store";
  import { metricsSQLFilterProperties } from "./expression-utils";
  import type { CustomChartExportResult } from "@rilldata/web-common/features/exports/xlsx/payload";

  export let spec: string | undefined = undefined;
  export let metricsSQL: string[] = [];
  export let renderer: "canvas" | "svg" = "svg";
  export let whereFilter: V1Expression | undefined = undefined;
  export let timeRange: V1TimeRange | undefined = undefined;
  export let showDataTable = false;
  export let name: string = "Custom Chart";
  export let themeMode: "light" | "dark" = "light";
  /** The project theme's variables for the current mode; unset resolves colors from CSS variables. */
  export let theme: Record<string, string> | undefined = undefined;
  /** The project theme's chart style for the current mode: text, gridline, mark and legend styling. */
  export let chartTheme: V1ThemeChartStyle | undefined = undefined;
  // Multiplier for every font size in the chart, the spec's own included.
  export let textScale = 1;
  export let onMetaChange:
    | ((meta: Record<string, unknown> | undefined) => void)
    | undefined = undefined;
  // Reports the rows and schema of every query once they have all loaded
  // (undefined until then), for the canvas workbook export.
  export let onResults:
    | ((results: CustomChartExportResult[] | undefined) => void)
    | undefined = undefined;

  const chartFont = getThemeChartFont();

  const viewOptions = ["Chart", "Data"];

  let viewVL: View;
  let parsedSpec: VisualizationSpec | null = null;
  let error: string | null = null;
  let tableColumns: VirtualizedTableColumns[];
  let selectedView = 0; // 0 = Chart, 1 = Data
  let selectedTable = 0; // For switching between tables if multiple queries

  const runtimeClient = useRuntimeClient();

  // Create a unique key that includes whereFilter and timeRange to ensure queries are invalidated when they change
  $: filterKey = JSON.stringify({ whereFilter, timeRange });

  // Only enable queries when the time range has resolved. When no timeRange is
  // provided at all (e.g. standalone component preview, outside a canvas), queries
  // run unfiltered instead of waiting for one.
  $: hasValidTimeRange =
    timeRange === undefined || (!!timeRange?.start && !!timeRange?.end);

  // Create queries that are reactive to whereFilter changes
  $: dataQueries = metricsSQL.map((sql, index) =>
    createRuntimeServiceQueryResolver(
      runtimeClient,
      {
        resolver: "metrics_sql",
        resolverProperties: {
          sql,
          ...metricsSQLFilterProperties(whereFilter, timeRange),
        } as unknown as PartialMessage<Struct>,
      },
      {
        query: {
          enabled: !!sql && hasValidTimeRange,
          queryKey: [
            `metrics_sql`,
            runtimeClient.instanceId,
            name,
            index,
            sql,
            filterKey,
          ],
        },
      },
    ),
  );

  $: combinedResults = derived(dataQueries, ($dataQueries) =>
    $dataQueries.map((query) => ({
      data: query.data?.data,
      tableSchema: query.data?.schema?.fields?.map((field) => ({
        name: field.name,
        type: field.type?.code,
      })) as VirtualizedTableColumns[],
      isSuccess: query.isSuccess,
      isLoading: query.isLoading,
      error: query.error,
    })),
  );

  $: if (onMetaChange && $combinedResults[0]?.isSuccess) {
    const firstMeta = get(dataQueries[0])?.data?.meta;
    if (firstMeta) {
      onMetaChange(firstMeta as Record<string, unknown>);
    }
  }

  $: vegaData = $combinedResults.reduce<Record<string, unknown>>(
    (acc, result, idx) => {
      acc[`query${idx + 1}`] = result.data;
      return acc;
    },
    {},
  );

  $: try {
    if (typeof spec === "string" && spec !== "") {
      parsedSpec = JSON.parse(spec) as VisualizationSpec;
      error = null;
    } else {
      parsedSpec = null;
      error = null;
    }
  } catch (e: unknown) {
    error = JSON.stringify(e);
  }

  $: queryError = $combinedResults.find((r) => r.error)?.error;

  $: onResults?.(
    $combinedResults.length && $combinedResults.every((r) => r.isSuccess)
      ? $combinedResults.map((r) => ({
          data: r.data as Record<string, unknown>[] | undefined,
          schema: r.tableSchema,
        }))
      : undefined,
  );

  $: isLoading = $combinedResults.some((r) => r.isLoading);

  // Table data for the selected query
  $: rows = $combinedResults[selectedTable]?.data;
  $: tableColumns = $combinedResults[selectedTable]?.tableSchema;
</script>

<div class="flex flex-col gap-2 h-full">
  {#if showDataTable && !error && !queryError && spec}
    <div class="flex flex-row items-center gap-2 p-1">
      <FieldSwitcher
        fields={viewOptions}
        selected={selectedView}
        onClick={(i) => (selectedView = i)}
        small={true}
      />
      {#if metricsSQL.length > 1 && selectedView === 1}
        <FieldSwitcher
          fields={metricsSQL.map((_, i) => `Query ${i + 1}`)}
          selected={selectedTable}
          onClick={(i) => (selectedTable = i)}
          small={true}
        />
      {/if}
    </div>
  {/if}
  <div class="size-full flex flex-col overflow-hidden">
    {#if selectedView === 0}
      <div class="size-full">
        {#if !spec}
          <ComponentError error="No spec provided" />
        {:else if error}
          <ComponentError {error} />
        {:else if queryError}
          <ComponentError error={queryError.message || "Error loading data"} />
        {:else if isLoading || !rows}
          <ReconcilingSpinner />
        {:else if rows && parsedSpec}
          <VegaLiteRenderer
            {renderer}
            spec={scaleVegaText(parsedSpec, textScale)}
            canvasDashboard
            {themeMode}
            config={getRillTheme(themeMode === "dark", theme, {
              chart: chartTheme,
              fontFamily: $chartFont,
              textScale,
            })}
            data={vegaData}
            bind:viewVL
          />
        {/if}
      </div>
    {:else}
      <div class="flex-1 min-h-0 min-w-0">
        {#if $combinedResults[selectedTable]?.isSuccess && rows}
          <PreviewTable
            {rows}
            columnNames={tableColumns}
            rowHeight={32}
            {name}
          />
        {:else if $combinedResults[selectedTable]?.isLoading}
          <ReconcilingSpinner />
        {:else if $combinedResults[selectedTable]?.error}
          <ComponentError
            error={$combinedResults[selectedTable].error?.message ||
              "Error loading data"}
          />
        {/if}
      </div>
    {/if}
  </div>
</div>
