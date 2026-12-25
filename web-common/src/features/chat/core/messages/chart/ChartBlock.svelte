<!--
  Renders a chart block with a collapsible tool call header.
  Shows the chart visualization with expandable request/response details.
-->
<script lang="ts">
  import type { Tool } from "@rilldata/web-common/proto/gen/rill/ai/v1/ai_pb";
  import { page } from "$app/stores";
  import { ChartContainer } from "@rilldata/web-common/features/components/charts";
  import {
    ResourceKind,
    useResource,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { mapResolverExpressionToV1Expression } from "@rilldata/web-common/features/explore-mappers/map-resolver-expression-to-v1-expression";
  import { Theme } from "@rilldata/web-common/features/themes/theme";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import { createRuntimeServiceGetInstance } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { readable } from "svelte/store";
  import ToolCall from "../tools/ToolCall.svelte";
  import type { ChartBlock } from "./chart-block";

  export let block: ChartBlock;
  export let tools: Tool[] | undefined = undefined;

  const runtimeClient = useRuntimeClient();

  // Page params for chart
  $: organization = $page.params.organization;
  $: project = $page.params.project;

  // Cast chartSpec to any for property access (type comes from parsed JSON)
  $: chartSpec = block.chartSpec as any;

  $: spec = readable(chartSpec);

  // Extract time range from the chart spec or use defaults
  $: timeRange = chartSpec.time_range
    ? {
        start: chartSpec.time_range.start,
        end: chartSpec.time_range.end,
        timeZone: chartSpec.time_range.time_zone || "UTC",
      }
    : {
        start: new Date(Date.now() - 7 * 24 * 60 * 60 * 1000).toISOString(),
        end: new Date().toISOString(),
        timeZone: "UTC",
      };

  $: comparisonTimeRange = chartSpec.comparison_time_range
    ? {
        start: chartSpec.comparison_time_range.start,
        end: chartSpec.comparison_time_range.end,
        timeZone:
          chartSpec.comparison_time_range.time_zone || timeRange.timeZone,
      }
    : undefined;

  $: hasComparison = !!comparisonTimeRange?.start && !!comparisonTimeRange?.end;

  $: timeAndFilterStore = readable({
    timeRange: timeRange,
    comparisonTimeRange: comparisonTimeRange,
    showTimeComparison: hasComparison,
    where: mapResolverExpressionToV1Expression(chartSpec.where) || {
      cond: {
        op: "OPERATION_AND",
        exprs: [],
      },
    },
    timeGrain: chartSpec.time_grain || "TIME_GRAIN_DAY",
    timeRangeState: undefined,
    comparisonTimeRangeState: undefined,
    hasTimeSeries: true,
  });

  $: defaultThemeQuery = createRuntimeServiceGetInstance(
    runtimeClient,
    {},
    {
      query: {
        select: (data) => data?.instance?.theme,
      },
    },
    queryClient,
  );

  $: themeName = $defaultThemeQuery?.data;

  $: themeQuery = useResource(
    runtimeClient,
    themeName!,
    ResourceKind.Theme,
    {
      enabled: !!themeName,
      select: (data) => {
        if (data.resource?.theme?.spec) {
          return new Theme(data.resource?.theme?.spec, runtimeClient);
        } else {
          return undefined;
        }
      },
    },
    queryClient,
  );
  // Opt-in Headless VBI candidate (undefined for all standard Vega-Lite chart blocks).
  // Both Zod validation (`validateVbiChartDSL`), the live Rill MetricsView connector, and
  // the VBI workbench are lazily imported so zero VBI code is loaded into core chat bundles
  // unless explicitly opted into.
  $: vbiCandidate = block.vbiCandidate;
  $: vbiRenderPromise = vbiCandidate
    ? Promise.all([
        import("@rilldata/web-common/features/components/charts/vbi/dsl"),
        import(
          "@rilldata/web-common/features/components/charts/vbi/rill-connector"
        ),
        import(
          "@rilldata/web-common/features/components/charts/vbi/VbiChartWorkbench.svelte"
        ),
      ]).then(([dslMod, rillConnectorMod, workbenchMod]) => {
        const validation = dslMod.validateVbiChartDSL(vbiCandidate.rawSpec);
        if (!validation.ok) return null;
        const hasRows =
          Array.isArray(vbiCandidate.rows) && vbiCandidate.rows.length > 0;
        const connector =
          !hasRows && vbiCandidate.metricsView
            ? rillConnectorMod.createRillMetricsViewVbiConnector({
                client: runtimeClient,
                metricsView: vbiCandidate.metricsView,
                timeRange,
                comparisonTimeRange,
                baseWhere: $timeAndFilterStore.where,
                schema: vbiCandidate.schema,
              })
            : undefined;
        return {
          VbiChartWorkbench: workbenchMod.default,
          dsl: validation.dsl,
          connector,
        };
      })
    : null;
</script>

<div class="chart-block">
  <ToolCall
    message={block.message}
    resultMessage={block.resultMessage}
    {tools}
    variant="block"
  />

  {#if vbiCandidate && vbiRenderPromise}
    {#await vbiRenderPromise}
      <div
        class="chart-container flex items-center justify-center text-xs text-fg-muted"
      >
        Loading visualization…
      </div>
    {:then resolved}
      {#if resolved}
        <div class="vbi-chart-container">
          <resolved.VbiChartWorkbench
            rows={vbiCandidate.rows}
            connector={resolved.connector}
            schema={vbiCandidate.schema}
            initialDsl={resolved.dsl}
            tableName={vbiCandidate.tableName ??
              vbiCandidate.metricsView ??
              "metrics_view"}
            themeMode="light"
            height="360px"
          />
        </div>
      {:else}
        <div class="chart-container">
          <ChartContainer
            chartType={block.chartType}
            {spec}
            {timeAndFilterStore}
            {project}
            theme={$themeQuery?.data}
            showExploreLink
            {organization}
            themeMode="light"
          />
        </div>
      {/if}
    {:catch}
      <div class="chart-container">
        <ChartContainer
          chartType={block.chartType}
          {spec}
          {timeAndFilterStore}
          {project}
          theme={$themeQuery?.data}
          showExploreLink
          {organization}
          themeMode="light"
        />
      </div>
    {/await}
  {:else}
    <div class="chart-container">
      <ChartContainer
        chartType={block.chartType}
        {spec}
        {timeAndFilterStore}
        {project}
        theme={$themeQuery?.data}
        showExploreLink
        {organization}
        themeMode="light"
      />
    </div>
  {/if}
</div>

<style lang="postcss">
  .chart-block {
    @apply w-full max-w-full self-start;
  }

  .chart-container {
    @apply border rounded-md border-gray-200 px-1 py-2;
    @apply w-full h-[400px];
    background: var(--surface-subtle);
  }

  .vbi-chart-container {
    @apply w-full;
  }
</style>
