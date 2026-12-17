import type { ConnectError } from "@connectrpc/connect";
import {
  createAndExpression,
  createInExpression,
  sanitiseExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeRangeString } from "@rilldata/web-common/lib/time/types";
import {
  type V1Expression,
  type V1MetricsViewAggregationDimension,
  type V1MetricsViewAggregationMeasure,
  type V1MetricsViewAggregationResponse,
  type V1MetricsViewAggregationResponseDataItem,
  type V1MetricsViewAggregationSort,
  createQueryServiceMetricsViewAggregation,
} from "@rilldata/web-common/runtime-client";
import {
  type CreateQueryResult,
  type QueryObserverResult,
  type QueryObserverSuccessResult,
  keepPreviousData,
} from "@tanstack/svelte-query";
import { type Readable, derived, readable } from "svelte/store";
import { COLUMN_COMBINATIONS_LIMIT } from "./pivot-constants";
import { mergeFilters } from "./pivot-merge-filters";
import {
  getErrorFromResponses,
  getFilterForMeasuresTotalsAxesQuery,
  getTimeFilterSpanningValues,
  getTimeForQuery,
  getTimeGrainFromDimension,
  getUriMeasuresForDimensions,
  groupTimeValuesBySpan,
  isTimeDimension,
  prepareMeasuresForRequest,
} from "./pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotAxesData,
  type PivotDashboardContext,
  type PivotDataStoreConfig,
  type PivotQueryError,
  type PivotTimeColumnOrder,
} from "./types";

/**
 * Wrapper function for Aggregate Query API
 */
export function createPivotAggregationRowQuery(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  measures: V1MetricsViewAggregationMeasure[],
  dimensions: V1MetricsViewAggregationDimension[],
  whereFilter: V1Expression,
  sort: V1MetricsViewAggregationSort[] = [],
  limit = "100",
  offset = "0",
  timeRange: TimeRangeString | undefined = undefined,
): CreateQueryResult<V1MetricsViewAggregationResponse, ConnectError> {
  if (!sort.length) {
    sort = [
      {
        desc: false,
        name: measures[0]?.name || dimensions?.[0]?.name,
      },
    ];
  }

  let hasComparison = false;
  const comparisonTime = config.comparisonTime;
  if (
    measures.some(
      (m) =>
        m.name?.endsWith(COMPARISON_PERCENT) ||
        m.name?.endsWith(COMPARISON_DELTA),
    )
  ) {
    hasComparison = true;
  }

  return derived(
    [ctx.metricsViewName, ctx.enabled],
    ([metricsViewName, enabled], set) =>
      createQueryServiceMetricsViewAggregation(
        ctx.runtimeClient,
        {
          metricsView: metricsViewName,
          measures: prepareMeasuresForRequest(
            measures,
            config.ephemeralMeasures,
            config.exactMeasures,
          ),
          dimensions,
          where: sanitiseExpression(whereFilter, undefined),
          timeRange: {
            start: timeRange?.start ? timeRange.start : config.time.timeStart,
            end: timeRange?.end ? timeRange.end : config.time.timeEnd,
            timeDimension: config.time.timeDimension,
          },
          comparisonTimeRange:
            hasComparison && comparisonTime
              ? {
                  start: comparisonTime.start,
                  end: comparisonTime.end,
                  timeDimension: config.time.timeDimension,
                }
              : undefined,
          sort,
          limit,
          offset,
        },
        {
          query: {
            enabled: enabled && config.ready !== false,
            placeholderData: keepPreviousData,
          },
        },
        ctx.queryClient,
      ).subscribe(set),
  );
}

type AggregationResult = QueryObserverResult<
  V1MetricsViewAggregationResponse,
  ConnectError
>;
type AggregationSuccess = QueryObserverSuccessResult<
  V1MetricsViewAggregationResponse,
  ConnectError
>;

function isSettled(result: AggregationResult): result is AggregationSuccess {
  // Both are read: a query store notifies only of changes to what was read
  const { status, isFetching } = result;
  return status === "success" && !isFetching;
}

/**
 * Concatenates the rows of aggregation queries, in query order. It gives the
 * first query that failed, if any. While others load, it is fetching with the
 * rows every query holds so far, as a single query keeps its previous rows.
 */
export function concatAggregationQueries(
  queries: CreateQueryResult<V1MetricsViewAggregationResponse, ConnectError>[],
): CreateQueryResult<V1MetricsViewAggregationResponse, ConnectError> {
  if (queries.length === 1) return queries[0];
  return derived(queries, (results) => {
    // Check every query, not only up to the first unsettled one, so that
    // each one notifies of its next change
    const unsettled = results.filter((result) => !isSettled(result));
    const failed = unsettled.find((result) => result.status === "error");
    if (failed) return failed;
    const withRows = results.find(
      (result): result is AggregationSuccess => result.status === "success",
    );
    if (!withRows) return unsettled[0] ?? results[0];
    return {
      ...withRows,
      isFetching: unsettled.length > 0,
      data: {
        ...withRows.data,
        data: results.flatMap((result) => result.data?.data ?? []),
      },
    };
  });
}

