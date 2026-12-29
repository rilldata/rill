import {
  applyExactMeasures,
  ephemeralMeasureNameSet,
  exactTimeSeriesMeasureNames,
  splitTimeSeriesMeasures,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import { requestExactNames } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
import { exploreExactSurface } from "@rilldata/web-common/features/dashboards/exact-measures/explore-surfaces";
import { filterOutSomeAdvancedMeasures } from "@rilldata/web-common/features/dashboards/state-managers/selectors/measures";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import { sanitiseExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  createTotalsForMeasure,
  createUnfilteredTotalsForMeasure,
} from "@rilldata/web-common/features/dashboards/time-series/totals-data-store";
import { prepareTimeSeries } from "@rilldata/web-common/features/dashboards/time-series/utils";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import {
  type V1MetricsViewAggregationResponse,
  type V1MetricsViewAggregationResponseDataItem,
  type V1MetricsViewTimeSeriesResponse,
} from "@rilldata/web-common/runtime-client";
import { createQueryServiceMetricsViewTimeSeries } from "@rilldata/web-common/runtime-client";
import {
  keepPreviousData,
  type CreateQueryResult,
} from "@tanstack/svelte-query";
import { type Readable, type Writable, derived, writable } from "svelte/store";
import { DashboardState_ActivePage } from "../../../proto/gen/rill/ui/v1/dashboard_pb";
import { memoizeMetricsStore } from "../state-managers/memoize-metrics-store";
import {
  type DimensionDataItem,
  getDimensionValueTimeSeries,
} from "./multiple-dimension-queries";

export interface TimeSeriesDatum {
  ts?: Date;
  bin?: number;
  ts_comparison?: Date;
  ts_position?: Date;
  [key: string]: Date | string | number | undefined;
}

export type TimeSeriesDataState = {
  isFetching: boolean;
  isError: boolean;
  error: { [key: string]: string | undefined };

  // Computed prepared data for charts and table
  timeSeriesData?: TimeSeriesDatum[];
  total?: V1MetricsViewAggregationResponseDataItem;
  unfilteredTotal?: V1MetricsViewAggregationResponseDataItem;
  comparisonTotal?: V1MetricsViewAggregationResponseDataItem;
  dimensionChartData?: DimensionDataItem[];
};

export type TimeSeriesDataStore = Readable<TimeSeriesDataState>;

export function createMetricsViewTimeSeries(
  ctx: StateManagers,
  measures: string[],
  isComparison = false,
  // The surface whose exact selection the request follows; see `exploreExactSurface`.
  exactSurface: string = exploreExactSurface.measures,
): CreateQueryResult<V1MetricsViewTimeSeriesResponse, Error> {
  return derived(
    [
      ctx.metricsViewName,
      ctx.dashboardStore,
      ctx.expressionFilterManager.getExprStoreForFirstMetricsView(),
      ctx.timeFilterManager.getTimeControlStore(),
      ctx.selectors.exactMeasures.exactMeasureContext,
    ],
    (
      [
        metricsViewName,
        dashboardStore,
        { dimensionOnlyExpr },
        timeControls,
        exactContext,
      ],
      set,
    ) => {
      const interval = isComparison
        ? timeControls.adjustedComparisonInterval
        : timeControls.adjustedInterval;
      const timeStart = interval?.start.toUTC().toISO();

      // Ephemeral measures travel in `measures` with their expression;
      // regular measures stay in `measureNames`.
      const { measureNames, ephemeralMeasures: ephemeralRequestMeasures } =
        splitTimeSeriesMeasures(measures, dashboardStore.ephemeralMeasures);
      const exactNames = requestExactNames(
        measures,
        exactContext(exactSurface),
      );

      return createQueryServiceMetricsViewTimeSeries(
        ctx.runtimeClient,
        {
          metricsViewName,
          measureNames,
          ephemeralMeasures:
            ephemeralRequestMeasures &&
            applyExactMeasures(ephemeralRequestMeasures, exactNames),
          exactMeasureNames: exactTimeSeriesMeasureNames(
            measureNames,
            exactNames,
          ),
          where: dimensionOnlyExpr,
          timeStart,
          timeEnd: interval?.end.toUTC().toISO(),
          timeGranularity: timeControls.timeGrain,
          timeZone: timeControls.timeZone,
          timeDimension: timeControls.timeDimension,
        },
        {
          query: {
            enabled:
              timeControls.ready &&
              // Without a time dimension the series is fetched without a time range,
              // otherwise it waits for the (comparison) interval to resolve.
              (timeControls.hasTimeSeries === false || !!timeStart),

            placeholderData: keepPreviousData,
            refetchOnMount: false,
          },
        },
        ctx.queryClient,
      ).subscribe(set);
    },
  );
}

export function createTimeSeriesDataStore(
  ctx: StateManagers,
): TimeSeriesDataStore {
  return derived(
    [
      ctx.validSpecStore,
      ctx.timeFilterManager.getTimeControlStore(),
      ctx.dashboardStore,
    ],
    ([validSpec, timeControls, dashboardStore], set) => {
      // Without an interval to fall back to, the queries below would wait for it indefinitely.
      if (timeControls.error && !timeControls.interval) {
        set({
          isFetching: false,
          isError: true,
          error: { timeRange: timeControls.error },
        });
        return;
      }
      if (
        !validSpec.data ||
        !timeControls.ready ||
        // Without a time dimension there is no range to wait for.
        (timeControls.hasTimeSeries !== false && !timeControls.interval)
      ) {
        set({
          isFetching: true,
          isError: false,
          error: {},
        });
        return;
      }

      const { showComparison, timeGrain, timeZone } = timeControls;

      const { metricsView, explore } = validSpec.data;

      const allMeasures = explore?.measures ?? [];
      let measures = allMeasures;
      const showTimeDimensionDetail = Boolean(
        dashboardStore?.activePage ===
          DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL,
      );
      // The Time Dimension Detail page is one surface: its chart, totals and
      // table follow the chip in its header (see exploreExactSurface).
      const exactSurface = showTimeDimensionDetail
        ? exploreExactSurface.tdd
        : exploreExactSurface.measures;
      const expandedMeasuerName = dashboardStore?.tdd?.expandedMeasureName;
      if (showTimeDimensionDetail && expandedMeasuerName) {
        const ephemeralMeasureNames = ephemeralMeasureNameSet(
          dashboardStore?.ephemeralMeasures,
        );
        measures = [...allMeasures, ...ephemeralMeasureNames].filter(
          (measure) => measure === expandedMeasuerName,
        );
      } else {
        measures = dashboardStore?.visibleMeasures
          ? [...dashboardStore.visibleMeasures]
          : [];
      }

      const measuresForTimeSeries = filterOutSomeAdvancedMeasures(
        dashboardStore,
        metricsView ?? {},
        measures,
        { time: true },
      );
      const measuresForTotals = filterOutSomeAdvancedMeasures(
        dashboardStore,
        metricsView ?? {},
        measures,
        {},
      );

      const primaryTimeSeries =
        measuresForTimeSeries.length > 0
          ? createMetricsViewTimeSeries(
              ctx,
              measuresForTimeSeries,
              false,
              exactSurface,
            )
          : writable({
              isFetching: false,
              isError: false,
              data: null,
              error: {},
            });

      const primaryTotals =
        measuresForTotals.length > 0
          ? createTotalsForMeasure(ctx, measuresForTotals, false, exactSurface)
          : writable({
              isFetching: false,
              isError: false,
              data: { data: [] },
              error: undefined,
            });

      let unfilteredTotals:
        | CreateQueryResult<V1MetricsViewAggregationResponse, Error>
        | Writable<null> = writable(null);

      if (dashboardStore?.selectedComparisonDimension) {
        unfilteredTotals = createUnfilteredTotalsForMeasure(
          ctx,
          measuresForTotals,
          dashboardStore?.selectedComparisonDimension,
          exactSurface,
        );
      }
      let comparisonTimeSeries:
        | CreateQueryResult<V1MetricsViewTimeSeriesResponse, Error>
        | Writable<null> = writable(null);
      let comparisonTotals:
        | CreateQueryResult<V1MetricsViewAggregationResponse, Error>
        | Writable<null> = writable(null);
      if (showComparison) {
        comparisonTimeSeries = createMetricsViewTimeSeries(
          ctx,
          measuresForTimeSeries,
          true,
          exactSurface,
        );
        comparisonTotals = createTotalsForMeasure(
          ctx,
          measuresForTotals,
          true,
          exactSurface,
        );
      }

      let dimensionTimeSeriesCharts:
        | Readable<DimensionDataItem[]>
        | Writable<null> = writable(null);
      if (dashboardStore?.selectedComparisonDimension) {
        dimensionTimeSeriesCharts = getDimensionValueTimeSeries(
          ctx,
          measuresForTimeSeries,
          "chart",
          exactSurface,
        );
      }

      return derived(
        [
          primaryTimeSeries,
          comparisonTimeSeries,
          primaryTotals,
          unfilteredTotals,
          comparisonTotals,
          dimensionTimeSeriesCharts,
        ],
        ([
          primary,
          comparison,
          primaryTotal,
          unfilteredTotal,
          comparisonTotal,
          dimensionChart,
        ]) => {
          let preparedTimeSeriesData: TimeSeriesDatum[] = [];

          if (!primary.isFetching && timeGrain) {
            const intervalDuration = TIME_GRAIN[timeGrain]?.duration;
            preparedTimeSeriesData = prepareTimeSeries(
              primary?.data?.data || [],
              comparison?.data?.data || [],
              intervalDuration,
              timeZone,
            );
          }

          let isError = false;

          const error = {};
          if (primary.error) {
            isError = true;
            error["timeseries"] = (primary.error as Error).message;
          }
          if (primaryTotal.error) {
            isError = true;
            error["totals"] = primaryTotal.error.message;
          }
          const primaryIsFetching = primary.isFetching;
          const primaryTotalIsFetching = primaryTotal.isFetching;

          return {
            isFetching: primaryIsFetching || primaryTotalIsFetching,
            isError,
            error,
            timeSeriesData: preparedTimeSeriesData,
            total: primaryTotal?.data?.data?.[0],
            unfilteredTotal: unfilteredTotal?.data?.data?.[0],
            comparisonTotal: comparisonTotal?.data?.data?.[0],
            dimensionChartData: (dimensionChart as DimensionDataItem[]) || [],
          };
        },
      ).subscribe(set);
    },
  );
}

/**
 * Memoized version of the store. Currently, memoized by metrics view name.
 */
export const useTimeSeriesDataStore = memoizeMetricsStore<TimeSeriesDataStore>(
  (ctx: StateManagers) => createTimeSeriesDataStore(ctx),
);
