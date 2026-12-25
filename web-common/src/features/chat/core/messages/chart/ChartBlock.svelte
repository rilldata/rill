<!--
  Renders a chart block with a collapsible tool call header.
  Shows the chart visualization with expandable request/response details
  and an optional on-demand Explore / Pivot view backed by live metrics queries.
-->
<script lang="ts">
  import { page } from "$app/stores";
  import { ChartContainer } from "@rilldata/web-common/features/components/charts";
  import type {
    VbiColumnSchema,
    VbiRow,
    VbiSchemaInput,
  } from "@rilldata/web-common/features/components/charts/vbi/types";
  import {
    ResourceKind,
    useResource,
  } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { mapResolverExpressionToV1Expression } from "@rilldata/web-common/features/explore-mappers/map-resolver-expression-to-v1-expression";
  import { Theme } from "@rilldata/web-common/features/themes/theme";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import type { Tool } from "@rilldata/web-common/proto/gen/rill/ai/v1/ai_pb";
  import { createRuntimeServiceGetInstance } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import type { VBIChartDSLInput, VBIConnector } from "@visactor/vbi";
  import { ArrowLeft, SlidersHorizontal } from "lucide-svelte";
  import { untrack } from "svelte";
  import { get, readable } from "svelte/store";
  import ToolCall from "../tools/ToolCall.svelte";
  import { detectChartExploreTarget, type ChartBlock } from "./chart-block";

  type VbiWorkbenchComponent =
    typeof import("@rilldata/web-common/features/components/charts/vbi/VbiChartWorkbench.svelte").default;

  interface Props {
    block: ChartBlock;
    tools?: Tool[] | undefined;
  }

  let { block, tools = undefined }: Props = $props();

  const runtimeClient = useRuntimeClient();

  // Page params for chart
  let organization = $derived($page.params.organization);
  let project = $derived($page.params.project);

  // Cast chartSpec to any for property access (type comes from parsed JSON)
  let chartSpec = $derived((block.chartSpec ?? {}) as any);

  let spec = $derived(readable(chartSpec));

  // Extract time range from the chart spec or use defaults
  let timeRange = $derived(
    chartSpec.time_range
      ? {
          start: chartSpec.time_range.start,
          end: chartSpec.time_range.end,
          timeZone: chartSpec.time_range.time_zone || "UTC",
        }
      : {
          start: new Date(Date.now() - 7 * 24 * 60 * 60 * 1000).toISOString(),
          end: new Date().toISOString(),
          timeZone: "UTC",
        },
  );

  let comparisonTimeRange = $derived(
    chartSpec.comparison_time_range
      ? {
          start: chartSpec.comparison_time_range.start,
          end: chartSpec.comparison_time_range.end,
          timeZone:
            chartSpec.comparison_time_range.time_zone || timeRange.timeZone,
        }
      : undefined,
  );

  let hasComparison = $derived(
    !!comparisonTimeRange?.start && !!comparisonTimeRange?.end,
  );

  let timeAndFilterStore = $derived(
    readable({
      timeRange,
      comparisonTimeRange,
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
    }),
  );

  const defaultThemeQuery = createRuntimeServiceGetInstance(
    runtimeClient,
    {},
    {
      query: {
        select: (data) => data?.instance?.theme,
      },
    },
    queryClient,
  );

  let themeName = $derived($defaultThemeQuery?.data);

  let theme = $state<Theme | undefined>(undefined);
  $effect(() => {
    const activeThemeName = themeName;
    if (!activeThemeName) {
      theme = undefined;
      return;
    }
    const query = useResource(
      runtimeClient,
      activeThemeName,
      ResourceKind.Theme,
      {
        enabled: true,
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
    return query.subscribe((res) => {
      theme = res?.data;
    });
  });

  interface LazyWorkbenchSession {
    Workbench: VbiWorkbenchComponent;
    connector?: VBIConnector;
    rows?: readonly VbiRow[];
    schema?: VbiSchemaInput;
    tableName: string;
    initialDsl?: VBIChartDSLInput;
    resolveInitialDsl?: (
      schema: readonly VbiColumnSchema[],
    ) => VBIChartDSLInput;
  }

  function resolveActiveThemeMode(): "light" | "dark" {
    if (
      typeof document !== "undefined" &&
      document.documentElement.classList.contains("dark")
    ) {
      return "dark";
    }
    return "light";
  }

  // Opt-in explicit VBI payload (undefined for all standard Vega-Lite chart blocks).
  // All workbench modules are lazily imported so zero VBI code is loaded into core chat
  // bundles unless explicitly opted into or toggled via Explore / Pivot.
  let vbiCandidate = $derived(block.vbiCandidate);
  let exploreTarget = $derived(
    block.exploreTarget ?? detectChartExploreTarget(block.chartSpec),
  );
  let canExploreInWorkbench = $derived(
    !vbiCandidate &&
      Boolean(
        exploreTarget &&
          (exploreTarget.metricsView ||
            (Array.isArray(exploreTarget.rows) &&
              exploreTarget.rows.length > 0)),
      ),
  );

  let vbiRenderPromise = $derived.by(() => {
    const candidate = vbiCandidate;
    if (!candidate) return null;
    const currentTimeRange = timeRange;
    const currentComparisonRange = comparisonTimeRange;
    const currentWhere = $timeAndFilterStore.where;

    return Promise.all([
      import("@rilldata/web-common/features/components/charts/vbi/dsl"),
      import(
        "@rilldata/web-common/features/components/charts/vbi/rill-connector"
      ),
      import(
        "@rilldata/web-common/features/components/charts/vbi/VbiChartWorkbench.svelte"
      ),
    ]).then(([dslMod, rillConnectorMod, workbenchMod]) => {
      const validation = dslMod.validateVbiChartDSL(candidate.rawSpec);
      if (!validation.ok) return null;
      const hasRows =
        Array.isArray(candidate.rows) && candidate.rows.length > 0;
      const connector =
        !hasRows && candidate.metricsView
          ? rillConnectorMod.createRillMetricsViewVbiConnector({
              client: runtimeClient,
              metricsView: candidate.metricsView,
              timeRange: currentTimeRange,
              comparisonTimeRange: currentComparisonRange,
              baseWhere: currentWhere,
              schema: candidate.schema,
            })
          : undefined;
      return {
        Workbench: workbenchMod.default,
        initialDsl: validation.dsl,
        connector,
        rows: candidate.rows,
        schema: candidate.schema,
        tableName:
          candidate.tableName ?? candidate.metricsView ?? "metrics_view",
      } satisfies LazyWorkbenchSession;
    });
  });

  // On-demand Explore / Pivot state for standard Rill AI Chat charts.
  let isExploring = $state(false);
  let exploreLoading = $state(false);
  let exploreError = $state<string | null>(null);
  let exploreSession = $state.raw<LazyWorkbenchSession | null>(null);
  let exploreThemeMode = $state<"light" | "dark">(resolveActiveThemeMode());
  let exploreRequestSeq = 0;

  // Keep dark/light mode synced while the interactive workbench is mounted.
  $effect(() => {
    if (!isExploring && !vbiCandidate) return;
    exploreThemeMode = resolveActiveThemeMode();
    if (
      typeof document === "undefined" ||
      typeof MutationObserver === "undefined"
    ) {
      return;
    }
    const observer = new MutationObserver(() => {
      exploreThemeMode = resolveActiveThemeMode();
    });
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    });
    return () => observer.disconnect();
  });

  // Reset interactive exploration cleanly if the block identity changes or becomes non-explorable.
  let lastBlockId = untrack(() => block.id);
  $effect(() => {
    const currentId = block.id;
    if (currentId !== lastBlockId) {
      lastBlockId = currentId;
      closeExploreMode();
    } else if (!canExploreInWorkbench && untrack(() => isExploring)) {
      closeExploreMode();
    }
  });

  // Cancel any in-flight lazy import when the component unmounts.
  $effect(() => {
    return () => {
      exploreRequestSeq += 1;
    };
  });

  function closeExploreMode(): void {
    exploreRequestSeq += 1;
    isExploring = false;
    exploreLoading = false;
    exploreError = null;
    exploreSession = null;
  }

  async function openExploreMode(): Promise<void> {
    const target = exploreTarget;
    if (!target) return;

    const requestSeq = ++exploreRequestSeq;
    isExploring = true;
    exploreLoading = true;
    exploreError = null;
    exploreThemeMode = resolveActiveThemeMode();

    const currentChartType = block.chartType;
    const currentSpec = chartSpec;
    const currentTimeRange = timeRange;
    const currentComparisonRange = comparisonTimeRange;
    const currentStore = get(timeAndFilterStore);
    const currentWhere = currentStore.where;
    const currentTimeGrain = currentStore.timeGrain;
    const activeTheme = exploreThemeMode;

    try {
      const [dslMod, rillConnectorMod, workbenchMod] = await Promise.all([
        import("@rilldata/web-common/features/components/charts/vbi/dsl"),
        import(
          "@rilldata/web-common/features/components/charts/vbi/rill-connector"
        ),
        import(
          "@rilldata/web-common/features/components/charts/vbi/VbiChartWorkbench.svelte"
        ),
      ]);

      if (requestSeq !== exploreRequestSeq) {
        return;
      }

      const hasRows = Array.isArray(target.rows) && target.rows.length > 0;
      const connector =
        !hasRows && target.metricsView
          ? rillConnectorMod.createRillMetricsViewVbiConnector({
              client: runtimeClient,
              metricsView: target.metricsView,
              timeRange: currentTimeRange,
              comparisonTimeRange: currentComparisonRange,
              baseWhere: currentWhere,
              schema: target.schema,
            })
          : undefined;

      exploreSession = {
        Workbench: workbenchMod.default,
        connector,
        rows: hasRows ? target.rows : undefined,
        schema: target.schema,
        tableName: target.tableName ?? target.metricsView ?? "metrics_view",
        resolveInitialDsl: (schemaColumns) =>
          dslMod.createVbiDSLFromRillChartSpec(
            currentChartType,
            currentSpec,
            schemaColumns,
            {
              timeGrain: currentTimeGrain,
              theme: activeTheme,
            },
          ),
      };
    } catch (error) {
      if (requestSeq !== exploreRequestSeq) {
        return;
      }
      exploreSession = null;
      exploreError =
        error instanceof Error
          ? error.message
          : "Unable to load interactive explorer";
    } finally {
      if (requestSeq === exploreRequestSeq) {
        exploreLoading = false;
      }
    }
  }

  function toggleExploreMode(): void {
    if (isExploring) {
      closeExploreMode();
    } else {
      void openExploreMode();
    }
  }
