<!--
  Native Rill-styled Svelte 5 Headless VBI Visual Query & Chart Workbench.
  Wraps `VBIChartBuilder` (Yjs UndoManager + encoding transitions + Zod-validated DSL),
  `VbiChannelShelves` (chart-specific visual channel mapping, date granularities, full statistical
  aggregations, formatting, sort, Aggregate/Detail mode, limit),
  `VbiFilterTree` (recursive Nested AND/OR WHERE & HAVING filter trees),
  `@visactor/vquery` (native DuckDB SQL compiler + InMemoryQueryAdapter), and `VbiChartCanvas`.
-->
<script lang="ts">
  import type {
    VBIChartBuilder,
    VBIChartDSL,
    VBIChartDSLInput,
    VBIConnector,
    VBIHavingGroup,
    VBIQueryMode,
    VBIWhereGroup,
  } from "@visactor/vbi";
  import type { Locale } from "@visactor/vseed";
  import { untrack } from "svelte";
  import {
    VBI_CATEGORY_LABELS,
    getFeaturedVbiChartTypes,
    getVbiChartCatalog,
    getVbiChartTypeMeta,
    isChartTypeCompatibleWithFields,
  } from "./chart-catalog";
  import {
    compileVbiQueryToDuckDBSql,
    createInMemoryVbiContext,
    createVbiContextFromConnector,
  } from "./connector";
  import {
    createDefaultVbiDSLFromRows,
    createDefaultVbiDSLFromSchema,
    flattenDimensions,
    flattenMeasures,
    inferSchemaFromRows,
    resolveVbiSchemaInput,
  } from "./dsl";
  import { countFilterLeaves } from "./filter-tree-model";
  import type {
    VbiChartCategory,
    VbiColumnSchema,
    VbiDuckDBSqlPreview,
    VbiRenderEvent,
    VbiRow,
    VbiSchemaInput,
  } from "./types";
  import VbiChannelShelves from "./VbiChannelShelves.svelte";
  import VbiChartCanvas from "./VbiChartCanvas.svelte";
  import VbiFilterTree from "./VbiFilterTree.svelte";

  interface Props {
    /** Query result rows to explore interactively (optional when `connector` is supplied). */
    rows?: readonly VbiRow[];
    /** Optional live VBIConnector (e.g. `createRillMetricsViewVbiConnector`) to query directly. */
    connector?: VBIConnector;
    /** Optional explicit schema (`VbiColumnSchema[]` or native Rill `V1StructType`). */
    schema?: VbiSchemaInput;
    /** Optional initial Zod-validated VBIChartDSL. */
    initialDsl?: VBIChartDSLInput;
    /** Optional factory invoked with resolved/discovered schema when `initialDsl` is omitted. */
    resolveInitialDsl?: (
      schema: readonly VbiColumnSchema[],
    ) => VBIChartDSLInput;
    /** Logical table / metrics view name used in the compiled DuckDB SQL preview. */
    tableName?: string;
    /** Optional header title. */
    title?: string;
    /** Theme mode synced to VChart & VTable Canvas themes. */
    themeMode?: "light" | "dark";
    /** VSeed locale (defaults to en-US). */
    locale?: Locale;
    /** Canvas area height. */
    height?: string;
    /** Show the compact chart-type quick bar and Pivot/Chart toggle. */
    showToolbar?: boolean;
    /** Show the full visual channel mapping shelves. */
    showChannelShelves?: boolean;
    /** Show the Nested AND/OR Tree Filter panel initially. */
    defaultShowFilters?: boolean;
    /** Show the collapsible DuckDB SQL & VBIChartDSL inspector button. */
    showInspector?: boolean;
    /** Callback invoked whenever the underlying VBIChartDSL mutates. */
    onDslChange?: (dsl: VBIChartDSL) => void;
  }

  let {
    rows = undefined,
    connector = undefined,
    schema = undefined,
    initialDsl = undefined,
    resolveInitialDsl = undefined,
    tableName = "metrics_view",
    title = undefined,
    themeMode = "light",
    locale = "en-US",
    height = "380px",
    showToolbar = true,
    showChannelShelves = true,
    defaultShowFilters = false,
    showInspector = true,
    onDslChange = undefined,
  }: Props = $props();

  const fullCatalog = getVbiChartCatalog();
  const featuredCharts = getFeaturedVbiChartTypes();
  const categories: VbiChartCategory[] = [
    "cartesian",
    "tabular",
    "polar",
    "statistical",
    "hierarchy",
    "flow",
    "race",
  ];

  const EMPTY_WHERE: VBIWhereGroup = { id: "root", op: "and", conditions: [] };
  const EMPTY_HAVING: VBIHavingGroup = {
    id: "root",
    op: "and",
    conditions: [],
  };

  let builder = $state<VBIChartBuilder | null>(null);
  let currentDsl = $state.raw<VBIChartDSL | null>(null);
  let discoveredSchema = $state.raw<VbiColumnSchema[]>([]);
  let connectorError = $state<string | null>(null);
  let revision = $state(0);
  let canUndo = $state(false);
  let canRedo = $state(false);
  let lastNonTableChartType = $state("columnParallel");
  let showAllChartsMenu = $state(false);
  let showFilterPanel = $state(false);
  let showShelvesPanel = $state(true);
  let showInspectorPanel = $state(false);
  let renderInfo = $state<VbiRenderEvent | null>(null);
  let pickerContainer = $state<HTMLDivElement | undefined>(undefined);
  let canvasRef = $state<ReturnType<typeof VbiChartCanvas> | undefined>(
    undefined,
  );

  // Sync defaultShowFilters & showChannelShelves when props initialize/update.
  $effect(() => {
    showShelvesPanel = showChannelShelves;
  });

  $effect(() => {
    if (defaultShowFilters) {
      showFilterPanel = true;
    }
  });

  let resolvedSchema = $derived.by(() => {
    const explicit = resolveVbiSchemaInput(schema);
    if (explicit) return explicit;
    if (connector) return discoveredSchema;
    return inferSchemaFromRows(rows ?? []);
  });

  // Precompute distinct values per field (up to 24 each) for FilterTree multi-select chips.
  let distinctValuesByField = $derived.by(() => {
    const map = new Map<string, string[]>();
    const activeRows = rows ?? [];
    for (const col of resolvedSchema) {
      if (col.type === "number") continue;
      const seen = new Set<string>();
      for (const row of activeRows) {
        const val = row[col.name];
        if (val !== null && val !== undefined && val !== "") {
          seen.add(String(val));
        }
        if (seen.size >= 24) break;
      }
      map.set(col.name, Array.from(seen).sort());
    }
    return map;
  });

  // Flatten hierarchical dimension/measure trees so nested groups are never silently dropped.
  let activeDimensions = $derived(
    currentDsl ? flattenDimensions(currentDsl.dimensions) : [],
  );
  let activeMeasures = $derived(
    currentDsl ? flattenMeasures(currentDsl.measures) : [],
  );

  let activeWhereFilter = $derived(currentDsl?.whereFilter ?? EMPTY_WHERE);
  let activeHavingFilter = $derived(currentDsl?.havingFilter ?? EMPTY_HAVING);
  let totalFilterCount = $derived(
    countFilterLeaves(activeWhereFilter) +
      countFilterLeaves(activeHavingFilter),
  );
  let activeQueryMode = $derived<VBIQueryMode>(
    currentDsl?.queryMode ?? "aggregate",
  );
  let activeLimit = $derived(currentDsl?.limit);

  let activeChartType = $derived(
    String(currentDsl?.chartType ?? "columnParallel"),
  );
  let activeChartMeta = $derived(getVbiChartTypeMeta(activeChartType));
  let isPivotMode = $derived(activeChartType === "pivotTable");
  let isFlatTableMode = $derived(activeChartType === "table");

  let duckDbPreview = $derived.by((): VbiDuckDBSqlPreview | null => {
    const activeBuilder = builder;
    const _rev = revision;
    void _rev;
    if (!activeBuilder || !currentDsl || activeBuilder.isEmpty()) return null;
    try {
      return compileVbiQueryToDuckDBSql(activeBuilder, {
        table: tableName,
        columns: resolvedSchema,
      });
    } catch {
      return null;
    }
  });

  // Dismiss the 36-chart picker menu on Escape key or outside click.
  $effect(() => {
    if (!showAllChartsMenu || typeof document === "undefined") return;

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        showAllChartsMenu = false;
      }
    };
    const handlePointerDown = (event: MouseEvent) => {
      const target = event.target as Node | null;
      if (pickerContainer && target && !pickerContainer.contains(target)) {
        showAllChartsMenu = false;
      }
    };

    document.addEventListener("keydown", handleKeyDown);
    document.addEventListener("pointerdown", handlePointerDown);
    return () => {
      document.removeEventListener("keydown", handleKeyDown);
      document.removeEventListener("pointerdown", handlePointerDown);
    };
  });

  // Initialize isolated VBI instance + builder once per connector / initialDsl / dataset reset,
  // with deterministic teardown of `UndoManager`, `Y.Doc`, and connector context.
  $effect(() => {
    const activeConnector = connector;
    const initialRows = rows;
    const initialSchema = schema;
    const seedDsl = initialDsl;
    const dslResolver = untrack(() => resolveInitialDsl);

    connectorError = null;

    const attachBuilder = (nextBuilder: VBIChartBuilder) => {
      const snapshot = nextBuilder.build();
      const initType = String(snapshot.chartType ?? "columnParallel");
      if (initType !== "pivotTable" && initType !== "table") {
        lastNonTableChartType = initType;
      }

      // Automatically open the Nested Filter Tree if the initial DSL already defines filters.
      if (
        countFilterLeaves(snapshot.whereFilter) +
          countFilterLeaves(snapshot.havingFilter) >
        0
      ) {
        showFilterPanel = true;
      }

      builder = nextBuilder;
      currentDsl = snapshot;
      canUndo = nextBuilder.undoManager.canUndo();
      canRedo = nextBuilder.undoManager.canRedo();
      revision = untrack(() => revision) + 1;

      return nextBuilder.subscribe((state) => {
        currentDsl = state.dsl;
        canUndo = state.canUndo;
        canRedo = state.canRedo;
        const nextType = String(state.dsl.chartType ?? "columnParallel");
        if (nextType !== "pivotTable" && nextType !== "table") {
          lastNonTableChartType = nextType;
        }
        revision = untrack(() => revision) + 1;
        onDslChange?.(state.dsl);
      });
    };

    if (activeConnector) {
      const ctx = createVbiContextFromConnector({
        connector: activeConnector,
        schema: initialSchema,
      });
      let cancelled = false;
      let nextBuilder: VBIChartBuilder | null = null;
      let unsubscribe: (() => void) | null = null;

      void (async () => {
        try {
          const schemaColumns =
            resolveVbiSchemaInput(initialSchema) ??
            (await ctx.discoverSchema());
          if (cancelled) return;
          discoveredSchema = schemaColumns;

          const resolvedInitial =
            seedDsl ??
            (dslResolver
              ? dslResolver(schemaColumns)
              : createDefaultVbiDSLFromSchema(schemaColumns, {
                  connectorId: ctx.connectorId,
                  theme: untrack(() => themeMode),
                  locale: untrack(() => locale),
                }));
          const plainInitial = JSON.parse(
            JSON.stringify(resolvedInitial),
          ) as VBIChartDSLInput;
          nextBuilder = ctx.createBuilder(plainInitial);
          unsubscribe = attachBuilder(nextBuilder);
        } catch (error) {
          if (cancelled) return;
          builder = null;
          currentDsl = null;
          connectorError =
            error instanceof Error
              ? error.message
              : "Failed to load data source";
        }
      })();

      return () => {
        cancelled = true;
        unsubscribe?.();
        if (nextBuilder) {
          try {
            nextBuilder.undoManager.destroy();
            nextBuilder.doc.destroy();
          } catch {
            // Ignore teardown errors if already destroyed.
          }
        }
        void ctx.dispose();
      };
    }

    const effectiveRows = initialRows ?? [];
    const ctx = createInMemoryVbiContext({
      rows: effectiveRows,
      schema: initialSchema,
    });
    const resolvedInitial =
      seedDsl ??
      (dslResolver
        ? dslResolver(ctx.getSchema())
        : createDefaultVbiDSLFromRows(effectiveRows, {
            connectorId: ctx.connectorId,
            schema: initialSchema,
            theme: untrack(() => themeMode),
            locale: untrack(() => locale),
          }));

    const plainInitial = JSON.parse(
      JSON.stringify(resolvedInitial),
    ) as VBIChartDSLInput;
    const nextBuilder = ctx.createBuilder(plainInitial);
    const unsubscribe = attachBuilder(nextBuilder);

    return () => {
      unsubscribe();
      try {
        nextBuilder.undoManager.destroy();
        nextBuilder.doc.destroy();
      } catch {
        // Ignore teardown errors if already destroyed.
      }
      void ctx.dispose();
    };
  });

  function selectChartType(nextType: string): void {
    if (!builder || activeChartType === nextType) return;
    builder.chartType.changeChartType(nextType);
    showAllChartsMenu = false;
  }

  function switchViewMode(mode: "chart" | "pivot" | "table"): void {
    if (!builder) return;
    if (mode === "pivot") {
      builder.chartType.changeChartType("pivotTable");
    } else if (mode === "table") {
      builder.chartType.changeChartType("table");
    } else {
      builder.chartType.changeChartType(
        lastNonTableChartType || "columnParallel",
      );
    }
  }

  function handleUndo(): void {
    builder?.undoManager.undo();
  }

  function handleRedo(): void {
    builder?.undoManager.redo();
  }

  async function handleExportPng(): Promise<void> {
    const dataUrl = await canvasRef?.exportPng();
    if (!dataUrl || typeof document === "undefined") return;
    const link = document.createElement("a");
    link.href = dataUrl;
    link.download = `rill-${activeChartType}.png`;
    link.click();
  }

  function isCompatible(targetChartType: string): boolean {
    return isChartTypeCompatibleWithFields({
      fromChartType: activeChartType,
      targetChartType,
      dimensions: activeDimensions,
      measures: activeMeasures,
    }).compatible;
  }