/***
 * Get a list of axis values for a given list of dimension values and filters
 */
export function getAxisForDimensions(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  dimensions: string[],
  measures: V1MetricsViewAggregationMeasure[],
  whereFilter: V1Expression,
  sortBy: V1MetricsViewAggregationSort[] = [],
  timeRange: TimeRangeString | undefined = undefined,
  limit = "100",
  offset = "0",
  // When true, append URI measures for dimensions that declare a `uri`, so the
  // resolved URL rides along on each row. Used for row (not column) dimensions.
  includeUriMeasures = false,
  // Order of time dimensions, keyed by alias, when `sortBy` is empty:
  // oldest first by default.
  timeOrders: Record<string, PivotTimeColumnOrder> = {},
): Readable<PivotAxesData | null> {
  if (!dimensions.length) return readable(null);

  const { time } = config;

  let sortProvided = true;
  if (!sortBy.length) {
    sortBy = [
      {
        desc: true,
        name: measures[0]?.name || dimensions?.[0],
      },
    ];
    sortProvided = false;
  }

  const dimensionBody = dimensions.map((d) => {
    if (isTimeDimension(d, time.timeDimension)) {
      return {
        name: time.timeDimension,
        timeGrain: getTimeGrainFromDimension(d),
        timeZone: time.timeZone,
        alias: d,
      };
    } else return { name: d };
  });

  return derived(
    dimensionBody.map((dimension) => {
      let sortByForDimension = sortBy;
      if (
        dimension.alias &&
        isTimeDimension(dimension.alias, time.timeDimension) &&
        !sortProvided
      ) {
        sortByForDimension = [
          {
            desc: timeOrders[dimension.alias] === "desc",
            name: dimension.alias,
          },
        ];
      }
      // Append the URI measure for this dimension (if it has one) without
      // affecting the sort, which was derived from `measures` above.
      // Never append it to a sort-only query, whose single measure carries a
      // measure-level filter: the runtime rejects that filter as soon as the
      // query has a second measure. Such a query only selects and orders the
      // row values; the totals shown for them, links included, come from
      // getAxisQueryForMeasureTotals.
      const measuresForDimension =
        includeUriMeasures &&
        !dimension.alias &&
        !measures.some((m) => m.filter)
          ? [
              ...measures,
              ...getUriMeasuresForDimensions([dimension.name], config),
            ]
          : measures;

      return createPivotAggregationRowQuery(
        ctx,
        config,
        measuresForDimension,
        [dimension],
        whereFilter,
        sortByForDimension,
        limit,
        offset,
        timeRange,
      );
    }),
    (data) => {
      const axesMap: Record<string, string[]> = {};
      const totalsMap: Record<
        string,
        V1MetricsViewAggregationResponseDataItem[]
      > = {};

      // Wait for all data to populate
      if (data.some((d) => d?.isFetching)) return { isFetching: true };

      // Check for errors in any of the queries
      const errors: PivotQueryError[] = getErrorFromResponses(data);
      if (errors.length) {
        return {
          isFetching: false,
          error: errors,
        };
      }

      // A disabled query reports `isFetching: false` with no data at all: canvas
      // components gate their queries on `visible`, so a pivot that just mounted
      // sits in that state until the intersection observer fires. That is not an
      // empty result (which still carries a `data` object), so keep waiting
      // rather than reporting zero axis values downstream.
      if (data.some((d) => d?.data === undefined)) return { isFetching: true };

      data.forEach((d, i: number) => {
        const dimensionName = dimensions[i];

        axesMap[dimensionName] = (d?.data?.data || [])?.map(
          (dimValue) => dimValue[dimensionName] as string,
        );
        totalsMap[dimensionName] = d?.data?.data || [];
      });

      if (Object.values(axesMap).some((d) => !d)) return { isFetching: true };
      return {
        isFetching: false,
        data: axesMap,
        totals: totalsMap,
      };
    },
  );
}

// Buckets per totals query of time rows: as many as the cell query allows
const TIME_ROW_TOTALS_LIMIT = 5000;

/**
 * When the rows are sorted by a measure under a column value, the row axis
 * query is a sort-only query, narrowed to that column, that merely selects and
 * orders the row values. This query fetches the totals displayed for those
 * rows, along with the URI measures that render row dimension values as links.
 */
