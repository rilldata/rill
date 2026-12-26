<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import DashboardMetricsDraggableList from "@rilldata/web-common/components/menu/DashboardMetricsDraggableList.svelte";
  import CreateEphemeralMeasureButton from "@rilldata/web-common/features/dashboards/ephemeral-measures/CreateEphemeralMeasureButton.svelte";
  import { ephemeralMeasureDialog } from "@rilldata/web-common/features/dashboards/ephemeral-measures/dialog-store";
  import { ephemeralMeasureNameSet } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import {
    precisionStateFor,
    requestExactNames,
  } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import { exploreExactSurface } from "@rilldata/web-common/features/dashboards/exact-measures/explore-surfaces";
  import ReplacePivotDialog from "@rilldata/web-common/features/dashboards/pivot/ReplacePivotDialog.svelte";
  import { splitPivotChips } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
  import {
    PivotChipType,
    type PivotChipData,
  } from "@rilldata/web-common/features/dashboards/pivot/types";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
  import {
    metricsExplorerStore,
    useExploreState,
  } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
  import AggregationGrainSelector from "@rilldata/web-common/features/dashboards/time-controls/AggregationGrainSelector.svelte";
  import ChartTypeSelector from "@rilldata/web-common/features/dashboards/time-dimension-details/charts/ChartTypeSelector.svelte";
  import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
  import BackToExplore from "@rilldata/web-common/features/dashboards/time-series/BackToExplore.svelte";
  import ChartSettingsMenu from "@rilldata/web-common/features/dashboards/time-series/ChartSettingsMenu.svelte";
  import { measureSelection } from "@rilldata/web-common/features/dashboards/time-series/measure-selection/measure-selection.ts";
  import { EntityStatus } from "@rilldata/web-common/features/entity-management/types";
  import { useExploreValidSpec } from "@rilldata/web-common/features/explores/selectors";
  import { type AvailableTimeGrain } from "@rilldata/web-common/lib/time/types";
  import { type MetricsViewSpecMeasure } from "@rilldata/web-common/runtime-client/gen/index.schemas";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { Button } from "../../../components/button";
  import Pivot from "../../../components/icons/Pivot.svelte";
  import { TIME_GRAIN } from "../../../lib/time/config";
  import { DashboardState_ActivePage } from "../../../proto/gen/rill/ui/v1/dashboard_pb";
  import Spinner from "../../entity-management/Spinner.svelte";
  import MeasureBigNumber from "../big-number/MeasureBigNumber.svelte";
  import ChartInteractions from "./ChartInteractions.svelte";
  import { resolveEffectiveChartType } from "./measure-chart/chart-series";
  import MeasureChart from "./measure-chart/MeasureChart.svelte";
  import MeasureChartXAxis from "./measure-chart/MeasureChartXAxis.svelte";
  import { ScrubController } from "./measure-chart/ScrubController";
  import ThreeDot from "@rilldata/web-common/components/icons/ThreeDot.svelte";
  import ScreenshotContainer from "@rilldata/web-common/features/dashboards/time-series/ScreenshotContainer.svelte";
  import { DimensionFilterManager } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterManager.svelte.ts";

  // Singleton scrub controller — shared across all charts
  const scrubController = new ScrubController();

  let {
    exploreName,
    hideStartPivotButton = false,
    tddChartHeight = 245,
  }: {
    exploreName: string;
    hideStartPivotButton?: boolean;
    // Height of the expanded chart in the Time Dimension Detail view, controlled
    // by the resizable divider between the timeseries and the detail table.
    tddChartHeight?: number;
  } = $props();

  const StateManagers = getStateManagers();

  const {
    metricsViewName,
    dashboardStore,
    selectors: {
      measures: { allMeasures, visibleMeasures, getMeasureByName },
      tags: { measureTagIndex },
      exactMeasures: { exactMeasureContext },
    },
    actions: {
      measures: { setMeasureVisibility },
      exactMeasures: { toggleExactMeasure },
    },
    expressionFilterManager,
    timeFilterManager,
    dashboardConfigProvider,
  } = StateManagers;

  let where = $derived(
    expressionFilterManager.exprByMetricsView[$metricsViewName],
  );

  let {
    timeGrain,
    timeDimension: selectedTimeDimension,

    interval,
    showComparison,

    timeStart,
    timeEnd,
    comparisonTimeStart,
    comparisonTimeEnd,

    ready: chartReady,
  } = $derived(timeFilterManager);
  let timeDimension = $derived(
    selectedTimeDimension ??
      dashboardConfigProvider.metricsViewsProvider.specs[$metricsViewName]
        ?.timeDimension,
  );

  let connectNulls = $state(true);

  const client = useRuntimeClient();

  let { selectedTimezone } = $derived($dashboardStore);

  let exploreState = $derived(useExploreState(exploreName));

  let activePage = $derived($exploreState?.activePage);
  let showTimeDimensionDetail = $derived(
    Boolean(activePage === DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL),
  );
  let expandedMeasureName = $derived($exploreState?.tdd?.expandedMeasureName);

  // The big numbers and their charts are one surface: a click applies to this
  // row only. On the Time Dimension Detail page the chart, totals and table
  // form one surface instead, controlled by the chip in the page's header.
  const measuresSurface = $derived(
    showTimeDimensionDetail
      ? exploreExactSurface.tdd
      : exploreExactSurface.measures,
  );

  // Measures that are requested with `exact: true`: the surface's selection.
  const exactContext = $derived($exactMeasureContext(measuresSurface));
  const exactRequestNames = $derived(
    requestExactNames(
      $visibleMeasures.map((measure) => measure.name ?? ""),
      exactContext,
    ),
  );

  let comparisonDimension = $derived(
    $exploreState?.selectedComparisonDimension,
  );
  let tddChartType = $derived($exploreState?.tdd?.chartType);
  let dynamicYAxisScale = $derived($exploreState?.dynamicYAxisScale ?? false);

  $effect(() => measureSelection.setZone(selectedTimezone));
  // Clears the selection when the resolved interval changes rather than on every time range apply,
  // so changes like toggling the comparison keep it.
  // Compared by value, since re-resolving the same range creates a new interval.
  // TODO: only clear when the selection falls outside the new interval.
  let intervalKey = $derived(interval?.toISO());
  let previousIntervalKey: string | undefined;
  $effect(() => {
    if (
      previousIntervalKey !== undefined &&
      intervalKey !== previousIntervalKey
    )
      measureSelection.clear();
    previousIntervalKey = intervalKey;
  });
  $effect(() => {
    if (timeGrain) measureSelection.setTimeGrain(timeGrain);
  });

  let managerForCompareDimension = $derived.by(() => {
    const manager = comparisonDimension
      ? expressionFilterManager.filterManagersMap[comparisonDimension]
      : undefined;
    return manager && manager instanceof DimensionFilterManager
      ? manager
      : undefined;
  });
  let includedValuesForDimension = $derived(
    managerForCompareDimension && !managerForCompareDimension.exclude
      ? managerForCompareDimension.selectedValues
      : [],
  );
  let chartDimensionValues = $derived(
    includedValuesForDimension.slice(0, showTimeDimensionDetail ? 11 : 7) as (
      | string
      | null
    )[],
  );

  let expandedMeasure = $derived($getMeasureByName(expandedMeasureName));
  let renderedMeasures: MetricsViewSpecMeasure[] = $derived(
    showTimeDimensionDetail && expandedMeasure
      ? [expandedMeasure]
      : $visibleMeasures,
  );
  // Adaptive resolves once from all of the explore's measures, not only the visible ones,
  // so every chart shares one type whichever measures are shown, on the Time Dimension Detail page too.
  let effectiveChartType = $derived(
    resolveEffectiveChartType(
      tddChartType ?? TDDChart.DEFAULT,
      !!comparisonDimension && chartDimensionValues.length > 0,
      $allMeasures,
      $dashboardStore?.ephemeralMeasures,
    ),
  );

  let visibleMeasureNames = $derived(
    $visibleMeasures.map(({ name }) => name).filter(isDefined),
  );
  let allMeasureNames = $derived(
    $allMeasures.map(({ name }) => name).filter(isDefined),
  );

  function openEphemeralMeasureEditor(name: string) {
    const def = $dashboardStore?.ephemeralMeasures?.find(
      (d) => d.name === name,
    );
    if (def) ephemeralMeasureDialog.set({ def });
  }
  function isDefined(value: string | undefined): value is string {
    return value !== undefined;
  }

  let chartMetricsViewName = $derived($metricsViewName);

  // Check if annotations are enabled for this explore
  let exploreValidSpec = $derived(useExploreValidSpec(client, exploreName));
  let annotationsEnabled = $derived(
    !!$exploreValidSpec.data?.metricsView?.annotations?.length,
  );

  let screenshotDialogOpen = $state(false);
  let screenshotDialogMeasure = $state<MetricsViewSpecMeasure | undefined>(
    undefined,
  );

  let showReplacePivotModal = $state(false);
  function startPivotForTimeseries() {
    const pivot = $exploreState?.pivot;
    if (!pivot) return;
    const pivotColumns = splitPivotChips(pivot.columns);
    if (
      pivot.rows.length ||
      pivotColumns.measure.length ||
      pivotColumns.dimension.length
    ) {
      showReplacePivotModal = true;
    } else {
      createPivot();
    }
  }

  function getTimeDimension() {
    return {
      id: timeGrain,
      title: TIME_GRAIN[timeGrain as AvailableTimeGrain]?.label,
      type: PivotChipType.Time,
    } as PivotChipData;
  }

  function createPivot() {
    showReplacePivotModal = false;
    const measures = renderedMeasures
      .filter((m) => m.name !== undefined)
      .map((m) => ({
        id: m.name as string,
        title: m.displayName || (m.name as string),
        type: PivotChipType.Measure,
      }));
    metricsExplorerStore.createPivot(
      exploreName,
      [getTimeDimension()],
      measures,
    );
  }

  function maybeClearMeasureSelection() {
    if (!measureSelection.isRangeSelection()) {
      measureSelection.clear();
    }
  }

  function openScreenshotDialog(measure: MetricsViewSpecMeasure) {
    screenshotDialogMeasure = measure;
    screenshotDialogOpen = true;
  }