</script>

<div
  class="vbi-workbench flex flex-col w-full rounded-lg border border-border bg-surface-card text-fg-primary shadow-sm overflow-hidden"
  data-testid="vbi-chart-workbench"
>
  {#if showToolbar}
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-subtle px-3 py-2"
    >
      <div class="flex flex-wrap items-center gap-2 min-w-0">
        {#if title}
          <h4 class="text-xs font-semibold text-fg-primary truncate">
            {title}
          </h4>
        {/if}

        <!-- Chart / PivotTable / Flat Table mode segmented switch -->
        <div
          class="inline-flex items-center rounded-md border border-border bg-surface-card p-0.5 text-[11px]"
          role="group"
          aria-label="Visualization mode"
        >
          <button
            type="button"
            class="rounded px-2 py-0.5 font-medium transition-colors"
            class:bg-surface-active={!isPivotMode && !isFlatTableMode}
            class:text-fg-accent={!isPivotMode && !isFlatTableMode}
            class:text-fg-secondary={isPivotMode || isFlatTableMode}
            onclick={() => switchViewMode("chart")}
            data-testid="vbi-mode-chart"
          >
            Chart
          </button>
          <button
            type="button"
            class="rounded px-2 py-0.5 font-medium transition-colors"
            class:bg-surface-active={isPivotMode}
            class:text-fg-accent={isPivotMode}
            class:text-fg-secondary={!isPivotMode}
            onclick={() => switchViewMode("pivot")}
            data-testid="vbi-mode-pivot"
          >
            Pivot
          </button>
          <button
            type="button"
            class="rounded px-2 py-0.5 font-medium transition-colors"
            class:bg-surface-active={isFlatTableMode}
            class:text-fg-accent={isFlatTableMode}
            class:text-fg-secondary={!isFlatTableMode}
            onclick={() => switchViewMode("table")}
            data-testid="vbi-mode-table"
          >
            Table
          </button>
        </div>

        <!-- Current chart type badge + 36-chart dropdown trigger -->
        <div class="relative" bind:this={pickerContainer}>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface-card px-2.5 py-1 text-[11px] font-medium text-fg-primary hover:bg-surface-hover transition-colors"
            onclick={() => (showAllChartsMenu = !showAllChartsMenu)}
            aria-expanded={showAllChartsMenu}
            data-testid="vbi-chart-picker-trigger"
          >
            <span>{activeChartMeta.label}</span>
            <span class="text-fg-muted text-[10px]">
              ({fullCatalog.length} types) ▾
            </span>
          </button>

          {#if showAllChartsMenu}
            <div
              class="absolute left-0 top-full z-30 mt-1 w-[460px] max-w-[90vw] rounded-lg border border-border bg-popover p-3 text-popover-foreground shadow-lg"
              data-testid="vbi-chart-picker-menu"
            >
              <div class="flex items-center justify-between mb-2">
                <span class="text-[11px] font-semibold text-fg-primary">
                  Select Visualization ({fullCatalog.length} types)
                </span>
                <button
                  type="button"
                  class="text-[11px] text-fg-muted hover:text-fg-primary"
                  onclick={() => (showAllChartsMenu = false)}
                >
                  Close
                </button>
              </div>
              <div class="max-h-72 overflow-y-auto space-y-2.5 pr-1">
                {#each categories as category (category)}
                  {@const options = fullCatalog.filter(
                    (c) => c.category === category,
                  )}
                  {#if options.length > 0}
                    <div>
                      <div
                        class="text-[10px] font-semibold uppercase tracking-wide text-fg-muted mb-1"
                      >
                        {VBI_CATEGORY_LABELS[category]}
                      </div>
                      <div class="grid grid-cols-3 gap-1">
                        {#each options as option (option.chartType)}
                          {@const compatible = isCompatible(option.chartType)}
                          {@const isSelected =
                            activeChartType === option.chartType}
                          <button
                            type="button"
                            class="flex items-center justify-between rounded border px-2 py-1 text-left text-[11px] transition-colors"
                            class:border-accent-primary={isSelected}
                            class:bg-surface-active={isSelected}
                            class:text-fg-accent={isSelected}
                            class:border-border={!isSelected}
                            class:hover:bg-surface-hover={!isSelected}
                            class:opacity-55={!compatible && !isSelected}
                            onclick={() => selectChartType(option.chartType)}
                            data-testid="vbi-chart-option-{option.chartType}"
                          >
                            <span class="truncate">{option.label}</span>
                          </button>
                        {/each}
                      </div>
                    </div>
                  {/if}
                {/each}
              </div>
            </div>
          {/if}
        </div>
      </div>

      <!-- Right toolbar actions: Channels, Filters, Undo/Redo, Inspector, PNG -->
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          class="rounded border px-2 py-1 text-[11px] font-medium transition-colors"
          class:border-accent-primary={showShelvesPanel}
          class:bg-surface-active={showShelvesPanel}
          class:text-fg-accent={showShelvesPanel}
          class:border-border={!showShelvesPanel}
          class:bg-surface-card={!showShelvesPanel}
          class:text-fg-secondary={!showShelvesPanel}
          onclick={() => (showShelvesPanel = !showShelvesPanel)}
          data-testid="vbi-channels-toggle"
        >
          Channels
        </button>

        <button
          type="button"
          class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] font-medium transition-colors"
          class:border-accent-primary={showFilterPanel}
          class:bg-surface-active={showFilterPanel}
          class:text-fg-accent={showFilterPanel}
          class:border-border={!showFilterPanel}
          class:bg-surface-card={!showFilterPanel}
          class:text-fg-secondary={!showFilterPanel}
          onclick={() => (showFilterPanel = !showFilterPanel)}
          data-testid="vbi-filters-toggle"
        >
          <span>Filters</span>
          {#if totalFilterCount > 0}
            <span
              class="rounded-full bg-accent-primary px-1.5 text-[10px] font-semibold text-white"
              data-testid="vbi-filter-count-badge"
            >
              {totalFilterCount}
            </span>
          {/if}
        </button>

        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed"
          disabled={!canUndo}
          onclick={handleUndo}
          title="Undo"
          data-testid="vbi-undo-button"
        >
          ↶ Undo
        </button>
        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed"
          disabled={!canRedo}
          onclick={handleRedo}
          title="Redo"
          data-testid="vbi-redo-button"
        >
          ↷ Redo
        </button>

        {#if showInspector}
          <button
            type="button"
            class="rounded border px-2 py-1 text-[11px] font-medium transition-colors"
            class:border-accent-primary={showInspectorPanel}
            class:bg-surface-active={showInspectorPanel}
            class:text-fg-accent={showInspectorPanel}
            class:border-border={!showInspectorPanel}
            class:bg-surface-card={!showInspectorPanel}
            class:text-fg-secondary={!showInspectorPanel}
            onclick={() => (showInspectorPanel = !showInspectorPanel)}
            data-testid="vbi-inspector-toggle"
          >
            SQL
          </button>
        {/if}

        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover"
          onclick={handleExportPng}
          title="Export PNG"
          data-testid="vbi-export-png"
        >
          Export PNG
        </button>
      </div>
    </div>

    <!-- Quick chart-type strip -->
    <div
      class="flex items-center gap-1 overflow-x-auto border-b border-border bg-surface-card px-3 py-1.5"
    >
      {#each featuredCharts as preset (preset.chartType)}
        {@const selected = activeChartType === preset.chartType}
        <button
          type="button"
          class="shrink-0 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors"
          class:border-accent-primary={selected}
          class:bg-surface-active={selected}
          class:text-fg-accent={selected}
          class:border-border={!selected}
          class:text-fg-secondary={!selected}
          class:hover:bg-surface-hover={!selected}
          onclick={() => selectChartType(preset.chartType)}
          data-testid="vbi-quick-chart-{preset.chartType}"
        >
          {preset.label}
        </button>
      {/each}
    </div>
  {/if}

  <!-- Full Visual Channel Mapping Shelves & BI Controls -->
  {#if builder && showShelvesPanel}
    <VbiChannelShelves
      {builder}
      chartType={activeChartType}
      dimensions={activeDimensions}
      measures={activeMeasures}
      schema={resolvedSchema}
      queryMode={activeQueryMode}
      limit={activeLimit}
    />
  {/if}

  <!-- Collapsible Nested AND/OR Tree Filter (WHERE + HAVING) -->
  {#if builder && showFilterPanel}
    <div class="border-b border-border bg-surface-card px-3 py-2">
      <VbiFilterTree
        {builder}
        whereFilter={activeWhereFilter}
        havingFilter={activeHavingFilter}
        schema={resolvedSchema}
        {distinctValuesByField}
      />
    </div>
  {/if}

  <!-- Main Canvas visualization -->
  <div class="p-2 bg-surface-card">
    {#if connectorError}
      <div
        class="rounded-md border border-destructive/30 bg-surface-subtle p-3 text-xs text-destructive"
        role="alert"
        data-testid="vbi-workbench-error"
      >
        {connectorError}
      </div>
    {:else if builder}
      <VbiChartCanvas
        bind:this={canvasRef}
        {builder}
        {revision}
        {themeMode}
        {locale}
        {height}
        onRendered={(info) => (renderInfo = info)}
      />
    {/if}
  </div>

  <!-- Collapsible SQL Query Preview -->
  {#if showInspector && showInspectorPanel}
    <div
      class="border-t border-border bg-surface-subtle p-3"
      data-testid="vbi-inspector-panel"
    >
      <div class="flex items-center justify-between mb-2">
        <span class="text-[11px] font-medium text-fg-primary">SQL Query</span>
        {#if renderInfo}
          <span class="text-[10px] font-mono text-fg-muted">
            {renderInfo.rowCount} rows
          </span>
        {/if}
      </div>

      {#if duckDbPreview}
        <pre
          class="overflow-x-auto rounded border border-border bg-surface-card p-2.5 text-[11px] font-mono text-fg-primary leading-relaxed"
          data-testid="vbi-duckdb-sql">{duckDbPreview.sql}</pre>
        {#if duckDbPreview.parameters.length > 0}
          <div class="mt-1.5 text-[10px] font-mono text-fg-muted">
            Parameters: {JSON.stringify(duckDbPreview.parameters)}
          </div>
        {/if}
      {:else}
        <div class="text-[11px] text-fg-muted">
          Add at least one dimension or measure to preview the SQL query.
        </div>
      {/if}
    </div>
  {/if}
</div>
