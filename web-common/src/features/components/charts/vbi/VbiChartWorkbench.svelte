<!--
  Lightweight, native Rill-styled Svelte 5 Headless VBI Workbench.
  Wraps `VBIChartBuilder` (Yjs UndoManager + encoding transitions + Zod-validated DSL),
  `@visactor/vquery` (DuckDB SQL compiler + InMemoryQueryAdapter), and `VbiChartCanvas`
  to let users explore query result rows across 36+ Canvas charts & PivotTable without
  mutating existing Vega-Lite specs.
-->
<script lang="ts">
  import type {
    VBIChartBuilder,
    VBIChartDSL,
    VBIChartDSLInput,
    VBIDimension,
    VBIMeasure,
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
    type InMemoryVbiContext,
  } from "./connector";
  import { createDefaultVbiDSLFromRows, inferSchemaFromRows } from "./dsl";
  import type {
    VbiChartCategory,
    VbiColumnSchema,
    VbiDuckDBSqlPreview,
    VbiRenderEvent,
    VbiRow,
  } from "./types";
  import VbiChartCanvas from "./VbiChartCanvas.svelte";

  type MeasureAggFunc = "sum" | "avg" | "count" | "min" | "max";

  interface Props {
    /** Query result rows to explore interactively. */
    rows: readonly VbiRow[];
    /** Optional explicit schema; inferred automatically from `rows` if omitted. */
    schema?: readonly VbiColumnSchema[];
    /** Optional initial Zod-validated VBIChartDSL. */
    initialDsl?: VBIChartDSLInput;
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
    /** Show the interactive field & aggregation shelf. */
    showFieldShelf?: boolean;
    /** Show the collapsible DuckDB SQL & VBIChartDSL inspector button. */
    showInspector?: boolean;
    /** Callback invoked whenever the underlying VBIChartDSL mutates. */
    onDslChange?: (dsl: VBIChartDSL) => void;
  }

  const AGG_OPTIONS: readonly MeasureAggFunc[] = [
    "sum",
    "avg",
    "count",
    "min",
    "max",
  ];

  let {
    rows,
    schema = undefined,
    initialDsl = undefined,
    tableName = "metrics_view",
    title = undefined,
    themeMode = "light",
    locale = "en-US",
    height = "380px",
    showToolbar = true,
    showFieldShelf = true,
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

  let context = $state<InMemoryVbiContext | null>(null);
  let builder = $state<VBIChartBuilder | null>(null);
  let currentDsl = $state<VBIChartDSL | null>(null);
  let revision = $state(0);
  let canUndo = $state(false);
  let canRedo = $state(false);
  let lastNonTableChartType = $state("columnParallel");
  let showAllChartsMenu = $state(false);
  let showInspectorPanel = $state(false);
  let activeInspectorTab = $state<"sql" | "dsl">("sql");
  let activeFilterField = $state<string | null>(null);
  let activeFilterValue = $state<string>("__all__");
  let renderInfo = $state<VbiRenderEvent | null>(null);
  let canvasRef = $state<ReturnType<typeof VbiChartCanvas> | undefined>(
    undefined,
  );
  let resolvedSchema = $derived(inferSchemaFromRows(rows, schema));

  // Derive distinct values for the first categorical dimension to enable one-click VBI whereFilter.
  let filterDimension = $derived.by(() => {
    return (
      resolvedSchema.find((col) => col.type === "string") ??
      resolvedSchema.find((col) => col.type !== "number") ??
      null
    );
  });

  let filterValues = $derived.by(() => {
    const dim = filterDimension;
    if (!dim) return [] as string[];
    const values = new Set<string>();
    for (const row of rows) {
      const val = row[dim.name];
      if (val !== null && val !== undefined && val !== "") {
        values.add(String(val));
      }
      if (values.size >= 16) break;
    }
    return Array.from(values).sort();
  });

  // Extract flat dimensions and measures from the active VBIChartDSL.
  let activeDimensions = $derived.by((): VBIDimension[] => {
    if (!currentDsl) return [];
    const list: VBIDimension[] = [];
    for (const item of currentDsl.dimensions) {
      if (!("children" in item)) list.push(item);
    }
    return list;
  });

  let activeMeasures = $derived.by((): VBIMeasure[] => {
    if (!currentDsl) return [];
    const list: VBIMeasure[] = [];
    for (const item of currentDsl.measures) {
      if (!("children" in item)) list.push(item);
    }
    return list;
  });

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

  let serializedDsl = $derived(
    currentDsl ? JSON.stringify(currentDsl, null, 2) : "",
  );

  // Initialize isolated VBI instance + builder once per initialDsl / dataset reset.
  $effect(() => {
    const initialRows = rows;
    const initialSchema = schema;
    const seedDsl = initialDsl;

    const ctx = createInMemoryVbiContext({
      rows: initialRows,
      schema: initialSchema,
    });
    const resolvedInitial =
      seedDsl ??
      createDefaultVbiDSLFromRows(initialRows, {
        connectorId: ctx.connectorId,
        schema: initialSchema,
        theme: untrack(() => themeMode),
        locale: untrack(() => locale),
      });

    const nextBuilder = ctx.createBuilder(resolvedInitial);
    const snapshot = nextBuilder.build();
    const initType = String(snapshot.chartType ?? "columnParallel");
    if (initType !== "pivotTable" && initType !== "table") {
      lastNonTableChartType = initType;
    }

    context = ctx;
    builder = nextBuilder;
    currentDsl = snapshot;
    canUndo = nextBuilder.undoManager.canUndo();
    canRedo = nextBuilder.undoManager.canRedo();
    activeFilterField = null;
    activeFilterValue = "__all__";
    revision = untrack(() => revision) + 1;

    const unsubscribe = nextBuilder.subscribe((state) => {
      currentDsl = state.dsl;
      canUndo = state.canUndo;
      canRedo = state.canRedo;
      const nextType = String(state.dsl.chartType ?? "columnParallel");
      if (nextType !== "pivotTable" && nextType !== "table") {
        lastNonTableChartType = nextType;
      }
      revision += 1;
      onDslChange?.(state.dsl);
    });

    return () => {
      unsubscribe();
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

  function toggleDimension(col: VbiColumnSchema): void {
    if (!builder) return;
    const existing = activeDimensions.find((d) => d.field === col.name);
    if (existing) {
      if (activeDimensions.length <= 1) return;
      builder.dimensions.remove(existing.id);
    } else {
      builder.dimensions.add(col.name, (node) => {
        node.setAlias(col.label ?? col.name);
      });
    }
  }

  function toggleMeasure(col: VbiColumnSchema): void {
    if (!builder) return;
    const existing = activeMeasures.find((m) => m.field === col.name);
    if (existing) {
      if (activeMeasures.length <= 1) return;
      builder.measures.remove(existing.id);
    } else {
      builder.measures.add(col.name, (node) => {
        node.setAlias(col.label ?? col.name);
        node.setAggregate({ func: "sum" });
      });
    }
  }

  function updateMeasureAggregate(
    measureId: string,
    func: MeasureAggFunc,
  ): void {
    if (!builder) return;
    builder.measures.update(measureId, (node) => {
      node.setAggregate({ func });
    });
  }

  function applyQuickFilter(fieldName: string, value: string): void {
    if (!builder) return;
    activeFilterField = fieldName;
    activeFilterValue = value;
    builder.transact(() => {
      builder?.whereFilter.clear();
      if (value !== "__all__") {
        builder?.whereFilter.add(fieldName, (node) => {
          node.setOperator("eq").setValue(value);
        });
      }
    });
  }

  async function handleExportPng(): Promise<void> {
    const dataUrl = await canvasRef?.exportPng();
    if (!dataUrl || typeof document === "undefined") return;
    const link = document.createElement("a");
    link.href = dataUrl;
    link.download = `rill-vbi-${activeChartType}.png`;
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

  let dimensionColumns = $derived(
    resolvedSchema.filter((col) => col.type !== "number"),
  );
  let measureColumns = $derived(
    resolvedSchema.filter((col) => col.type === "number"),
  );

  // Keep reference to context used cleanly.
  $effect(() => {
    void context;
  });
</script>

<div
  class="vbi-workbench flex flex-col w-full rounded-lg border border-border bg-surface-card text-fg-primary shadow-sm overflow-hidden"
  data-testid="vbi-chart-workbench"
>
  {#if showToolbar}
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-subtle px-3 py-2"
    >
      <div class="flex items-center gap-2 min-w-0">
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
            PivotTable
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
        <div class="relative">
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
                  Select VBI Visualization ({fullCatalog.length} Canvas Types)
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

      <!-- Right toolbar actions: Undo/Redo, Inspector, PNG export -->
      <div class="flex items-center gap-1.5">
        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed"
          disabled={!canUndo}
          onclick={handleUndo}
          title="Undo chart change (Yjs UndoManager)"
          data-testid="vbi-undo-button"
        >
          ↶ Undo
        </button>
        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed"
          disabled={!canRedo}
          onclick={handleRedo}
          title="Redo chart change (Yjs UndoManager)"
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
            DuckDB SQL / DSL
          </button>
        {/if}

        <button
          type="button"
          class="rounded border border-border bg-surface-card px-2 py-1 text-[11px] text-fg-secondary hover:bg-surface-hover"
          onclick={handleExportPng}
          title="Export Canvas as PNG"
          data-testid="vbi-export-png"
        >
          PNG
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

  {#if showFieldShelf}
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-1.5 border-b border-border bg-surface-subtle/60 px-3 py-1.5 text-[11px]"
    >
      <!-- Dimensions shelf -->
      <div class="flex flex-wrap items-center gap-1">
        <span class="font-semibold text-fg-muted mr-1">Dimensions</span>
        {#each dimensionColumns as col (col.name)}
          {@const active = activeDimensions.some((d) => d.field === col.name)}
          <button
            type="button"
            class="rounded border px-2 py-0.5 font-medium transition-colors"
            class:bg-dimension={active}
            class:text-dimension-foreground={active}
            class:border-dimension-border={active}
            class:bg-surface-card={!active}
            class:text-fg-muted={!active}
            class:border-border={!active}
            onclick={() => toggleDimension(col)}
            data-testid="vbi-dim-pill-{col.name}"
          >
            {col.label ?? col.name}
          </button>
        {/each}
      </div>

      <!-- Measures shelf with inline aggregation switcher -->
      <div class="flex flex-wrap items-center gap-1">
        <span class="font-semibold text-fg-muted mr-1">Measures</span>
        {#each measureColumns as col (col.name)}
          {@const activeMeasure = activeMeasures.find(
            (m) => m.field === col.name,
          )}
          <div class="inline-flex items-center">
            <button
              type="button"
              class="border px-2 py-0.5 font-medium transition-colors"
              class:rounded-l={!!activeMeasure}
              class:rounded={!activeMeasure}
              class:bg-measure={!!activeMeasure}
              class:text-measure-foreground={!!activeMeasure}
              class:border-measure-border={!!activeMeasure}
              class:bg-surface-card={!activeMeasure}
              class:text-fg-muted={!activeMeasure}
              class:border-border={!activeMeasure}
              onclick={() => toggleMeasure(col)}
              data-testid="vbi-measure-pill-{col.name}"
            >
              {col.label ?? col.name}
            </button>
            {#if activeMeasure}
              <select
                aria-label="Aggregation for {col.name}"
                class="rounded-r border border-l-0 border-measure-border bg-measure px-1 py-0.5 text-[10px] font-mono uppercase text-measure-foreground focus:outline-none"
                value={activeMeasure.aggregate?.func ?? "sum"}
                onchange={(e) =>
                  updateMeasureAggregate(
                    activeMeasure.id,
                    (e.currentTarget as HTMLSelectElement)
                      .value as MeasureAggFunc,
                  )}
                data-testid="vbi-measure-agg-{col.name}"
              >
                {#each AGG_OPTIONS as agg (agg)}
                  <option value={agg}>{agg}</option>
                {/each}
              </select>
            {/if}
          </div>
        {/each}
      </div>

      <!-- Optional quick VBI whereFilter selector -->
      {#if filterDimension && filterValues.length > 1}
        <div class="flex items-center gap-1 ml-auto">
          <span class="font-semibold text-fg-muted">
            Filter ({filterDimension.label ?? filterDimension.name})
          </span>
          <select
            aria-label="Filter by {filterDimension.name}"
            class="rounded border border-border bg-surface-card px-1.5 py-0.5 text-[11px] text-fg-primary focus:outline-none"
            value={activeFilterField === filterDimension.name
              ? activeFilterValue
              : "__all__"}
            onchange={(e) =>
              applyQuickFilter(
                filterDimension.name,
                (e.currentTarget as HTMLSelectElement).value,
              )}
            data-testid="vbi-filter-select"
          >
            <option value="__all__">All ({filterValues.length})</option>
            {#each filterValues as val (val)}
              <option value={val}>{val}</option>
            {/each}
          </select>
        </div>
      {/if}
    </div>
  {/if}

  <!-- Main Canvas visualization -->
  <div class="p-2 bg-surface-card">
    {#if builder}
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

  <!-- Collapsible DuckDB SQL & Zod-validated VBIChartDSL Inspector -->
  {#if showInspector && showInspectorPanel}
    <div
      class="border-t border-border bg-surface-subtle p-3"
      data-testid="vbi-inspector-panel"
    >
      <div class="flex items-center justify-between mb-2">
        <div class="inline-flex items-center gap-1">
          <button
            type="button"
            class="rounded px-2 py-0.5 text-[11px] font-medium"
            class:bg-surface-active={activeInspectorTab === "sql"}
            class:text-fg-accent={activeInspectorTab === "sql"}
            class:text-fg-secondary={activeInspectorTab !== "sql"}
            onclick={() => (activeInspectorTab = "sql")}
            data-testid="vbi-inspector-tab-sql"
          >
            Compiled DuckDB SQL (@visactor/vquery)
          </button>
          <button
            type="button"
            class="rounded px-2 py-0.5 text-[11px] font-medium"
            class:bg-surface-active={activeInspectorTab === "dsl"}
            class:text-fg-accent={activeInspectorTab === "dsl"}
            class:text-fg-secondary={activeInspectorTab !== "dsl"}
            onclick={() => (activeInspectorTab = "dsl")}
            data-testid="vbi-inspector-tab-dsl"
          >
            Zod-Validated VBIChartDSL
          </button>
        </div>
        {#if renderInfo}
          <span class="text-[10px] font-mono text-fg-muted">
            renderer={renderInfo.rendererKind} · rows={renderInfo.rowCount}
          </span>
        {/if}
      </div>

      {#if activeInspectorTab === "sql"}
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
            Add at least one dimension or measure to inspect the compiled DuckDB
            SQL.
          </div>
        {/if}
      {:else}
        <pre
          class="max-h-56 overflow-auto rounded border border-border bg-surface-card p-2.5 text-[11px] font-mono text-fg-primary leading-relaxed"
          data-testid="vbi-dsl-json">{serializedDsl}</pre>
      {/if}
    </div>
  {/if}
</div>
