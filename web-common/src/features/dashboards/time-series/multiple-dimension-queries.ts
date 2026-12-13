import {
  applyExactMeasures,
  mapEphemeralMeasuresForRequest,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import { requestExactNames } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
import { exactMeasureContextFor } from "@rilldata/web-common/features/dashboards/state-managers/selectors/exact-measures";
import {
  getURIRequestMeasure,
  URI_DIMENSION_SUFFIX,
} from "@rilldata/web-common/features/dashboards/dashboard-utils";
import { selectedDimensionValues } from "@rilldata/web-common/features/dashboards/state-managers/selectors/dimension-filters";
import { getDimensionQueryMeasuresAndSort } from "@rilldata/web-common/features/dashboards/state-managers/selectors/measures";
import {
  createAndExpression,
  createInExpression,
  filterExpressions,
  sanitiseExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { createBatches } from "@rilldata/web-common/lib/arrayUtils";
import { type Readable, derived } from "svelte/store";
import { COMPARISON_COLORS } from "@rilldata/web-common/features/dashboards/config";
import { getDimensionFilterWithSearch } from "@rilldata/web-common/features/dashboards/dimension-table/dimension-table-utils";
import {
  SortDirection,
  SortType,
} from "@rilldata/web-common/features/dashboards/proto-state/derived-types";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import {
  type TimeSeriesDatum,
  createMetricsViewTimeSeries,
} from "@rilldata/web-common/features/dashboards/time-series/timeseries-data-store";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import {
  type V1Expression,
  type V1MetricsViewAggregationResponse,
  type V1TimeSeriesValue,
} from "@rilldata/web-common/runtime-client";
import { createQueryServiceMetricsViewAggregation } from "@rilldata/web-common/runtime-client";
import {
  type CreateQueryResult,
  keepPreviousData,
} from "@tanstack/svelte-query";
import { DashboardState_ActivePage } from "../../../proto/gen/rill/ui/v1/dashboard_pb";
import { dimensionSearchText } from "../stores/dashboard-stores";
import {
  getTimeDimensionForComparison,
  prepareTimeSeries,
  transformAggregateDimensionData,
} from "./utils";
import { getFiltersForOtherDimensions } from "@rilldata/web-common/features/dashboards/selectors.ts";

const MAX_TDD_VALUES_LENGTH = 250;
const BATCH_SIZE = 50;
export interface DimensionDataItem {
  value: string | null;
  uri?: string | null;
  total?: number;
  color: string;
  data: TimeSeriesDatum[];
  isFetching: boolean;
}

interface DimensionTopList {
  values: (string | null)[];
  filter: V1Expression;
  totals?: number[];
  uris?: (string | null)[];
}

/***
 * Returns a list of dimension values which for which to fetch
 * timeseries data for a given dimension.
 *
 * For Explore Page -
 * Use the included values if present,
 * otherwise fetch the top values for the dimension
 *
 * For Time Dimension Detail Page -
 * Fetch all the top n values for the dimension
 * and further filter using search text if present
 */

export function getDimensionValuesForComparison(
  ctx: StateManagers,
  measures: string[],
  surface: "chart" | "table",
  // The surface whose exact selection the table variant's query follows; see `exploreExactSurface`.
  exactSurface: string,
): Readable<DimensionTopList> {
  return derived(
    [
      ctx.metricsViewName,
      ctx.dashboardStore,
      ctx.expressionFilterManager.exprByMetricsViewStore,
      ctx.timeFilterManager.getTimeControlStore(),
      dimensionSearchText,
      ctx.validSpecStore,
    ],
    (
      [name, dashboardStore, exprByMv, timeControls, searchText, validSpec],
      set,
    ) => {
      const isValidMeasureList =
        measures?.length > 0 && measures?.every((m) => m !== undefined);

      const dimensionName = dashboardStore?.selectedComparisonDimension;
      const showTimeDimensionDetail = Boolean(
        dashboardStore?.activePage ===
          DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL,
      );

      if (!isValidMeasureList || !dimensionName) return;

      const filter = exprByMv[name];

      // Values to be compared
      let comparisonValues: (string | null)[] = [];
      if (surface === "chart") {
        return selectedDimensionValues(
          ctx.runtimeClient,
          [name],
          filter,
          dimensionName,
        ).subscribe((values) => {
          if (values.data?.length) {
            // For TDD view max 11 allowed, for Explore max 7 allowed
            comparisonValues = values.data.slice(
              0,
              showTimeDimensionDetail ? 11 : 7,
            ) as (string | null)[];
          }
          return set({
            values: comparisonValues,
            filter,
          });
        });
      } else if (surface === "table") {
        let sortBy = showTimeDimensionDetail
          ? dashboardStore.tdd.expandedMeasureName
          : dashboardStore.leaderboardSortByMeasureName;
        if (dashboardStore?.dashboardSortType === SortType.DIMENSION) {
          sortBy = dimensionName;
        }

        // The top list groups only by the comparison dimension.
        // Measures it cannot query are left out, which leaves their per-value totals unavailable;
        // the time-grouped queries that follow still request them.
        const { measures: tddMeasures, sort } =
          getDimensionQueryMeasuresAndSort(
            dashboardStore,
            validSpec?.data?.metricsView ?? {},
            applyExactMeasures(
              mapEphemeralMeasuresForRequest(
                measures.map((measure) => ({ name: measure })),
                dashboardStore.ephemeralMeasures,
              ),
              requestExactNames(
                measures,
                exactMeasureContextFor(
                  {
                    dashboard: dashboardStore,
                    validMetricsView: validSpec?.data?.metricsView,
                  },
                  exactSurface,
                ),
              ),
            ),
            dimensionName,
            sortBy,
          );

        // Request the URI measure so dimension values can be rendered as links.
        // Added after filtering since it is not a spec measure.
        const hasUri = !!validSpec?.data?.metricsView?.dimensions?.find(
          (d) => d.name === dimensionName,
        )?.uri;
        if (hasUri) {
          tddMeasures.push(getURIRequestMeasure(dimensionName));
        }

        return derived(
          createQueryServiceMetricsViewAggregation(
            ctx.runtimeClient,
            {
              metricsView: name,
              measures: tddMeasures,
              dimensions: [{ name: dimensionName }],
              where: sanitiseExpression(
                getDimensionFilterWithSearch(filter, searchText, dimensionName),
                undefined,
              ),
              timeRange: {
                start: timeControls.apiTimeRange.start,
                end: timeControls.apiTimeRange.end,
                timeDimension: timeControls.timeDimension,
              },
              sort,
              limit: MAX_TDD_VALUES_LENGTH.toString(),
              offset: "0",
            },
            {
              query: {
                enabled:
                  timeControls.ready &&
                  // Without a time dimension there is no range to wait for.
                  (timeControls.hasTimeSeries === false ||
                    !!timeControls.interval) &&
                  !!dashboardStore?.selectedComparisonDimension,
              },
            },
            ctx.queryClient,
          ),
          (topListData) => {
            if (topListData?.isFetching || !dimensionName)
              return {
                values: [],
                filter,
              };
            const columnName =
              topListData?.data?.schema?.fields?.[0]?.name || dimensionName;
            const totalValues = topListData?.data?.data?.map(
              (d) => d[measures[0]],
            ) as number[];
            const topListValues = topListData?.data?.data?.map(
              (d) => d[columnName],
            ) as string[];
            const uriValues = hasUri
              ? (topListData?.data?.data?.map(
                  (d) => d[dimensionName + URI_DIMENSION_SUFFIX],
                ) as (string | null)[])
              : undefined;

            return {
              totals: totalValues,
              values: topListValues?.slice(0, MAX_TDD_VALUES_LENGTH),
              uris: uriValues?.slice(0, MAX_TDD_VALUES_LENGTH),
              filter:
                getFiltersForOtherDimensions(filter, dimensionName) ??
                createAndExpression([]),
            };
          },
        ).subscribe(set);
      }
    },
  );
}

function batchAggregationQueries(
  ctx: StateManagers,
  measures: string[],
  dimensionValues: DimensionTopList,
  exactSurface: string,
  includeTimeComparisonForDimension: boolean,
) {
  const batches = createBatches(dimensionValues.values, BATCH_SIZE);
  let queries = batches.map((batch) =>
    getAggregationQueryForTopList(
      ctx,
      measures,
      {
        values: batch,
        filter: dimensionValues.filter,
      },
      exactSurface,
    ),
  );

  if (includeTimeComparisonForDimension) {
    queries = queries.concat(
      batches.map((batch) =>
        getAggregationQueryForTopList(
          ctx,
          measures,
          {
            values: batch,
            filter: dimensionValues.filter,
          },
          exactSurface,
          true,
        ),
      ),
    );
  }

  return { batchedTopList: batches, batchedQueries: queries };
}

function getAggregationQueryForTopList(
  ctx: StateManagers,
  measures: string[],
  dimensionValues: DimensionTopList,
  exactSurface: string,
  isTimeComparison: boolean = false,
): CreateQueryResult<V1MetricsViewAggregationResponse, Error> {
  return derived(
    [
      ctx.metricsViewName,
      ctx.dashboardStore,
      ctx.timeFilterManager.getTimeControlStore(),
      ctx.validSpecStore,
      ctx.selectors.exactMeasures.exactMeasureContext,
    ],
    (
      [metricsViewName, dashboardStore, timeControls, validSpec, exactContext],
      set,
    ) => {
      const dimensionName = dashboardStore?.selectedComparisonDimension;
      // Without one in the url, the time dimension is the metrics view's primary one.
      const timeDimension =
        timeControls.timeDimension ??
        validSpec.data?.metricsView?.timeDimension;
      const topListValues = dimensionValues?.values || [];

      if (!topListValues.length || !dimensionName || !timeDimension) return;

      const { dimension: timeDimensionRequest, field: timeField } =
        getTimeDimensionForComparison(
          dimensionName,
          timeDimension,
          timeControls.timeGrain,
          timeControls.timeZone,
        );

      const updatedFilter =
        filterExpressions(dimensionValues?.filter, () => true) ??
        createAndExpression([]);
      updatedFilter.cond?.exprs?.push(
        createInExpression(dimensionName, topListValues),
      );

      // Use timeRange with timeDimension instead of timeStart/timeEnd
      // to ensure filtering uses the correct time dimension
      const interval = isTimeComparison
        ? timeControls.adjustedComparisonInterval
        : timeControls.adjustedInterval;
      const timeRange = {
        start: interval?.start.toUTC().toISO(),
        end: interval?.end.toUTC().toISO(),
        timeDimension: timeControls.timeDimension,
      };

      return createQueryServiceMetricsViewAggregation(
        ctx.runtimeClient,
        {
          metricsView: metricsViewName,
          measures: applyExactMeasures(
            mapEphemeralMeasuresForRequest(
              measures.map((measure) => ({ name: measure })),
              dashboardStore.ephemeralMeasures,
            ),
            requestExactNames(measures, exactContext(exactSurface)),
          ),
          dimensions: [{ name: dimensionName }, timeDimensionRequest],
          where: sanitiseExpression(updatedFilter, undefined),
          timeRange,
          sort: [
            {
              desc: dashboardStore.sortDirection === SortDirection.DESCENDING,
              name: measures[0],
            },
            { desc: false, name: timeField },
          ],
          limit: "10000",
          offset: "0",
        },
        {
          query: {
            enabled: timeControls.ready && !!timeRange.start,
            placeholderData: keepPreviousData,
          },
        },
        ctx.queryClient,
      ).subscribe(set);
    },
  );
}

/***
 * Fetches the timeseries data for a given dimension
 * for a infered set of dimension values and measures
 */
export function getDimensionValueTimeSeries(
  ctx: StateManagers,
  measures: string[],
  surface: "chart" | "table",
  // The surface whose exact selection the queries follow; see `exploreExactSurface`.
  exactSurface: string,
): Readable<DimensionDataItem[]> {
  return derived(
    [
      ctx.dashboardStore,
      ctx.timeFilterManager.getTimeControlStore(),
      ctx.validSpecStore,
      createMetricsViewTimeSeries(ctx, measures, false, exactSurface),
      createMetricsViewTimeSeries(ctx, measures, true, exactSurface),
      getDimensionValuesForComparison(ctx, measures, surface, exactSurface),
    ],
    (
      [
        dashboardStore,
        timeControls,
        validSpec,
        timeSeriesData,
        comparisonTimeSeriesData,
        dimensionValues,
      ],
      set,
    ) => {
      const dimensionName = dashboardStore?.selectedComparisonDimension;
      const topListValues = dimensionValues?.values || [];
      const { timeGrain, timeZone } = timeControls;
      // Without one in the url, the time dimension is the metrics view's primary one.
      const timeDimension =
        timeControls.timeDimension ??
        validSpec.data?.metricsView?.timeDimension;
      const isValidMeasureList =
        measures?.length > 0 && measures?.every((m) => m !== undefined);
      // Only set while the comparison is shown.
      const includeTimeComparisonForDimension = Boolean(
        timeControls.adjustedComparisonInterval && surface === "chart",
      );

      if (
        !topListValues.length ||
        !isValidMeasureList ||
        !dimensionName ||
        timeSeriesData?.isFetching
      )
        return set([]);
      if (!timeDimension || dashboardStore?.selectedScrubRange?.isScrubbing)
        return;

      const { field: timeField } = getTimeDimensionForComparison(
        dimensionName,
        timeDimension,
        timeGrain,
        timeZone,
      );

      const { batchedTopList, batchedQueries } = batchAggregationQueries(
        ctx,
        measures,
        dimensionValues,
        exactSurface,
        includeTimeComparisonForDimension,
      );

      return derived(batchedQueries, (batchedAggTimeSeriesData) => {
        let transformedData: V1TimeSeriesValue[][] = [];
        for (let i = 0; i < batchedTopList.length; i++) {
          transformedData = transformedData.concat(
            transformAggregateDimensionData(
              timeField,
              dimensionName,
              measures,
              batchedTopList[i],
              timeSeriesData?.data?.data || [],
              batchedAggTimeSeriesData[i]?.data?.data || [],
            ),
          );
        }

        let comparisonData: V1TimeSeriesValue[][] = [];

        if (includeTimeComparisonForDimension) {
          {
            comparisonData = transformAggregateDimensionData(
              timeField,
              dimensionName,
              measures,
              // For chart surface, we only have 1 batch
              batchedTopList[0],
              comparisonTimeSeriesData?.data?.data || [],
              batchedAggTimeSeriesData[1]?.data?.data || [],
            );
          }
        }

        const isFetching = batchedAggTimeSeriesData.some((d) => d.isFetching);

        const results: DimensionDataItem[] = [];
        for (let i = 0; i < topListValues.length; i++) {
          const value = topListValues[i];
          const prepData = prepareTimeSeries(
            transformedData[i],
            comparisonData[i],
            TIME_GRAIN[timeGrain]?.duration,
            timeZone,
          );

          let total;
          if (surface === "table") {
            total = dimensionValues?.totals?.[i];
          }

          results.push({
            value,
            uri: dimensionValues?.uris?.[i] ?? null,
            total,
            color: COMPARISON_COLORS[i] ? COMPARISON_COLORS[i] : "",
            data: prepData,
            isFetching,
          });
        }

        return results;
      }).subscribe(set);
    },
  );
}