</script>

<svelte:window onclick={maybeClearMeasureSelection} />

<div class="max-w-full h-fit flex flex-col max-h-full pr-2">
  <div class="flex items-center gap-x-1 px-2.5">
    {#if showTimeDimensionDetail}
      <div class="flex justify-between w-full items-center py-2">
        <BackToExplore />
        <div class="flex items-center mr-4 gap-x-1">
          <ChartTypeSelector
            hasComparison={Boolean(includedValuesForDimension.length)}
            {exploreName}
            chartType={tddChartType}
          />
          <ChartSettingsMenu
            bind:connectNulls
            {dynamicYAxisScale}
            showChartTypeSelector={false}
            onDynamicYAxisScaleChange={(v) =>
              metricsExplorerStore.setDynamicYAxisScale(exploreName, v)}
          />
        </div>
      </div>
    {:else}
      <DashboardMetricsDraggableList
        type="measure"
        onSelectedChange={(items) =>
          setMeasureVisibility(items, allMeasureNames)}
        allItems={$allMeasures}
        tagIndex={$measureTagIndex}
        selectedItems={visibleMeasureNames}
        ephemeralNames={ephemeralMeasureNameSet(
          $dashboardStore?.ephemeralMeasures,
        )}
        onEditEphemeral={openEphemeralMeasureEditor}
      >
        <!-- display: contents lets the button and its limit note join the
             menu's search row. -->
        {#snippet action(close)}
          <div class="contents">
            <CreateEphemeralMeasureButton
              count={$dashboardStore?.ephemeralMeasures?.length ?? 0}
              onOpen={close}
            />
          </div>
        {/snippet}
      </DashboardMetricsDraggableList>

      {#if timeGrain}
        <AggregationGrainSelector {timeFilterManager} />
      {/if}

      <ChartSettingsMenu
        bind:connectNulls
        {dynamicYAxisScale}
        {exploreName}
        chartType={tddChartType}
        hasComparison={Boolean(includedValuesForDimension.length)}
        onChartTypeChange={(type) =>
          metricsExplorerStore.setTDDChartType(exploreName, type)}
        onDynamicYAxisScaleChange={(v) =>
          metricsExplorerStore.setDynamicYAxisScale(exploreName, v)}
      />

      {#if !hideStartPivotButton}
        <div class="grow"></div>
        <Button
          type="toolbar"
          dataAttributes={{ "data-ai-action": "dashboard.start-pivot" }}
          onClick={() => {
            startPivotForTimeseries();
          }}
        >
          <Pivot size="16px" />
          {m.dashboard_start_pivot()}
        </Button>
      {/if}
    {/if}
  </div>

  {#if renderedMeasures}
    <div
      class:pb-4={!showTimeDimensionDetail}
      class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 overflow-y-scroll h-full max-h-fit"
    >
      {#if timeGrain}
        <div
          class="sticky top-0 z-10 bg-surface-background col-span-2 grid grid-cols-subgrid"
        >
          <div></div>
          <!-- min-w-0 lets the 1fr track follow the resizable panel width instead of
               being propped open by the chart's intrinsic size (see the chart cell below) -->
          <div class="relative min-w-0" data-dashboard-shortcut-context="chart">
            <MeasureChartXAxis {interval} timeGranularity={timeGrain} />
            <ChartInteractions />
          </div>
        </div>
      {/if}

      {#each renderedMeasures as measure (measure.name)}
        {@const measureName = measure.name ?? ""}
        {@const exact = exactRequestNames.has(measureName)}
        <MeasureBigNumber
          {measure}
          ephemeralMeasures={$dashboardStore.ephemeralMeasures}
          {exact}
          precision={precisionStateFor(measureName, exactContext)}
          onToggleExact={() => toggleExactMeasure(measuresSurface, measureName)}
          isMeasureExpanded={showTimeDimensionDetail}
          {showComparison}
          metricsViewName={chartMetricsViewName}
          {where}
          {timeDimension}
          {timeStart}
          {timeEnd}
          {comparisonTimeStart}
          {comparisonTimeEnd}
          ready={chartReady}
        />

        {#if timeGrain && timeDimension}
          <!-- min-w-0 is required for the Vega-rendered chart types: their canvas has an
               intrinsic pixel width, which would otherwise become the 1fr track's minimum
               size and stop the column from shrinking when the divider is dragged in. -->
          <div class="relative min-w-0">
            <MeasureChart
              {measure}
              {expressionFilterManager}
              {timeFilterManager}
              ephemeralMeasures={$dashboardStore.ephemeralMeasures}
              {exact}
              {scrubController}
              {connectNulls}
              tddChartType={effectiveChartType}
              metricsViewName={chartMetricsViewName}
              {timeDimension}
              {comparisonDimension}
              dimensionValues={chartDimensionValues}
              {annotationsEnabled}
              {showTimeDimensionDetail}
              {tddChartHeight}
              dynamicYAxis={dynamicYAxisScale}
            />

            <DropdownMenu.Root>
              <DropdownMenu.Trigger class="absolute right-2 -top-2">
                <ThreeDot />
              </DropdownMenu.Trigger>
              <DropdownMenu.Content align="end">
                <DropdownMenu.Item
                  onclick={() => openScreenshotDialog(measure)}
                >
                  {m.dashboard_download_as_png()}
                </DropdownMenu.Item>
              </DropdownMenu.Content>
            </DropdownMenu.Root>
          </div>
        {:else}
          <div class="flex items-center justify-center w-24">
            <Spinner status={EntityStatus.Running} />
          </div>
        {/if}
      {/each}
    </div>
  {/if}
</div>

<ReplacePivotDialog
  open={showReplacePivotModal}
  onCancel={() => {
    showReplacePivotModal = false;
  }}
  onReplace={createPivot}
/>

{#if screenshotDialogMeasure}
  <ScreenshotContainer
    bind:open={screenshotDialogOpen}
    measure={screenshotDialogMeasure}
    ephemeralMeasures={$dashboardStore.ephemeralMeasures}
    metricsViewName={chartMetricsViewName}
    {expressionFilterManager}
    {timeFilterManager}
    tddChartType={effectiveChartType}
    {timeDimension}
    {comparisonDimension}
    dimensionValues={chartDimensionValues}
    {showTimeDimensionDetail}
    dynamicYAxis={dynamicYAxisScale}
    {connectNulls}
  />
{/if}
