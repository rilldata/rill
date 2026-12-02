<script lang="ts">
  import { ephemeralSpecsToDefs } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
  import {
    applyExactMeasures,
    ephemeralMeasureToSpecMeasure,
    exactTimeSeriesMeasureNames,
    mapEphemeralMeasuresForRequest,
    splitTimeSeriesMeasures,
  } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import { requestExactNames } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import {
    canvasExactMeasureContext,
    canvasPrecisionChip,
  } from "../exact-measures";
  import { measureSupportsTotalsQuery } from "@rilldata/web-common/features/dashboards/state-managers/selectors/measures";
  import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
  import { TIME_COMPARISON } from "@rilldata/web-common/lib/time/config";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import {
    createQueryServiceMetricsViewAggregation,
    createQueryServiceMetricsViewTimeSeries,
  } from "@rilldata/web-common/runtime-client";
  import { DateTime, Interval } from "luxon";
  import type { Readable } from "svelte/store";
  import type { KpiExportValue } from "@rilldata/web-common/features/exports/xlsx/payload";
  import type { KPISpec } from ".";
  import { KPI } from ".";
  import { getCanvasStore } from "../../state-managers/state-managers";
  import { validateKPISchema } from "./selector";

  export let spec: KPISpec;
  export let timeAndFilterStore: Readable<TimeAndFilterStore>;
  export let canvasName: string;
  export let visible: boolean;
  // The exact-selection surface of the KPI (its component); see `canvasExactSurface`.
  export let surface: string;
  // Measure to compare against over the primary time range (e.g. a target),
  // instead of the time comparison. Set by the KPI grid from its
  // `measure_comparisons`; it is not part of the `kpi` component spec.
  export let comparisonMeasureName: string | undefined = undefined;
  // Reports the values the KPI shows (undefined while loading) for the
  // workbook export; see KPIGrid.
  export let onValues:
    | ((value: KpiExportValue | undefined) => void)
    | undefined = undefined;

  const client = useRuntimeClient();

  $: ctx = getCanvasStore(canvasName, client.instanceId);
  $: ({
    metricsView: { getMeasureForMetricView },
  } = ctx.canvasEntity);

  $: ({
    metrics_view: metricsViewName,
    measure: measureName,
    sparkline,
    comparison: comparisonOptions,
    hide_time_range: hideTimeRange,
  } = spec);

  // Compare against another measure over the primary time range, instead of
  // against the same measure over the comparison range.
  $: comparisonMeasureKey = comparisonMeasureName ?? "";
  $: measureComparison = comparisonMeasureKey !== "";

  $: ({
    timeGrain,
    timeRange: { timeZone, start, end },
    where,
    comparisonTimeRange,
    showTimeComparison,
    comparisonTimeRangeState,
    hasTimeSeries,
  } = $timeAndFilterStore);

  $: schema = validateKPISchema(ctx, spec);
  $: ({ isValid } = $schema);

  $: ephemeralMeasures = ephemeralSpecsToDefs(spec.adhoc_measures);
  $: ephemeralDef = ephemeralMeasures?.find((def) => def.name === measureName);

  $: measureStore = getMeasureForMetricView(measureName, metricsViewName);
  // ephemeral measures have no spec entry; synthesize one.
  $: measure =
    $measureStore ??
    (ephemeralDef ? ephemeralMeasureToSpecMeasure(ephemeralDef) : undefined);

  // Measures with required dimensions (e.g. a rolling window ordered by the time
  // dimension) produce one value per dimension value and have no single total,
  // so we skip the totals queries; the KPI shows an explanatory hint instead.
  // The measure metadata must have loaded before we can tell, so the queries
  // also wait for it.
  $: supportsTotal = !!measure && measureSupportsTotalsQuery(measure);

  $: comparisonEphemeralDef = ephemeralMeasures?.find(
    (def) => def.name === comparisonMeasureKey,
  );
  $: comparisonMeasureStore = getMeasureForMetricView(
    comparisonMeasureKey,
    metricsViewName,
  );
  $: comparisonMeasure =
    $comparisonMeasureStore ??
    (comparisonEphemeralDef
      ? ephemeralMeasureToSpecMeasure(comparisonEphemeralDef)
      : undefined);

  // A comparison measure without a single total has no value to compare
  // against, so the card shows no comparison at all.
  $: comparisonSupportsTotal =
    !!comparisonMeasure && measureSupportsTotalsQuery(comparisonMeasure);

  $: comparisonEnabled = measureComparison
    ? comparisonSupportsTotal
    : showTimeComparison;

  $: showSparkline = sparkline !== "none" && hasTimeSeries;

  $: showComparison = !!comparisonOptions?.length && comparisonEnabled;

  // The range a comparison covers: the comparison interval for a time
  // comparison, the primary range for a measure comparison. It is the only
  // thing that differs between the two, so both comparison queries read it
  // from here.
  $: comparisonStart = measureComparison ? start : comparisonTimeRange?.start;
  $: comparisonEnd = measureComparison ? end : comparisonTimeRange?.end;
  // Without a range a time comparison would cover all time. A metrics view
  // with no time series has no range at all, and there a measure comparison
  // still applies: both measures are queried over all of it.
  $: hasComparisonRange = measureComparison
    ? !hasTimeSeries || (!!comparisonStart && !!comparisonEnd)
    : !!comparisonStart && !!comparisonEnd;

  $: comparisonLabel = measureComparison
    ? (comparisonMeasure?.displayName ?? comparisonMeasureKey)
    : comparisonTimeRangeState?.selectedComparisonTimeRange?.name &&
      (
        TIME_COMPARISON[
          comparisonTimeRangeState?.selectedComparisonTimeRange.name
        ]?.label as string | undefined
      )?.toLowerCase();

  // Exact measures: the selection of this KPI's surface.
  $: exactContextStore = canvasExactMeasureContext(
    ctx.canvasEntity,
    surface,
    metricsViewName,
  );
  $: exact = requestExactNames([measureName], $exactContextStore).has(
    measureName,
  );
  $: exactNames = exact ? new Set([measureName]) : undefined;

  $: queryMeasures = applyExactMeasures(
    mapEphemeralMeasuresForRequest([{ name: measureName }], ephemeralMeasures),
    exactNames,
  );
  $: ({ measureNames: tsMeasureNames, ephemeralMeasures: tsEphemeralMeasures } =
    splitTimeSeriesMeasures([measureName], ephemeralMeasures));
  $: tsExactMeasureNames = exactTimeSeriesMeasureNames(
    tsMeasureNames,
    exactNames,
  );
  $: tsRequestEphemeralMeasures =
    tsEphemeralMeasures && applyExactMeasures(tsEphemeralMeasures, exactNames);

  // The comparison measure is exact when the surface's selection holds it,
  // so it has the same value as on its own card in the grid.
  $: comparisonExactNames = measureComparison
    ? requestExactNames([comparisonMeasureKey], $exactContextStore)
    : exactNames;
  $: comparisonQueryMeasures = measureComparison
    ? applyExactMeasures(
        mapEphemeralMeasuresForRequest(
          [{ name: comparisonMeasureKey }],
          ephemeralMeasures,
        ),
        comparisonExactNames,
      )
    : queryMeasures;
  $: ({
    measureNames: comparisonTsMeasureNames,
    ephemeralMeasures: comparisonTsEphemeralMeasures,
  } = measureComparison
    ? splitTimeSeriesMeasures([comparisonMeasureKey], ephemeralMeasures)
    : { measureNames: tsMeasureNames, ephemeralMeasures: tsEphemeralMeasures });
  $: comparisonTsExactMeasureNames = exactTimeSeriesMeasureNames(
    comparisonTsMeasureNames,
    comparisonExactNames,
  );
  $: comparisonTsRequestEphemeralMeasures =
    comparisonTsEphemeralMeasures &&
    applyExactMeasures(comparisonTsEphemeralMeasures, comparisonExactNames);

  $: totalQuery = createQueryServiceMetricsViewAggregation(
    client,
    {
      metricsView: metricsViewName,
      measures: queryMeasures,
      timeRange: {
        start,
        end,
        timeZone,
      },
      where,
      priority: 50,
    },
    {
      query: {
        enabled:
          isValid &&
          supportsTotal &&
          visible &&
          (!hasTimeSeries || (!!start && !!end)),
      },
    },
  );

  $: comparisonTotalQuery = createQueryServiceMetricsViewAggregation(
    client,
    {
      metricsView: metricsViewName,
      measures: comparisonQueryMeasures,
      timeRange: { start: comparisonStart, end: comparisonEnd, timeZone },
      where,
      priority: 50,
    },
    {
      query: {
        enabled:
          hasComparisonRange &&
          showComparison &&
          isValid &&
          supportsTotal &&
          visible,
      },
    },
  );

  // KPI.svelte reads comparison values keyed by the primary measure name.
  // Only rewritten once the data is in: spreading the result while loading or
  // in error breaks TanStack Query's discriminated union.
  $: comparisonTotalResult = !measureComparison
    ? $comparisonTotalQuery
    : !$comparisonTotalQuery.data
      ? $comparisonTotalQuery
      : {
          ...$comparisonTotalQuery,
          data: {
            ...$comparisonTotalQuery.data,
            data: $comparisonTotalQuery.data.data?.map((row) => ({
              ...row,
              [measureName]: row[comparisonMeasureKey],
            })),
          },
        };

  $: primarySparklineQuery = createQueryServiceMetricsViewTimeSeries(
    client,
    {
      metricsViewName,
      measureNames: tsMeasureNames,
      ephemeralMeasures: tsRequestEphemeralMeasures,
      exactMeasureNames: tsExactMeasureNames,
      timeStart: start,
      timeEnd: end,
      timeGranularity: timeGrain,
      timeZone,
      where,
      priority: 10,
    },
    {
      query: {
        // The sparkline renders only once the grain is known, so wait for it
        // instead of querying at a fallback grain.
        enabled:
          !!start &&
          !!end &&
          !!timeGrain &&
          isValid &&
          showSparkline &&
          visible,
      },
    },
  );

  $: comparisonSparklineQuery = createQueryServiceMetricsViewTimeSeries(
    client,
    {
      metricsViewName,
      measureNames: comparisonTsMeasureNames,
      ephemeralMeasures: comparisonTsRequestEphemeralMeasures,
      exactMeasureNames: comparisonTsExactMeasureNames,
      timeStart: comparisonStart,
      timeEnd: comparisonEnd,
      timeGranularity: timeGrain,
      timeZone,
      where,
      priority: 10,
    },
    {
      query: {
        // Wait for the comparison range and the grain, as the primary sparkline does.
        enabled:
          hasComparisonRange &&
          !!timeGrain &&
          isValid &&
          showSparkline &&
          showComparison &&
          visible,
      },
    },
  );

  $: comparisonSparklineResult = !measureComparison
    ? $comparisonSparklineQuery
    : !$comparisonSparklineQuery.data
      ? $comparisonSparklineQuery
      : {
          ...$comparisonSparklineQuery,
          data: {
            ...$comparisonSparklineQuery.data,
            data: $comparisonSparklineQuery.data.data?.map((point) => ({
              ...point,
              records: point.records && {
                ...point.records,
                [measureName]: (point.records as Record<string, unknown>)[
                  comparisonMeasureKey
                ],
              },
            })),
          },
        };

  // Mirrors the totals KPI.svelte displays (without hover), as plain numbers.
  $: exportValue = (() => {
    if (!onValues) return undefined;
    if (!isValid || !supportsTotal || $totalQuery.isFetching) return undefined;
    const value = ($totalQuery.data?.data?.[0]?.[measureName] ?? null) as
      | number
      | null;
    const comparisonValue =
      showComparison && !comparisonTotalResult.isFetching
        ? ((comparisonTotalResult.data?.data?.[0]?.[measureName] ?? null) as
            | number
            | null)
        : null;
    const delta =
      value != null && comparisonValue != null ? value - comparisonValue : null;
    const deltaPercent =
      value != null && comparisonValue
        ? (value - comparisonValue) / comparisonValue
        : null;
    const trend =
      showSparkline && !$primarySparklineQuery.isFetching
        ? ($primarySparklineQuery.data?.data ?? []).map((point) => ({
            time: point.ts ?? "",
            value:
              (point.records?.[measureName] as number | null | undefined) ??
              null,
          }))
        : undefined;
    return {
      measure,
      label: measure?.displayName || measureName,
      value,
      comparisonLabel: showComparison ? comparisonLabel : undefined,
      comparisonMeasure: showComparison ? comparisonMeasure : undefined,
      comparisonValue,
      delta,
      deltaPercent,
      trend,
      timeGrain,
    } satisfies KpiExportValue;
  })();
  $: onValues?.(exportValue);

  $: interval = Interval.fromDateTimes(
    DateTime.fromISO(start ?? "").setZone(timeZone),
    DateTime.fromISO(end ?? "").setZone(timeZone),
  );

  // Declared after the queries: `$:` blocks run in source order for store
  // reads, so reading `$totalQuery` above its declaration throws.
  $: precision = canvasPrecisionChip(
    measureName,
    measure?.displayName || measureName,
    $exactContextStore,
    !!$totalQuery?.isFetching ||
      (showComparison && !!$comparisonTotalQuery?.isFetching),
    $totalQuery?.error?.message ?? undefined,
    () => ctx.canvasEntity.toggleExactMeasure(surface, measureName),
  );
</script>

<KPI
  {measure}
  {comparisonMeasure}
  {precision}
  {timeGrain}
  {timeZone}
  showTimeComparison={comparisonEnabled}
  {hasTimeSeries}
  {comparisonLabel}
  {interval}
  sparkline={spec.sparkline}
  size={spec.size}
  {hideTimeRange}
  comparisonOptions={spec.comparison}
  primaryTotalResult={$totalQuery}
  {comparisonTotalResult}
  primarySparklineResult={$primarySparklineQuery}
  {comparisonSparklineResult}
/>
