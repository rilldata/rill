<script lang="ts">
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import {
    applyExactMeasures,
    mapEphemeralMeasuresForRequest,
  } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import {
    precisionStateFor,
    requestExactNames,
    type ExactMeasureContext,
    type PrecisionChipProps,
  } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { DashboardState_LeaderboardSortType } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
  import type {
    MetricsViewSpecDimension,
    MetricsViewSpecMeasure,
    V1Expression,
    V1MetricsViewAggregationMeasure,
    V1TimeRange,
  } from "@rilldata/web-common/runtime-client";
  import {
    createQueryServiceMetricsViewAggregation,
    V1Operation,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { onMount } from "svelte";
  import {
    getComparisonRequestMeasures,
    getURIRequestMeasure,
  } from "../dashboard-utils";
  import { SortType } from "../proto-state/derived-types";
  import { getFiltersForOtherDimensions } from "../selectors";
  import { getMeasuresForDimensionOrLeaderboardDisplay } from "../state-managers/selectors/dashboard-queries";
  import type { selectedDimensionValues } from "../state-managers/selectors/dimension-filters";
  import {
    createAndExpression,
    createOrExpression,
    isExpressionUnsupported,
    sanitiseExpression,
  } from "../stores/filter-utils";
  import DelayedLoadingRows from "./DelayedLoadingRows.svelte";
  import LeaderboardHeader from "./LeaderboardHeader.svelte";
  import LeaderboardRow from "./LeaderboardRow.svelte";
  import {
    cleanUpComparisonValue,
    compareLeaderboardValues,
    getLeaderboardMaxValues,
    getSort,
    prepareLeaderboardItemData,
    type LeaderboardItemData,
  } from "./leaderboard-utils";
  import {
    COMPARISON_COLUMN_WIDTH,
    DEFAULT_COLUMN_WIDTH,
    deltaColumn,
    valueColumn,
  } from "./leaderboard-widths";

  const runtimeClient = useRuntimeClient();
  const gutterWidth = 24;

  export let dimension: MetricsViewSpecDimension;
  export let timeRange: V1TimeRange;
  export let comparisonTimeRange: V1TimeRange | undefined;
  export let selectedValues: ReturnType<typeof selectedDimensionValues>;
  export let whereFilter: V1Expression | undefined;
  export let leaderboardSortByMeasureName: string;
  export let leaderboardMeasures: MetricsViewSpecMeasure[];
  // ephemeral measure definitions; their names may appear in
  // leaderboardMeasures and are sent with an `expression` compute.
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;
  // Exact-measure context of the dashboard; undefined when the surface has no
  // exact variants (no chips, no `exact` flags).
  export let exactContext: ExactMeasureContext | undefined = undefined;
  export let onToggleExact: ((measureName: string) => void) | undefined =
    undefined;
  export let leaderboardShowContextForAllMeasures: boolean;
  export let metricsViewName: string;
  export let sortType: SortType;
  export let slice = 7;
  export let tableWidth: number;
  export let sortedAscending: boolean;
  export let timeControlsReady: boolean;
  export let dimensionColumnWidth: number;
  export let filterExcludeMode: boolean;
  export let isBeingCompared: boolean;
  export let parentElement: HTMLElement | undefined = undefined;
  export let allowExpandTable = true;
  export let allowDimensionComparison = true;
  export let visible = false;
  export let formatters: Record<
    string,
    (value: number | string | null | undefined) => string | null | undefined
  >;
  export let tooltipFormatters: Record<
    string,
    (value: number | string | null | undefined) => string | null | undefined
  >;
  export let isValidPercentOfTotal: (measureName: string) => boolean;
  export let measureLabel: (measureName: string) => string;
  export let toggleDimensionValueSelection: (
    dimensionName: string,
    dimensionValue: string,
    keepPillVisible?: boolean | undefined,
    isExclusiveFilter?: boolean | undefined,
  ) => void;
  export let setPrimaryDimension: (dimensionName: string) => void = () => {};
  export let toggleSort: (sortType: DashboardState_LeaderboardSortType) => void;
  export let toggleComparisonDimension: (
    dimensionName: string | undefined,
  ) => void = () => {};
  // When set, the dimension column becomes resizable and the new width is
  // reported through this callback.
  export let onDimensionColumnResize: ((width: number) => void) | null = null;
  // Reports the rows the leaderboard shows, for the canvas workbook export.
  export let onData: ((rows: LeaderboardItemData[]) => void) | undefined =
    undefined;
  // The text size multiplier of a canvas leaderboard, 1 elsewhere.
  export let textScale = 1;

  onMount(() => {
    if (!parentElement) return;

    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) {
          visible = true;
          observer.unobserve(container);
        }
      },
      {
        root: parentElement,
        rootMargin: "120px",
        threshold: 0,
      },
    );
    observer.observe(container);
  });

  let container: HTMLElement;

  let hovered: boolean;

  let tableHeight = 0;

  $: queryLimit = slice + 1;
  $: maxValuesToShow = slice * 2;

  $: ({
    name: dimensionName = "",
    description = "",
    displayName = "",
    uri,
  } = dimension);

  $: leaderboardMeasureNames = leaderboardMeasures.map(
    (measure) => measure.name!,
  );
  $: lowerIsBetterMap = Object.fromEntries(
    leaderboardMeasures.map((m) => [m.name!, m.lowerIsBetter ?? false]),
  );

  $: atLeastOneActive = Boolean($selectedValues.data?.length);

  $: isComplexFilter = isExpressionUnsupported(whereFilter);
  $: where = sanitiseExpression(
    isComplexFilter
      ? whereFilter
      : getFiltersForOtherDimensions(whereFilter, dimensionName),
  );

  // Measures requested with `exact: true`: the viewer's selection plus the
  // leaderboard measures that reference a selected measure.
  $: exactNames = exactContext
    ? requestExactNames(
        [...leaderboardMeasureNames, leaderboardSortByMeasureName],
        exactContext,
      )
    : undefined;

  $: measures = applyExactMeasures(
    mapEphemeralMeasuresForRequest(
      [
        ...getMeasuresForDimensionOrLeaderboardDisplay(
          leaderboardShowContextForAllMeasures
            ? null
            : leaderboardSortByMeasureName,
          whereFilter,
          leaderboardMeasureNames,
        ).map((name) => ({ name }) as V1MetricsViewAggregationMeasure),

        // Add comparison measures if there's a comparison time range.
        ...(comparisonTimeRange
          ? (leaderboardShowContextForAllMeasures
              ? leaderboardMeasureNames
              : [leaderboardSortByMeasureName]
            ).flatMap((name) => getComparisonRequestMeasures(name))
          : []),

        // Add URI measure if URI is present
        ...(uri ? [getURIRequestMeasure(dimensionName)] : []),
      ],
      ephemeralMeasures,
    ),
    exactNames,
  );

  $: sort = getSort(
    sortedAscending,
    sortType,
    leaderboardSortByMeasureName,
    dimensionName,
    !!comparisonTimeRange,
  );

  $: sortedQuery = createQueryServiceMetricsViewAggregation(
    runtimeClient,
    {
      metricsView: metricsViewName,
      dimensions: [{ name: dimensionName }],
      measures,
      timeRange,
      comparisonTimeRange,
      sort,
      where,
      limit: queryLimit.toString(),
      offset: "0",
    },
    {
      query: {
        enabled: visible && timeControlsReady,
      },
    },
  );

  $: totalsQuery = createQueryServiceMetricsViewAggregation(
    runtimeClient,
    {
      metricsView: metricsViewName,
      measures: applyExactMeasures(
        mapEphemeralMeasuresForRequest(
          leaderboardMeasureNames.map((name) => ({ name })),
          ephemeralMeasures,
        ),
        exactNames,
      ),
      where,
      timeRange,
    },
    {
      query: {
        enabled: timeControlsReady && visible,
      },
    },
  );

  $: ({ data: sortedData, isFetching, isLoading, isPending } = $sortedQuery);
  $: ({ data: totalsData } = $totalsQuery);

  // Precision chip of a measure header; undefined when the measure has no exact
  // variant. Declared after the query status above: a `$:` block that reads a
  // variable assigned by a later block makes Svelte hoist that later block,
  // which here would move the `$sortedQuery` read above the query's declaration.
  $: precisionFor = (measureName: string): PrecisionChipProps | undefined => {
    if (!exactContext) return undefined;
    const state = precisionStateFor(measureName, exactContext);
    if (!state) return undefined;
    return {
      state,
      measureLabel: measureLabel(measureName),
      loading: state !== "approx" && isFetching,
      error: state !== "approx" ? $sortedQuery?.error?.message : undefined,
      onToggle: onToggleExact ? () => onToggleExact?.(measureName) : undefined,
    };
  };

  $: leaderboardTotals = totalsData?.data?.[0]
    ? Object.fromEntries(
        leaderboardMeasureNames.map((name) => [
          name,
          (totalsData?.data?.[0]?.[name] as number) ?? null,
        ]),
      )
    : {};

  $: ({ aboveTheFold, belowTheFoldValues, noAvailableValues, showExpandTable } =
    prepareLeaderboardItemData(
      sortedData?.data,
      dimensionName,
      leaderboardMeasureNames,
      slice,
      $selectedValues?.data ?? [],
      leaderboardTotals,
    ));

  $: belowTheFoldDataLimit = maxValuesToShow - aboveTheFold.length;
  $: belowTheFoldDataQuery = createQueryServiceMetricsViewAggregation(
    runtimeClient,
    {
      metricsView: metricsViewName,
      dimensions: [{ name: dimensionName }],
      where: sanitiseExpression(
        createAndExpression(
          [
            createOrExpression(
              belowTheFoldValues.map((dimensionValue) => ({
                cond: {
                  op: V1Operation.OPERATION_EQ,
                  exprs: [{ ident: dimensionName }, { val: dimensionValue }],
                },
              })),
            ),
          ].concat(where ?? []),
        ),
        undefined,
      ),
      sort,
      timeRange,
      comparisonTimeRange,
      measures,
      limit: belowTheFoldDataLimit.toString(),
    },
    {
      query: {
        enabled:
          !!belowTheFoldValues.length &&
          timeControlsReady &&
          visible &&
          belowTheFoldDataLimit > 0,
      },
    },
  );

  $: ({ data } = $belowTheFoldDataQuery);

  $: belowTheFoldData = data?.data?.length
    ? data?.data
    : belowTheFoldValues
        .map((value) => ({
          [dimensionName]: value,
          [leaderboardSortByMeasureName]: null,
        }))
        .slice(0, belowTheFoldDataLimit);

  $: belowTheFoldRows = belowTheFoldData.map((item) =>
    cleanUpComparisonValue(
      item,
      dimensionName,
      leaderboardMeasureNames,
      leaderboardTotals,
      $selectedValues?.data?.findIndex((value) =>
        compareLeaderboardValues(value, item[dimensionName]),
      ) ?? -1,
    ),
  );

  $: isTimeComparisonActive = !!comparisonTimeRange;

  // Measures that render context columns (percent of total, delta absolute and
  // delta percent). This must be a reactive value rather than a function: a
  // function called from the markup does not track the props it reads, so the
  // columns would go stale when the context toggle changes.
  $: measuresWithContext = new Set(
    leaderboardShowContextForAllMeasures
      ? leaderboardMeasureNames
      : [leaderboardSortByMeasureName],
  );

  $: columnCount =
    1 + // Base column (dimension)
    leaderboardMeasureNames.reduce(
      (count, measureName) =>
        count +
        1 + // Value column
        (measuresWithContext.has(measureName)
          ? (isValidPercentOfTotal(measureName) ? 1 : 0) + // Percent of total column
            (isTimeComparisonActive ? 2 : 0) // Delta absolute and delta percent columns
          : 0),
      0,
    );

  // Calculate maximum values for relative magnitude bar sizing
  // This includes both above-the-fold and below-the-fold data for accurate scaling
  $: maxValues = getLeaderboardMaxValues(
    [...aboveTheFold, ...belowTheFoldRows],
    leaderboardMeasures,
  );

  $: onData?.(isFetching ? [] : [...aboveTheFold, ...belowTheFoldRows]);

  // The column widths scale with the text. The value and delta columns are
  // measured from their content, so only their default width is scaled:
  // a measure's name then wraps in its header as it does at the default size.
  $: comparisonColumnWidth = COMPARISON_COLUMN_WIDTH * textScale;
  $: valueColumnWidth = Math.max(
    $valueColumn,
    DEFAULT_COLUMN_WIDTH * textScale,
  );
  $: deltaColumnWidth = Math.max($deltaColumn, comparisonColumnWidth);
