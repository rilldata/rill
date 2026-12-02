<script lang="ts">
  import { ephemeralSpecsToDefs } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
  import { appendEphemeralSpecMeasures } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import {
    canvasExactMeasureContext,
    canvasExactSurface,
  } from "@rilldata/web-common/features/canvas/components/exact-measures";
  import type { LeaderboardComponent } from "@rilldata/web-common/features/canvas/components/leaderboard";
  import { validateLeaderboardSchema } from "@rilldata/web-common/features/canvas/components/leaderboard/selector";
  import { getCanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
  import ComponentError from "@rilldata/web-common/features/components/ComponentError.svelte";
  import {
    COMPARISON_COLUMN_WIDTH,
    DEFAULT_COLUMN_WIDTH,
    deltaColumn,
    valueColumn,
  } from "@rilldata/web-common/features/dashboards/leaderboard/leaderboard-widths";
  import Leaderboard from "@rilldata/web-common/features/dashboards/leaderboard/Leaderboard.svelte";
  import { SortDirection } from "@rilldata/web-common/features/dashboards/proto-state/derived-types";
  import { selectedDimensionValues } from "@rilldata/web-common/features/dashboards/state-managers/selectors/dimension-filters";
  import { dedupe } from "@rilldata/web-common/lib/arrayUtils";
  import { createMeasureValueFormatter } from "@rilldata/web-common/lib/number-formatting/format-measure-value";
  import { V1Operation } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { derived } from "svelte/store";
  import type { LeaderboardItemData } from "@rilldata/web-common/features/dashboards/leaderboard/leaderboard-utils";
  import ComponentHeader from "../../ComponentHeader.svelte";
  import {
    getDimensionColumnWidth,
    LEADERBOARD_WRAPPER_PADDING,
    MIN_DIMENSION_COLUMN_WIDTH,
  } from "./util";

  let { component }: { component: LeaderboardComponent } = $props();

  const runtimeClient = useRuntimeClient();
  const { instanceId } = runtimeClient;

  let leaderboardWrapperWidth = $state(0);

  // The rows each dimension's leaderboard shows, for the workbook export; see
  // BaseCanvasComponent.exportPayload.
  let exportRows = $state<Record<string, LeaderboardItemData[]>>({});

  let specStore = $derived(component.viewSpecStore);
  let timeAndFilterStore = $derived(component.timeAndFilterStore);
  let leaderboardState = $derived(component.leaderboardState);
  let toggleSort = $derived(component.toggleSort);
  let dataEnabled = $derived(component.dataEnabled);
  let textScale = $derived(component.textScale);

  let leaderboardProperties = $derived($specStore);

  let store = $derived(getCanvasStore(component.parent.name, instanceId));
  let metricsViewSelectors = $derived(store.canvasEntity.metricsView);
  let expressionFilterManager = $derived(
    store.canvasEntity.expressionFilterManager,
  );

  let metricsViewName = $derived(leaderboardProperties.metrics_view);
  let leaderboardMeasureNames = $derived(leaderboardProperties.measures ?? []);
  // The YAML can list a dimension twice, and the leaderboards are keyed by dimension name.
  let dimensionNames = $derived(dedupe(leaderboardProperties.dimensions ?? []));
  let numRows = $derived(leaderboardProperties.num_rows ?? 7);

  let metricsViewQuery = $derived(
    metricsViewSelectors.getMetricsViewFromName(metricsViewName),
  );

  let schema = $derived(
    validateLeaderboardSchema(leaderboardProperties, $metricsViewQuery),
  );

  let showTimeComparison = $derived($timeAndFilterStore.showTimeComparison);
  let comparisonTimeRange = $derived($timeAndFilterStore.comparisonTimeRange);
  let timeRange = $derived($timeAndFilterStore.timeRange);

  let whereFilter = $derived($timeAndFilterStore.where);

  // Whether the filter in charge of a dimension excludes its values: a viewer control that is
  // set for it replaces the filter bar's filter for this widget.
  let controls = $derived(component.controls);
  function excludesValues(dimensionName: string): boolean {
    const control = $controls.find(
      (c) => c.control.target === dimensionName && c.filter,
    );
    if (control?.filter) {
      return control.filter.expr.cond?.op === V1Operation.OPERATION_NIN;
    }
    return (
      expressionFilterManager.sortedFilterManagers.dimensions.find(
        (dfm) => dfm.name === dimensionName,
      )?.exclude ?? false
    );
  }

  let allDimensions = $derived(
    metricsViewSelectors.getDimensionsForMetricView(metricsViewName),
  );
  let allMeasures = $derived(
    metricsViewSelectors.getMeasuresForMetricView(metricsViewName),
  );

  let visibleDimensions = $derived(
    dimensionNames
      .map((name) =>
        $allDimensions.find((d) => (d.name || (d.column as string)) === name),
      )
      .filter((d) => d !== undefined),
  );

  let ephemeralMeasures = $derived(
    ephemeralSpecsToDefs(leaderboardProperties.adhoc_measures),
  );
  let allMeasuresWithEphemeral = $derived(
    appendEphemeralSpecMeasures($allMeasures, ephemeralMeasures),
  );

  // Exact measures: each leaderboard of the component is its own surface, so a
  // click only re-runs that leaderboard's queries.
  let exactContextsStore = $derived(
    derived(
      visibleDimensions.map((dimension) =>
        canvasExactMeasureContext(
          store.canvasEntity,
          canvasExactSurface(component.id, dimension.name ?? ""),
          metricsViewName,
        ),
      ),
      (contexts) =>
        new Map(
          visibleDimensions.map((dimension, i) => [
            dimension.name ?? "",
            contexts[i],
          ]),
        ),
    ),
  );

  let visibleMeasures = $derived(
    leaderboardMeasureNames
      .map((lm) => allMeasuresWithEphemeral.find((m) => m.name === lm))
      .filter((m) => m !== undefined),
  );

  let measureFormatters = $derived(
    Object.fromEntries(
      visibleMeasures.map((m) => [
        m.name,
        createMeasureValueFormatter<null | undefined>(m),
      ]),
    ),
  );

  let measureTooltipFormatters = $derived(
    Object.fromEntries(
      visibleMeasures.map((m) => [
        m.name,
        createMeasureValueFormatter<null | undefined>(m, "tooltip"),
      ]),
    ),
  );

  // The column widths scale with the text, as in `Leaderboard`: the value and
  // delta columns are measured from their content, from a scaled default up.
  let comparisonColumnWidth = $derived(COMPARISON_COLUMN_WIDTH * $textScale);
  let valueColumnWidth = $derived(
    Math.max($valueColumn, DEFAULT_COLUMN_WIDTH * $textScale),
  );
  let deltaColumnWidth = $derived(
    Math.max($deltaColumn, comparisonColumnWidth),
  );

  let totalContextWidth = $derived(
    leaderboardMeasureNames.reduce(
      (sum, measureName) =>
        sum +
        valueColumnWidth +
        (showTimeComparison ? deltaColumnWidth + comparisonColumnWidth : 0) +
        (isValidPercentOfTotal(measureName) ? comparisonColumnWidth : 0),
      0,
    ),
  );

  let dimensionColumnWidth = $derived(
    getDimensionColumnWidth(leaderboardWrapperWidth, totalContextWidth),
  );

  let estimatedTableWidth = $derived(
    MIN_DIMENSION_COLUMN_WIDTH + totalContextWidth,
  );

  let filters = $derived({
    time_filters: leaderboardProperties.time_filters,
    dimension_filters: leaderboardProperties.dimension_filters,
  });

  let leaderboardSortByMeasureName = $derived(
    $leaderboardState.leaderboardSortByMeasureName,
  );
  let sortDirection = $derived($leaderboardState.sortDirection);
  let sortType = $derived($leaderboardState.sortType);

  $effect(() => {
    const tables = visibleDimensions
      .filter((dimension) => dimension.name && exportRows[dimension.name])
      .map((dimension) => ({
        dimension,
        measures: visibleMeasures,
        rows: exportRows[dimension.name!],
      }));
    component.exportPayload.set(
      schema.isValid && tables.length === visibleDimensions.length
        ? { kind: "leaderboard", tables }
        : undefined,
    );
  });

  // Reset column widths when the measures change. Uses `$effect.pre` so the reset
  // lands before the DOM update, keeping the width derivations above in sync for
  // the same render rather than one frame later.
  $effect.pre(() => {
    if (leaderboardMeasureNames) {
      valueColumn.reset();
      deltaColumn.reset();
    }
  });

  function isValidPercentOfTotal(measureName: string) {
    return (
      visibleMeasures.find((m) => m.name === measureName)
        ?.validPercentOfTotal ?? false
    );
  }
</script>

{#if schema.isValid}
  <ComponentHeader
    {component}
    title={leaderboardProperties.title}
    description={leaderboardProperties.description}
    showDescriptionAsTooltip={leaderboardProperties.show_description_as_tooltip}
    {filters}
  />

  <div
    class={[
      "h-fit p-0 grow relative",
      visibleDimensions.length === 1 && "!p-0",
    ]}
  >
    <span class="border-overlay"></span>
    <div
      class="grid-wrapper gap-px overflow-x-auto"
      style:grid-template-columns="repeat(auto-fit, minmax({estimatedTableWidth +
        LEADERBOARD_WRAPPER_PADDING}px, 1fr))"
    >
      {#each visibleDimensions as dimension (dimension.name)}
        {#if dimension.name}
          <div
            class="leaderboard-wrapper"
            bind:clientWidth={leaderboardWrapperWidth}
          >
            <Leaderboard
              leaderboardShowContextForAllMeasures
              timeControlsReady
              slice={numRows}
              visible={$dataEnabled}
              {isValidPercentOfTotal}
              {metricsViewName}
              leaderboardSortByMeasureName={leaderboardSortByMeasureName ??
                leaderboardMeasureNames[0]}
              leaderboardMeasures={visibleMeasures}
              {ephemeralMeasures}
              exactContext={$exactContextsStore.get(dimension.name ?? "")}
              onToggleExact={(measureName) =>
                store.canvasEntity.toggleExactMeasure(
                  canvasExactSurface(component.id, dimension.name ?? ""),
                  measureName,
                )}
              {whereFilter}
              tableWidth={dimensionColumnWidth + totalContextWidth}
              {dimensionColumnWidth}
              textScale={$textScale}
              sortedAscending={sortDirection === SortDirection.ASCENDING}
              {sortType}
              filterExcludeMode={excludesValues(dimension.name ?? "")}
              {timeRange}
              comparisonTimeRange={showTimeComparison
                ? comparisonTimeRange
                : undefined}
              {dimension}
              allowExpandTable={false}
              allowDimensionComparison={false}
              selectedValues={selectedDimensionValues(
                runtimeClient,
                [metricsViewName],
                whereFilter,
                dimension.name,
                timeRange.start,
                timeRange.end,
              )}
              isBeingCompared={false}
              formatters={measureFormatters}
              tooltipFormatters={measureTooltipFormatters}
              {toggleSort}
              onData={(rows: LeaderboardItemData[]) => {
                exportRows = { ...exportRows, [dimension.name!]: rows };
              }}
              toggleDimensionValueSelection={async (
                _1,
                value,
                _2,
                exclusive,
              ) => {
                component.dimensionFilterAction(
                  dimension.name!,
                  (dimensionManager) =>
                    dimensionManager.toggleValue(value, exclusive ?? false),
                );
              }}
              measureLabel={(measureName) =>
                visibleMeasures.find((m) => m.name === measureName)
                  ?.displayName || measureName}
            />
          </div>
        {/if}
      {/each}
    </div>
  </div>
{:else}
  <ComponentError error={schema.error} />
{/if}

<style lang="postcss">
  .grid-wrapper {
    @apply size-full grid;
    grid-auto-rows: auto;
  }

  /* The leaderboard's text inherits this size, which is the page's base size
     multiplied by the component's text size preset. */
  .leaderboard-wrapper {
    @apply relative p-4 pr-6 grid outline outline-1 outline-gray-200;
    font-size: calc(12px * var(--text-scale, 1));
  }

  .border-overlay {
    @apply absolute border-[12.5px] pointer-events-none border-surface-card size-full;
    z-index: 20;
  }

  @container component-container (inline-size < 440px) {
    .grid-wrapper {
      grid-template-columns: repeat(1, 1fr) !important;
    }
  }
</style>
