<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import {
    canExportPivot,
    getPivotExportQuery,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-export.ts";
  import { splitPivotChips } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils.ts";
  import PivotError from "@rilldata/web-common/features/dashboards/pivot/PivotError.svelte";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
  import ExportMenu from "@rilldata/web-common/features/exports/ExportMenu.svelte";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import { dynamicHeight } from "@rilldata/web-common/layout/layout-settings.ts";
  import Resizer from "@rilldata/web-common/layout/Resizer.svelte";
  import {
    DEFAULT_PIVOT_SIDEBAR_WIDTH,
    DEFAULT_PIVOT_SIDEBAR_WIDTH_NO_TAGS,
    MAX_PIVOT_SIDEBAR_WIDTH,
    MIN_PIVOT_SIDEBAR_WIDTH,
    pivotSidebarWidth,
  } from "@rilldata/web-common/features/dashboards/workspace/dashboard-layout-store";
  import { derived, toStore } from "svelte/store";
  import { slide } from "svelte/transition";
  import { ephemeralMeasureDialog } from "../ephemeral-measures/dialog-store";
  import {
    precisionStateFor,
    type PrecisionChipProps,
  } from "../exact-measures/exact-measures";
  import { exploreExactSurface } from "../exact-measures/explore-surfaces";
  import { getPivotConfig } from "./pivot-data-config";
  import { usePivotForExplore } from "./pivot-data-store";
  import { getRowExpansion } from "./pivot-expand-level";
  import { getMeasureRowCount } from "./pivot-row-levels";
  import PivotColumnTruncationNotice from "./PivotColumnTruncationNotice.svelte";
  import PivotEmpty from "./PivotEmpty.svelte";
  import PivotHeader from "./PivotHeader.svelte";
  import type { PivotChipData } from "./types";
  import PivotSidebar from "./PivotSidebar.svelte";
  import PivotTable from "./PivotTable.svelte";
  import PivotToolbar from "./PivotToolbar.svelte";

  export let isEmbedded: boolean = false;

  const stateManagers = getStateManagers();
  const {
    exploreName,
    dashboardStore,
    validSpecStore,
    selectors: {
      pivot: { rows, columns, isFlat, measures, dimensions },
      tags: { combinedTagIndex, dimensionTagIndex, measureTagIndex },
      measures: { measureLabel },
      exactMeasures: { exactMeasureContext },
    },
    actions: {
      exactMeasures: { toggleExactMeasure },
    },
    timeRangeSummaryStore,
    timeFilterManager,
    dashboardConfigProvider: { metricsViewsProvider },
  } = stateManagers;

  const { exports } = featureFlags;

  // Rune state, which this component can only follow through a store.
  const timeControlsForPillActions = toStore(() => ({
    timeStart: timeFilterManager.timeStart,
    timeEnd: timeFilterManager.timeEnd,
    minTimeGrain: metricsViewsProvider.largestMinTimeGrain,
    availableTimeGrains: metricsViewsProvider.availableTimeGrains,

    intervalError: timeFilterManager.interval
      ? undefined
      : timeFilterManager.intervalError,
  }));

  $: exploreHasTimeDimension = !!$timeRangeSummaryStore.data;

  const { cloudDataViewer, readOnly } = featureFlags;

  $: isRillDeveloper = $readOnly === false;
  $: canShowDataViewer = Boolean($cloudDataViewer || isRillDeveloper);

  const pivotExploreState = derived(dashboardStore, (dashboard) => {
    return dashboard?.pivot;
  });

  let showPanels = true;
  let pivotTable: PivotTable | undefined;

  $: pivotDataStore = usePivotForExplore(stateManagers);
  $: pivotConfig = getPivotConfig(stateManagers);

  $: ({ isFetching, assembled, columnTruncation } = $pivotDataStore);
  // Loaded groups the expand level would open but its row budget left closed.
  $: closedByBudget =
    !!$pivotConfig.pivot.expandLevel &&
    getRowExpansion(
      $pivotConfig.pivot,
      $pivotConfig.rowDimensionNames,
      $pivotDataStore.data ?? [],
      { measureRows: getMeasureRowCount($pivotConfig) },
    ).closedByBudget;

  // Precision chip of a measure column header; undefined when the measure has no exact variant.
  $: precisionFor = (measureName: string): PrecisionChipProps | undefined => {
    const state = precisionStateFor(
      measureName,
      $exactMeasureContext(exploreExactSurface.pivot),
    );
    if (!state) return undefined;
    return {
      state,
      measureLabel: $measureLabel(measureName),
      loading: state !== "approx" && isFetching,
      onToggle: () =>
        toggleExactMeasure(exploreExactSurface.pivot, measureName),
    };
  };

  // Build a description lookup from the metricsView so pivot chips get
  // descriptions even when the metricsView loads after the pivot state
  // is deserialized (e.g. public URL first load).
  $: descriptionMap = new Map<string, string | undefined>([
    ...($validSpecStore.data?.metricsView?.dimensions ?? []).map(
      (d) => [d.name, d.description] as [string, string | undefined],
    ),
    ...($validSpecStore.data?.metricsView?.measures ?? []).map(
      (m) => [m.name, m.description] as [string, string | undefined],
    ),
  ]);

  function enrichDescriptions(chips: PivotChipData[]): PivotChipData[] {
    return chips.map((chip) => {
      if (chip.description) return chip;
      const desc = descriptionMap.get(chip.id);
      return desc ? { ...chip, description: desc } : chip;
    });
  }

  $: lowerIsBetterMap = Object.fromEntries(
    ($validSpecStore.data?.metricsView?.measures ?? []).map((m) => [
      m.name as string,
      m.lowerIsBetter ?? false,
    ]),
  );

  $: enrichedPivotState = {
    ...$dashboardStore.pivot,
    rows: enrichDescriptions($dashboardStore.pivot.rows),
    columns: enrichDescriptions($dashboardStore.pivot.columns),
  };

  $: hasColumnAndNoMeasure =
    $columns.dimension.length > 0 &&
    $columns.measure.length === 0 &&
    splitPivotChips($rows).measure.length === 0;

  $: canExport = canExportPivot($rows, $columns, $isFlat);

  function removeActiveCell() {
    if (!$dashboardStore.pivot.activeCell) return;
    metricsExplorerStore.removePivotActiveCell($exploreName);
  }

  $: widthScopeKey = `explore:${$exploreName}`;

  // Until the user explicitly drags the divider (stored width is null), fall
  // back to the legacy tag-aware default (240px without tags, 400px with).
  $: pivotHasTags = ($combinedTagIndex?.tags?.length ?? 0) > 0;
  $: sidebarWidth =
    $pivotSidebarWidth ??
    (pivotHasTags
      ? DEFAULT_PIVOT_SIDEBAR_WIDTH
      : DEFAULT_PIVOT_SIDEBAR_WIDTH_NO_TAGS);

  $: errors = ($pivotDataStore?.error ?? []).concat(
    $timeControlsForPillActions.intervalError
      ? [
          // TODO: add a global error type and add mapping for orval query errors to this.
          {
            message: $timeControlsForPillActions.intervalError,
            statusCode: null,
          },
        ]
      : [],
  );
</script>

<div class="layout" class:h-full={!$dynamicHeight}>
  {#if showPanels}
    <div
      class="sidebar-pane"
      style="width: {sidebarWidth}px"
      transition:slide={{ axis: "x" }}
    >
      <Resizer
        direction="EW"
        side="right"
        min={MIN_PIVOT_SIDEBAR_WIDTH}
        max={MAX_PIVOT_SIDEBAR_WIDTH}
        basis={0}
        dimension={sidebarWidth}
        onUpdate={(d) => pivotSidebarWidth.set(d === 0 ? null : d)}
      />
      <PivotSidebar
        pivotState={enrichedPivotState}
        measures={$measures}
        dimensions={$dimensions}
        combinedTagIndex={$combinedTagIndex}
        dimensionTagIndex={$dimensionTagIndex}
        measureTagIndex={$measureTagIndex}
        setRows={(rows) =>
          metricsExplorerStore.setPivotRows($exploreName, rows)}
        setColumns={(columns) =>
          metricsExplorerStore.setPivotColumns($exploreName, columns)}
        timeControlsForPillActions={$timeControlsForPillActions}
      />
    </div>
  {/if}
  <div
    class="flex flex-col overflow-hidden"
    class:w-full={$dynamicHeight}
    class:size-full={!$dynamicHeight}
  >
    {#if showPanels}
      <PivotHeader
        pivotState={enrichedPivotState}
        setRows={(rows) =>
          metricsExplorerStore.setPivotRows($exploreName, rows)}
        setColumns={(columns) =>
          metricsExplorerStore.setPivotColumns($exploreName, columns)}
        setMeasuresOnRows={(onRows) =>
          metricsExplorerStore.setPivotMeasuresOnRows($exploreName, onRows)}
        setTimeColumnOrder={(order) =>
          metricsExplorerStore.setPivotTimeColumnOrder($exploreName, order)}
        setMeasureFormatting={(measureName, fmt) =>
          metricsExplorerStore.setPivotMeasureFormatting(
            $exploreName,
            measureName,
            fmt,
          )}
        {lowerIsBetterMap}
        ephemeralMeasures={$dashboardStore.ephemeralMeasures}
        onEditEphemeralMeasure={(id) => {
          const def = $dashboardStore.ephemeralMeasures?.find(
            (d) => d.name === id,
          );
          if (def) ephemeralMeasureDialog.set({ def });
        }}
        onDeleteEphemeralMeasure={(id) =>
          metricsExplorerStore.removeEphemeralMeasure(
            $exploreName,
            id,
            $validSpecStore.data?.explore,
          )}
      />
    {/if}
    <div
      class="content"
      class:size-full={!$dynamicHeight}
      role="presentation"
      onmousedown={(e) => {
        if (e.target === e.currentTarget) removeActiveCell();
      }}
    >
      <PivotToolbar
        pivotState={enrichedPivotState}
        setTableMode={(tableMode) =>
          metricsExplorerStore.setPivotFlat($exploreName, tableMode === "flat")}
        setRowLimit={(limit) =>
          metricsExplorerStore.setPivotRowLimit($exploreName, limit)}
        setShowTotals={(totals) =>
          metricsExplorerStore.setPivotTotals(
            $exploreName,
            totals.showTotalsColumn,
            totals.showTotalsRow,
            totals.totalsRowPosition,
          )}
        setTotalsRowPosition={(position) =>
          metricsExplorerStore.setPivotTotalsRowPosition(
            $exploreName,
            position,
          )}
        setExpandLevel={(level) =>
          metricsExplorerStore.setPivotExpandLevel($exploreName, level)}
        {closedByBudget}
        fitToWidth={() => pivotTable?.fitColumnsToWidth()}
        canFitToWidth={assembled && !!pivotTable}
        {isFetching}
        bind:showPanels
      >
        {#snippet exportMenu()}
          {#if $exports}
            <ExportMenu
              label={m.dashboard_export_pivot_data()}
              disabled={!canExport}
              includeScheduledReport={exploreHasTimeDimension}
              getQuery={(isScheduled) =>
                getPivotExportQuery(stateManagers, isScheduled)}
              exploreName={$exploreName}
            />
          {/if}
        {/snippet}
      </PivotToolbar>

      {#if errors.length}
        <PivotError {errors} />
      {:else if !$pivotDataStore?.data || $pivotDataStore?.data?.length === 0}
        <PivotEmpty
          {assembled}
          {isFetching}
          {hasColumnAndNoMeasure}
          {isEmbedded}
        />
      {:else}
        {#if columnTruncation}
          <PivotColumnTruncationNotice {columnTruncation} />
        {/if}
        <PivotTable
          bind:this={pivotTable}
          {widthScopeKey}
          {pivotDataStore}
          overscan={60}
          config={pivotConfig}
          pivotState={pivotExploreState}
          {precisionFor}
          setPivotExpanded={(expanded) =>
            metricsExplorerStore.setPivotExpanded($exploreName, expanded)}
          setPivotSort={(sorting) =>
            metricsExplorerStore.setPivotSort($exploreName, sorting)}
          setPivotRowPage={(page) =>
            metricsExplorerStore.setPivotRowPage($exploreName, page)}
          {canShowDataViewer}
          setPivotActiveCell={(rowId, columnId) =>
            metricsExplorerStore.setPivotActiveCell(
              $exploreName,
              rowId,
              columnId,
            )}
          setPivotOutermostRowLimit={(limit) =>
            metricsExplorerStore.setPivotOutermostRowLimit($exploreName, limit)}
          setPivotRowLimitForExpanded={(expandIndex, limit) =>
            metricsExplorerStore.setPivotRowLimitForExpandedRow(
              $exploreName,
              expandIndex,
              limit,
            )}
        />
      {/if}
    </div>
  </div>
</div>

<style lang="postcss">
  .layout {
    @apply flex box-border overflow-hidden size-full;
  }

  .sidebar-pane {
    @apply relative flex-none h-full;
  }

  .content {
    @apply flex w-full flex-col bg-surface-subtle overflow-hidden;
    @apply p-2 gap-y-2;
  }
</style>