export function getAxisQueryForMeasureTotals(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  isMeasureSortAccessor: boolean,
  sortAccessor: string | undefined,
  anchorDimension: string,
  rowDimensionValues: string[],
  timeRange: TimeRangeString,
  otherFilters: V1Expression | undefined = undefined,
) {
  let rowAxesQueryForMeasureTotals: Readable<PivotAxesData | null> =
    readable(null);

  if (rowDimensionValues.length && isMeasureSortAccessor && sortAccessor) {
    const { measureNames } = config;
    const measuresBody = measureNames.map((m) => ({ name: m }));

    const sortedRowFilters = getFilterForMeasuresTotalsAxesQuery(
      config,
      anchorDimension,
      rowDimensionValues,
    );

    let mergedFilter: V1Expression | undefined = sortedRowFilters;

    if (otherFilters) {
      mergedFilter = mergeFilters(otherFilters, sortedRowFilters);
    }

    // A time anchor has no row filter, so cover the rows' full buckets
    // instead: over the whole time range, the first buckets by time can leave
    // out every row. The rows can be scattered far apart, as hours under a
    // year column are, so query them in groups whose spans fit in the limit.
    if (isTimeDimension(anchorDimension, config.time.timeDimension)) {
      const groups = groupTimeValuesBySpan(
        anchorDimension,
        rowDimensionValues,
        config.time.timeZone,
        TIME_ROW_TOTALS_LIMIT,
      );
      rowAxesQueryForMeasureTotals = concatAxesData(
        anchorDimension,
        groups.map((values) =>
          getAxisForDimensions(
            ctx,
            config,
            [anchorDimension],
            measuresBody,
            mergedFilter ?? createAndExpression([]),
            [],
            getTimeForQuery(
              {
                ...config.time,
                timeStart: timeRange.start,
                timeEnd: timeRange.end,
              },
              [getTimeFilterSpanningValues(anchorDimension, values)],
            ),
            TIME_ROW_TOTALS_LIMIT.toString(),
            "0",
            true,
          ),
        ),
      );
    } else {
      rowAxesQueryForMeasureTotals = getAxisForDimensions(
        ctx,
        config,
        [anchorDimension],
        measuresBody,
        mergedFilter ?? createAndExpression([]),
        [],
        timeRange,
        "100",
        "0",
        true,
      );
    }
  }

  return rowAxesQueryForMeasureTotals;
}

/**
 * Concatenates the values and totals of one dimension across axis queries.
 */
function concatAxesData(
  dimension: string,
  axesQueries: Readable<PivotAxesData | null>[],
): Readable<PivotAxesData | null> {
  return derived(axesQueries, (axes) => {
    if (axes.some((a) => a?.isFetching)) return { isFetching: true };

    const errors = axes.flatMap((a) => a?.error ?? []);
    if (errors.length) return { isFetching: false, error: errors };

    return {
      isFetching: false,
      data: { [dimension]: axes.flatMap((a) => a?.data?.[dimension] ?? []) },
      totals: {
        [dimension]: axes.flatMap((a) => a?.totals?.[dimension] ?? []),
      },
    };
  });
}

export function getTotalsRowQuery(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  colDimensionAxes: Record<string, string[]> = {},
) {
  const { colDimensionNames } = config;

  const { time } = config;
  const measureBody = config.measureNames.map((m) => ({ name: m }));
  const dimensionBody = colDimensionNames.map((dimension) => {
    if (isTimeDimension(dimension, time.timeDimension)) {
      return {
        name: time.timeDimension,
        timeGrain: getTimeGrainFromDimension(dimension),
        timeZone: time.timeZone,
        alias: dimension,
      };
    } else return { name: dimension };
  });

  const colFilters = colDimensionNames
    .filter((d) => !isTimeDimension(d, time.timeDimension))
    .filter((d) => colDimensionAxes[d]?.length > 0)
    .map((dimension) =>
      createInExpression(dimension, colDimensionAxes[dimension]),
    );

  // Limit time columns to the buckets on their axis. Otherwise the top
  // combinations by measure can fall outside the axis when the time range has
  // more buckets than the axis holds, leaving scattered columns.
  const timeFilters = colDimensionNames
    .filter((d) => isTimeDimension(d, time.timeDimension))
    .filter((d) => colDimensionAxes[d]?.length > 0)
    .map((dimension) =>
      getTimeFilterSpanningValues(dimension, colDimensionAxes[dimension]),
    );

  const mergedFilter =
    mergeFilters(createAndExpression(colFilters), config.whereFilter) ??
    createAndExpression([]);

  const sortBy = [
    {
      desc: true,
      name: config.measureNames[0],
    },
  ];
  // One combination past the limit tells a capped result from one that has
  // exactly the limit; the caller keeps only the limit.
  return createPivotAggregationRowQuery(
    ctx,
    config,
    measureBody,
    dimensionBody,
    mergedFilter,
    sortBy,
    (COLUMN_COMBINATIONS_LIMIT + 1).toString(),
    "0",
    getTimeForQuery(time, timeFilters),
  );
}