</script>

<div
  class="flex flex-col"
  aria-label={m.dashboard_dimension_leaderboard_aria({ name: dimensionName })}
  role="table"
  bind:this={container}
  onmouseenter={() => (hovered = true)}
  onmouseleave={() => (hovered = false)}
>
  <table
    style:width="{tableWidth + gutterWidth}px"
    bind:clientHeight={tableHeight}
  >
    <colgroup>
      <col data-gutter-column style:width="{gutterWidth}px" />
      <col data-dimension-column style:width="{dimensionColumnWidth}px" />
      {#each leaderboardMeasureNames as measureName, index (index)}
        <col data-measure-column style:width="{valueColumnWidth}px" />
        {#if isValidPercentOfTotal(measureName) && measuresWithContext.has(measureName)}
          <col
            data-percent-of-total-column
            style:width="{comparisonColumnWidth}px"
          />
        {/if}
        {#if isTimeComparisonActive && measuresWithContext.has(measureName)}
          <col data-absolute-change-column style:width="{deltaColumnWidth}px" />
          <col
            data-percent-change-column
            style:width="{comparisonColumnWidth}px"
          />
        {/if}
      {/each}
    </colgroup>

    <LeaderboardHeader
      {allowDimensionComparison}
      {allowExpandTable}
      {hovered}
      displayName={displayName || dimensionName}
      dimensionDescription={description}
      {dimensionName}
      {isBeingCompared}
      isFetching={isLoading}
      {sortType}
      {isValidPercentOfTotal}
      {isTimeComparisonActive}
      {sortedAscending}
      {leaderboardMeasureNames}
      {measuresWithContext}
      {toggleSort}
      {setPrimaryDimension}
      {toggleComparisonDimension}
      {leaderboardSortByMeasureName}
      {measureLabel}
      {precisionFor}
      {dimensionColumnWidth}
      {onDimensionColumnResize}
      {tableHeight}
    />

    <tbody>
      <DelayedLoadingRows
        {isLoading}
        {isPending}
        {isFetching}
        rowCount={aboveTheFold.length}
        columnCount={columnCount + 1}
      >
        {#each aboveTheFold as itemData (itemData.dimensionValue)}
          <LeaderboardRow
            {isBeingCompared}
            {filterExcludeMode}
            {atLeastOneActive}
            {dimensionName}
            {itemData}
            {isValidPercentOfTotal}
            {measuresWithContext}
            {isTimeComparisonActive}
            {leaderboardMeasureNames}
            {toggleDimensionValueSelection}
            {formatters}
            {tooltipFormatters}
            {dimensionColumnWidth}
            {valueColumnWidth}
            {maxValues}
            {lowerIsBetterMap}
          />
        {/each}
      </DelayedLoadingRows>

      {#each belowTheFoldRows as itemData, i (itemData.dimensionValue)}
        <LeaderboardRow
          {itemData}
          {dimensionName}
          {isBeingCompared}
          {filterExcludeMode}
          {atLeastOneActive}
          {isValidPercentOfTotal}
          {measuresWithContext}
          {isTimeComparisonActive}
          {leaderboardMeasureNames}
          borderTop={i === 0}
          borderBottom={i === belowTheFoldRows.length - 1}
          {toggleDimensionValueSelection}
          {formatters}
          {tooltipFormatters}
          {dimensionColumnWidth}
          {valueColumnWidth}
          {maxValues}
          {lowerIsBetterMap}
        />
      {/each}
    </tbody>
  </table>

  {#if allowExpandTable && showExpandTable}
    <Tooltip location="right">
      <button
        class="transition-color text-fg-muted table-message"
        onclick={() => setPrimaryDimension(dimensionName)}
      >
        <div class="pl-8 text-fg-muted">{m.leaderboard_expand_table()}</div>
      </button>
      <TooltipContent slot="tooltip-content">
        {m.leaderboard_expand_tooltip()}
      </TooltipContent>
    </Tooltip>
  {:else if noAvailableValues}
    <div class="table-message text-fg-muted">
      <div class="pl-8">{m.leaderboard_no_available_values()}</div>
    </div>
  {/if}
</div>

<style lang="postcss">
  table {
    @apply p-0 m-0 border-spacing-0 border-collapse w-fit;
    @apply font-normal cursor-pointer select-none;
    @apply table-fixed;
  }

  .table-message {
    @apply flex items-center w-fit;
    height: calc(22px * var(--text-scale, 1));
  }
</style>