</script>

<div class="chart-block">
  <div class="chart-block-header">
    <div class="min-w-0 flex-1">
      <ToolCall
        message={block.message}
        resultMessage={block.resultMessage}
        {tools}
        variant="block"
      />
    </div>

    {#if canExploreInWorkbench}
      <button
        type="button"
        class="explore-pivot-toggle"
        class:active={isExploring}
        onclick={toggleExploreMode}
        aria-pressed={isExploring}
        data-testid={isExploring
          ? "chart-block-back-to-chart"
          : "chart-block-explore-pivot"}
      >
        {#if isExploring}
          <ArrowLeft size="12px" />
          <span>Back to chart</span>
        {:else}
          <SlidersHorizontal size="12px" />
          <span>Explore / Pivot</span>
        {/if}
      </button>
    {/if}
  </div>

  {#if vbiCandidate && vbiRenderPromise}
    {#await vbiRenderPromise}
      <div
        class="chart-container flex items-center justify-center text-xs text-fg-muted"
      >
        Loading visualization…
      </div>
    {:then resolved}
      {#if resolved}
        {@const Workbench = resolved.Workbench}
        <div class="vbi-chart-container">
          <Workbench
            rows={resolved.rows}
            connector={resolved.connector}
            schema={resolved.schema}
            initialDsl={resolved.initialDsl}
            tableName={resolved.tableName}
            themeMode={exploreThemeMode}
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
            {theme}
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
          {theme}
          showExploreLink
          {organization}
          themeMode="light"
        />
      </div>
    {/await}
  {:else if isExploring}
    {#if exploreLoading}
      <div
        class="chart-container flex items-center justify-center text-xs text-fg-muted"
        data-testid="chart-block-explore-loading"
      >
        Loading explorer…
      </div>
    {:else if exploreError}
      <div
        class="rounded-md border border-border bg-surface-card p-3 text-xs text-fg-secondary flex items-center justify-between gap-2"
        role="alert"
        data-testid="chart-block-explore-error"
      >
        <span>{exploreError}</span>
        <button
          type="button"
          class="explore-pivot-toggle"
          onclick={closeExploreMode}
        >
          Back to chart
        </button>
      </div>
    {:else if exploreSession}
      {@const Workbench = exploreSession.Workbench}
      <div class="vbi-chart-container" data-testid="chart-block-workbench">
        <Workbench
          rows={exploreSession.rows}
          connector={exploreSession.connector}
          schema={exploreSession.schema}
          resolveInitialDsl={exploreSession.resolveInitialDsl}
          tableName={exploreSession.tableName}
          themeMode={exploreThemeMode}
          height="360px"
        />
      </div>
    {/if}
  {:else}
    <div class="chart-container">
      <ChartContainer
        chartType={block.chartType}
        {spec}
        {timeAndFilterStore}
        {project}
        {theme}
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

  .chart-block-header {
    @apply flex items-start justify-between gap-2;
  }

  .explore-pivot-toggle {
    @apply mt-0.5 shrink-0 inline-flex items-center gap-1 rounded-md border border-border;
    @apply bg-surface-card px-2 py-0.5 text-[11px] font-medium text-fg-secondary;
    @apply transition-colors hover:bg-surface-hover hover:text-fg-primary;
  }

  .explore-pivot-toggle.active {
    @apply bg-surface-active text-fg-accent;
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
