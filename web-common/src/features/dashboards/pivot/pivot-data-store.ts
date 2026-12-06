import type { ConnectError } from "@connectrpc/connect";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import { memoizeMetricsStore } from "@rilldata/web-common/features/dashboards/state-managers/memoize-metrics-store";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type {
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationResponse,
  V1MetricsViewAggregationSort,
} from "@rilldata/web-common/runtime-client";
import type { CreateQueryResult } from "@tanstack/svelte-query";
import { type Readable, derived, readable } from "svelte/store";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import { getColumnDefForPivot } from "./pivot-column-definition";
import {
  COLUMN_COMBINATIONS_LIMIT,
  COLUMN_DIMENSION_VALUES_LIMIT,
} from "./pivot-constants";
import {
  type PivotDataCache,
  assembleBasePivotData,
  buildFinalPivotStateDetails,
  cacheExpandedPivotData,
  createPivotDataCache,
  getCachedExpandedTable,
  getPivotSkeletonForPage,
  getRowsForMeasureRows,
  syncPivotCacheToConfig,
  updatePivotDataCache,
} from "./pivot-data-assembly";
import { getPivotConfig } from "./pivot-data-config";
import { getExpandedRowKeys } from "./pivot-expand-level";
import {
  addExpandedDataToPivot,
  type ExpandedRowMeasureValues,
  getExpandedQueryErrors,
  queryExpandedRowMeasureValues,
} from "./pivot-expansion";
import {
  NUM_ROWS_PER_PAGE,
  sliceColumnAxesDataForDef,
} from "./pivot-infinite-scroll";
import {
  concatAggregationQueries,
  createPivotAggregationRowQuery,
  getAxisForDimensions,
  getAxisQueryForMeasureTotals,
  getTotalsRowQuery,
} from "./pivot-queries";
import {
  type LimitedRowAxes,
  type PivotBaseQueryPlan,
  applyOutermostRowLimit,
  createPivotBaseQueryPlan,
} from "./pivot-query-plan";
import { canSortPivotBy } from "./pivot-sorting";
import {
  getBaseMeasureNames,
  getMeasureRowCount,
  hasMeasuresOnRows,
  hasOnlyMeasureRows,
  toMeasureRows,
  withMeasureGroup,
} from "./pivot-row-levels";
import {
  getMeasureRows,
  getTotalsRow,
  getTotalsRowSkeleton,
  mergeRowTotalsInOrder,
  prepareNestedPivotData,
} from "./pivot-table-transformations";
import {
  getErrorFromResponses,
  getErrorState,
  getFilterForPivotTable,
  getTimeForQuery,
  getTimeGrainFromDimension,
  getTotalColumnCount,
  getUriMeasuresForDimensions,
  isTimeDimension,
  pivotShowsData,
  splitPivotChips,
} from "./pivot-utils";
import {
  type PivotAxesData,
  type PivotColumnTruncation,
  type PivotDashboardContext,
  type PivotDataRow,
  type PivotDataState,
  type PivotDataStore,
  type PivotDataStoreConfig,
} from "./types";

type AggregationQuery =
  | Readable<null>
  | CreateQueryResult<V1MetricsViewAggregationResponse, ConnectError>;

/**
 * Context threaded through the query stages of the pivot data pipeline.
 * Each stage's args extend the previous stage's args with the values that
 * stage resolved.
 */
interface RowAxesStageArgs {
  ctx: PivotDashboardContext;
  config: PivotDataStoreConfig;
  cache: PivotDataCache;
  plan: PivotBaseQueryPlan;
  columnDimensionAxes: Record<string, string[]> | undefined;
  // Whether a column dimension has more values than the axes hold.
  columnAxesCapped: boolean;
}

interface CellDataStageArgs extends RowAxesStageArgs {
  totalsRowData: PivotDataRow;
  limitedRowAxes: LimitedRowAxes;
  totalColumns: number;
  // Whether the column axes or totals row queries hit their limits.
  columnQueriesCapped: boolean;
}

interface ExpandedDataStageArgs extends CellDataStageArgs {
  columnDef: ColumnDef<PivotDataRow>[];
  columnTruncation: PivotColumnTruncation | undefined;
  pivotData: PivotDataRow[];
  isCellDataEmpty: boolean;
}

/**
 * Main store for pivot table data
 *
 * At a high-level, we make the following queries in the order below:
 *
 * Input pivot config
 *     |
 *     |  (Column headers)
 *     v
 * Create table headers by querying axes values for each column dimension
 *     |
 *     |  (Row headers and sort order)
 *     v
 * Create skeleton table data by querying axes values for row dimension.
 * Also fetch column wise totals to determine columns to render
 *     |
 *     |  (Cell Data)
 *     v
 * For the visible axes values, query the data for each cell
 *     |
 *     |  (Expanded)
 *     v
 * For each expanded row, query the data for each cell
 *     |
 *     |  (Assemble)
 *     v
 * Table data and column definitions
 *
 * Each step depends on the results of the previous one, so the pipeline is
 * a chain of stage functions linked with `derivedSwitch`: a stage either
 * exits early with a loading/error/empty state or hands off to the next
 * stage's store.
 */
export function createPivotDataStore(
  ctx: PivotDashboardContext,
  configStore: Readable<PivotDataStoreConfig>,
  { queryShownRowsOnly = false } = {},
): PivotDataStore {
  const cache = createPivotDataCache(queryShownRowsOnly);

  const store = derivedSwitch(configStore, (config) => {
    const { rowDimensionNames, colDimensionNames, measureNames } = config;

    if (config.ready === false) {
      return getEmptyState(true);
    }

    if (
      !pivotShowsData({
        rowDimensions: rowDimensionNames.length,
        columnDimensions: colDimensionNames.length,
        measures: measureNames.length,
      })
    ) {
      const { dimension: colDimensions, measure: colMeasures } =
        splitPivotChips(config.pivot.columns);
      const isFetching =
        colMeasures.length > 0 ||
        (config.pivot.rows.length > 0 && !colDimensions.length);
      return getEmptyState(isFetching);
    }

    const pivotData = createColumnAxesStage(ctx, config, cache);
    // With measures on rows under row dimensions the stages build the classic
    // rows, and the measure rows are added to what the table shows (see
    // toMeasureRows)
    if (!hasMeasuresOnRows(config) || hasOnlyMeasureRows(config)) {
      return pivotData;
    }
    return derived(pivotData, (state) => ({
      ...state,
      data: toMeasureRows(
        config,
        getRowsForMeasureRows(cache, config.measureNames, state.data ?? []),
      ),
    }));
  });

  if (!cache.shownRows) return store;
  const showRows = cache.shownRows.add;
  return derived(store, (state) => ({ ...state, showRows }));
}

/**
 * Stage 1: query axes values for each column dimension to create table
 * headers, then build the query plan shared by the remaining stages.
 */
function createColumnAxesStage(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  cache: PivotDataCache,
): Readable<PivotDataState> {
  const measureBody = config.measureNames.map((m) => ({ name: m }));

  // Query one value past the limit, so a dimension with exactly the limit
  // of values is not taken for a capped one. Time columns follow the
  // pivot's time column order, so newest first also keeps the newest values
  // when a time dimension has more than the limit.
  const columnAxesQuery = getAxisForDimensions(
    ctx,
    config,
    config.colDimensionNames,
    measureBody,
    config.whereFilter,
    [],
    undefined,
    (COLUMN_DIMENSION_VALUES_LIMIT + 1).toString(),
    "0",
    false,
    config.pivot.timeColumnOrder,
  );

  return derivedSwitch(columnAxesQuery, (columnAxesResult) => {
    if (columnAxesResult?.isFetching) {
      return getEmptyState(true);
    }
    if (columnAxesResult?.error?.length) {
      return getErrorState(columnAxesResult.error);
    }

    const columnAxes = columnAxesResult?.data;
    const columnDimensionAxes =
      columnAxes &&
      Object.fromEntries(
        Object.entries(columnAxes).map(([name, values]) => [
          name,
          values.slice(0, COLUMN_DIMENSION_VALUES_LIMIT),
        ]),
      );

    return createRowAxesStage({
      ctx,
      config,
      cache,
      plan: createPivotBaseQueryPlan(config, columnDimensionAxes),
      columnDimensionAxes,
      columnAxesCapped: Object.values(columnAxes ?? {}).some(
        (values) => values.length > COLUMN_DIMENSION_VALUES_LIMIT,
      ),
    });
  });
}

/**
 * Stage 2: query axes values for the row dimension to create skeleton table
 * data and sort order, along with global and column wise totals.
 */
function createRowAxesStage(args: RowAxesStageArgs): Readable<PivotDataState> {
  const { ctx, config, cache, plan, columnDimensionAxes } = args;
  const { rowDimensionNames, colDimensionNames, measureNames, isFlat } = config;
  const onlyMeasureRows = hasOnlyMeasureRows(config);

  // The row axis is the first row dimension's values, or the static list of
  // measures when they are the only rows (see pivot-row-levels.ts)
  let rowAxesQuery: Readable<PivotAxesData | null> = readable(null);
  if (!isFlat && !onlyMeasureRows) {
    rowAxesQuery = getAxisForDimensions(
      ctx,
      config,
      rowDimensionNames.slice(0, 1),
      plan.sortFilteredMeasureBody,
      plan.whereFilter,
      plan.sortPivotBy,
      plan.timeRange,
      plan.rowAxisLimitToQuery,
      plan.rowOffset.toString(),
      true,
    );
  }

  // The global totals fill the totals row, or the totals column of the measure
  // rows when they are the only rows
  let globalTotalsQuery: AggregationQuery = readable(null);
  if (
    plan.displayTotalsRow ||
    (onlyMeasureRows &&
      config.pivot.showTotalsColumn !== false &&
      colDimensionNames.length)
  ) {
    globalTotalsQuery = createPivotAggregationRowQuery(
      ctx,
      config,
      plan.measureBody,
      [],
      config.whereFilter,
      [],
      "5000", // Using 5000 for cache hit
    );
  }

  // The totals-row query also provides the cells of the measure rows when
  // they are the only rows
  let totalsRowQuery: AggregationQuery = readable(null);
  if (
    (onlyMeasureRows || rowDimensionNames.length || colDimensionNames.length) &&
    measureNames.length &&
    !isFlat
  ) {
    totalsRowQuery = getTotalsRowQuery(ctx, config, columnDimensionAxes);
  }

  return derivedSwitch(
    [rowAxesQuery, globalTotalsQuery, totalsRowQuery],
    ([rowAxesResult, globalTotalsResponse, totalsRowResponse]) => {
      if (
        (globalTotalsResponse !== null && globalTotalsResponse?.isFetching) ||
        (totalsRowResponse !== null && totalsRowResponse?.isFetching) ||
        rowAxesResult?.isFetching
      ) {
        return {
          isFetching: true,
          data: cache.lastPivotData,
          columnDef: cache.lastPivotColumnDef,
          assembled: false,
          totalColumns: cache.lastTotalColumns,
          // Only a refetch of the same config, such as the next row page,
          // keeps the notice of the table it still shows.
          columnTruncation: cache.columnTruncationMap[plan.configKey],
          totalsRowData: plan.displayTotalsRow
            ? getTotalsRowSkeleton(config, columnDimensionAxes)
            : undefined,
        };
      }

      // check for errors in the responses
      const totalErrors = getErrorFromResponses([
        globalTotalsResponse,
        totalsRowResponse,
      ]);
      if (totalErrors.length || rowAxesResult?.error?.length) {
        return getErrorState(totalErrors.concat(rowAxesResult?.error || []));
      }

      // If there are no axes values, return an empty table
      if (
        (rowAxesResult?.data?.[plan.anchorDimension]?.length === 0 ||
          totalsRowResponse?.data?.data?.length === 0) &&
        plan.rowPage === 1
      ) {
        return {
          isFetching: false,
          data: [],
          columnDef: [],
          assembled: true,
          totalColumns: 0,
          totalsRowData: plan.displayTotalsRow ? {} : undefined,
        };
      }

      // When the measure rows are the only rows, the totals-row response
      // becomes those rows, one per measure. The totals row itself is not
      // shown, but a single-slot version of it keeps the column paging and the
      // cell filters in step with the layout of those rows.
      const layoutConfig = onlyMeasureRows
        ? withMeasureGroup(config, getBaseMeasureNames(config)[0])
        : config;
      // The totals row query asks for one combination past the limit, so a
      // result with exactly the limit is not taken for a capped one.
      const totalsRowCells = totalsRowResponse?.data?.data;
      const shownTotalsRowCells = totalsRowCells?.slice(
        0,
        COLUMN_COMBINATIONS_LIMIT,
      );
      const totalsRowData = getTotalsRow(
        layoutConfig,
        columnDimensionAxes,
        shownTotalsRowCells,
        onlyMeasureRows ? [] : globalTotalsResponse?.data?.data,
      );

      const limitedRowAxes: LimitedRowAxes = onlyMeasureRows
        ? {
            axesRowTotals: getMeasureRows(
              config,
              columnDimensionAxes,
              shownTotalsRowCells,
              globalTotalsResponse?.data?.data,
            ),
            hasMoreRows: false,
            rowDimensionValues: [],
          }
        : applyOutermostRowLimit(
            config,
            plan,
            rowAxesResult?.data?.[plan.anchorDimension] || [],
            rowAxesResult?.totals?.[plan.anchorDimension] || [],
          );

      return createCellDataStage({
        ...args,
        totalsRowData,
        limitedRowAxes,
        totalColumns: getTotalColumnCount(totalsRowData),
        columnQueriesCapped:
          args.columnAxesCapped ||
          (totalsRowCells?.length ?? 0) > COLUMN_COMBINATIONS_LIMIT,
      });
    },
  );
}

/**
 * Stage 3: for the visible axes values, query measure totals per row and the
 * cell data for the table body.
 */
function createCellDataStage(
  args: CellDataStageArgs,
): Readable<PivotDataState> {
  const {
    ctx,
    config,
    cache,
    plan,
    columnDimensionAxes,
    totalsRowData,
    limitedRowAxes,
    totalColumns,
    columnQueriesCapped,
  } = args;
  const { axesRowTotals, rowDimensionValues } = limitedRowAxes;
  const { rowDimensionNames, colDimensionNames, isFlat } = config;

  const rowMeasureTotalsQuery = getAxisQueryForMeasureTotals(
    ctx,
    config,
    plan.isMeasureSortAccessor,
    plan.sortAccessor,
    plan.anchorDimension,
    rowDimensionValues,
    // The rows' totals span the pivot's time range
    { start: config.time.timeStart, end: config.time.timeEnd },
  );

  let tableCellQuery: AggregationQuery = readable(null);
  let columnDef: ColumnDef<PivotDataRow>[] = [];
  let columnTruncation: PivotColumnTruncation | undefined;
  const onlyMeasureRows = hasOnlyMeasureRows(config);
  if (
    onlyMeasureRows ||
    isFlat ||
    colDimensionNames.length ||
    !rowDimensionNames.length
  ) {
    const slicedColumns = sliceColumnAxesDataForDef(
      config,
      columnDimensionAxes,
      totalsRowData,
    );

    // With measures on rows the table renders the value-slot columns the
    // pages hold, and no other combination of their values
    const columnDefTotals = slicedColumns.columnKeys
      ? Object.fromEntries(slicedColumns.columnKeys.map((key) => [key, null]))
      : totalsRowData;
    columnDef = getColumnDefForPivot(
      config,
      slicedColumns.axes,
      columnDefTotals,
    );

    // Capped column queries leave columns out even when every column they
    // returned is shown, as when a time dimension has more buckets than the
    // axis limit.
    if (
      slicedColumns.shownColumns < slicedColumns.totalColumns ||
      columnQueriesCapped
    ) {
      columnTruncation = {
        shown: slicedColumns.shownColumns,
        total: columnQueriesCapped ? undefined : slicedColumns.totalColumns,
      };
    }

    // The measure rows carry their cells already (see getMeasureRows), so
    // they only need the column definitions
    if (!onlyMeasureRows) {
      tableCellQuery = createTableCellQuery(
        ctx,
        config,
        columnDimensionAxes,
        totalsRowData,
        rowDimensionValues,
        isFlat ? NUM_ROWS_PER_PAGE.toString() : "5000",
        isFlat ? plan.rowOffset.toString() : "0",
      );
    }
  } else {
    columnDef = getColumnDefForPivot(
      config,
      columnDimensionAxes,
      totalsRowData,
    );
  }

  return derivedSwitch(
    [rowMeasureTotalsQuery, tableCellQuery],
    ([rowMeasureTotalsResult, tableCellResponse]) => {
      if (rowMeasureTotalsResult?.isFetching) {
        return {
          isFetching: true,
          data: cache.lastPivotData.length
            ? cache.lastPivotData
            : (axesRowTotals as PivotDataRow[]),
          columnDef,
          assembled: false,
          totalColumns,
          columnTruncation,
          totalsRowData: plan.displayTotalsRow ? totalsRowData : undefined,
        };
      }

      const tableCellQueryError = getErrorFromResponses([tableCellResponse]);
      if (tableCellQueryError.length || rowMeasureTotalsResult?.error?.length) {
        return getErrorState(
          tableCellQueryError.concat(rowMeasureTotalsResult?.error || []),
        );
      }

      const mergedRowTotals = mergeRowTotalsInOrder(
        rowDimensionValues,
        axesRowTotals,
        rowMeasureTotalsResult?.data?.[plan.anchorDimension] || [],
        rowMeasureTotalsResult?.totals?.[plan.anchorDimension] || [],
      );

      syncPivotCacheToConfig(cache, plan.configKey);

      const pivotSkeleton = getPivotSkeletonForPage(
        config,
        cache,
        mergedRowTotals as PivotDataRow[],
      );

      let isCellDataEmpty = false;
      let cellData = pivotSkeleton;
      // When cached expanded data exists for this config, keep showing it
      // instead of a loading state while the cell query refetches
      const hasCachedExpandedData = !!getCachedExpandedTable(
        cache,
        plan.configKey,
        plan.rowPage,
      );
      if (!hasCachedExpandedData && tableCellResponse !== null) {
        if (tableCellResponse.isFetching) {
          return {
            isFetching: true,
            data: isFlat ? cache.lastPivotData : pivotSkeleton,
            columnDef,
            assembled: false,
            totalColumns,
            columnTruncation,
            totalsRowData: plan.displayTotalsRow ? totalsRowData : undefined,
          };
        }
        cellData = (tableCellResponse.data?.data || []) as PivotDataRow[];
        isCellDataEmpty = cellData.length === 0;
      }

      const { pivotData } = assembleBasePivotData({
        anchorDimension: plan.anchorDimension,
        cache,
        cellData,
        columnDimensionAxes: columnDimensionAxes || {},
        config,
        configKey: plan.configKey,
        pivotSkeleton,
        rowDimensionValues: rowDimensionValues || [],
      });

      return createExpandedDataStage({
        ...args,
        columnDef,
        columnTruncation,
        pivotData,
        isCellDataEmpty,
      });
    },
  );
}

/**
 * Stage 4: query measure values for each expanded row, then assemble the
 * final table data and column definitions.
 * When the store queries only the rows the table has shown,
 * the stage runs again each time the table shows a new expanded row.
 */
function createExpandedDataStage(
  args: ExpandedDataStageArgs,
): Readable<PivotDataState> {
  // Each expanded row's query, kept for the stage's life,
  // so a row shown or filled in later doesn't rebuild the queries before it.
  const rowQueries = new Map<string, Readable<ExpandedRowMeasureValues>>();
  const shownRows = args.cache.shownRows;
  if (!shownRows) return createExpandedRowsStage(args, undefined, rowQueries);

  // Unlike derivedSwitch, this subscribes to the next stage before leaving the last,
  // so the queries both share keep an observer and aren't cancelled in flight.
  return readable<PivotDataState>(undefined, (set) => {
    let unsubscribeStage = () => {};
    const unsubscribeRows = shownRows.subscribe((rows) => {
      const unsubscribeLast = unsubscribeStage;
      unsubscribeStage = createExpandedRowsStage(
        args,
        rows,
        rowQueries,
      ).subscribe(set);
      unsubscribeLast();
    });
    return () => {
      unsubscribeRows();
      unsubscribeStage();
    };
  });
}

function createExpandedRowsStage(
  args: ExpandedDataStageArgs,
  shownRows: Set<string> | undefined,
  rowQueries: Map<string, Readable<ExpandedRowMeasureValues>>,
): Readable<PivotDataState> {
  const {
    ctx,
    config,
    cache,
    plan,
    columnDimensionAxes,
    totalsRowData,
    limitedRowAxes,
    totalColumns,
    columnDef,
    columnTruncation,
    pivotData,
    isCellDataEmpty,
  } = args;

  // The expanded rows in the data whose children can be queried.
  // A row nested under one whose sub rows haven't loaded yet isn't in the data.
  const getKeysToQuery = (data: PivotDataRow[]) =>
    getExpandedRowKeys(config.pivot, config.rowDimensionNames, data, {
      measureRows: getMeasureRowCount(config),
    }).filter((key) => !shownRows || shownRows.has(key));
  const queriedKeys = getKeysToQuery(pivotData);
  const queriedKeySet = new Set(queriedKeys);

  const expandedRowMeasureValuesQuery = queryExpandedRowMeasureValues(
    ctx,
    config,
    pivotData,
    queriedKeys,
    columnDimensionAxes,
    totalsRowData,
    rowQueries,
  );

  return derivedSwitch(
    expandedRowMeasureValuesQuery,
    (expandedRowMeasureValues) => {
      prepareNestedPivotData(pivotData, config.rowDimensionNames);
      let tableDataExpanded: PivotDataRow[] = pivotData;
      if (expandedRowMeasureValues?.length) {
        const queryErrors = getExpandedQueryErrors(expandedRowMeasureValues);
        if (queryErrors.length) return getErrorState(queryErrors);

        tableDataExpanded = addExpandedDataToPivot(
          config,
          pivotData,
          config.rowDimensionNames,
          columnDimensionAxes || {},
          expandedRowMeasureValues,
        );

        cacheExpandedPivotData(cache, config, tableDataExpanded);

        // The sub rows just filled in can hold expanded rows this pass didn't
        // query: children the expand level opens, rows expanded by hand before
        // the table was rebuilt from its top level, or rows a refresh put in
        // place of queried ones. Run the stage again on the filled data to
        // query them. The rerun queries every expanded row it finds, so this
        // ends once the filled data holds no new ones.
        if (
          getKeysToQuery(tableDataExpanded).some(
            (key) => !queriedKeySet.has(key),
          )
        ) {
          return createExpandedRowsStage(
            { ...args, pivotData: tableDataExpanded },
            shownRows,
            rowQueries,
          );
        }
      }

      const { data, activeCellFilters, reachedEndForRowData } =
        buildFinalPivotStateDetails({
          anchorDimension: plan.anchorDimension,
          columnDimensionAxes,
          config,
          data: tableDataExpanded,
          hasMoreRows: limitedRowAxes.hasMoreRows,
          isCellDataEmpty,
          rowDimensionValues: limitedRowAxes.rowDimensionValues,
          rowOffset: plan.rowOffset,
        });

      updatePivotDataCache(cache, {
        columnDef,
        columnTruncation,
        configKey: plan.configKey,
        data,
        measureNames: config.measureNames,
        rowPage: plan.rowPage,
        totalColumns,
      });

      return {
        isFetching: false,
        data,
        columnDef,
        assembled: true,
        activeCellFilters,
        totalColumns,
        columnTruncation,
        reachedEndForRowData,
        totalsRowData: plan.displayTotalsRow ? totalsRowData : undefined,
        columnDimensionAxes,
      };
    },
  );
}

/**
 * Returns a query for cell data for the initial table.
 * The table cell is sorted by the anchor dimension irrespective
 * of the sort config. The dimension axes values are sorted using
 * the config and values from this query are used to create the
 * table.
 */
export function createTableCellQuery(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  columnDimensionAxesData: Record<string, string[]> | undefined,
  totalsRow: PivotDataRow,
  rowDimensionValues: string[],
  limit = "5000",
  offset = "0",
) {
  const {
    rowDimensionNames,
    colDimensionNames,
    measureNames,
    isFlat,
    time,
    whereFilter,
  } = config;
  const anchorDimension: string | undefined = rowDimensionNames?.[0];

  const rowPage = config.pivot.rowPage;
  if (!isFlat && rowDimensionValues.length === 0 && rowPage > 1)
    return readable(null);

  let allDimensions = colDimensionNames;

  if (isFlat) {
    allDimensions = colDimensionNames.concat(rowDimensionNames);
  } else if (anchorDimension) {
    allDimensions = colDimensionNames.concat([anchorDimension]);
  }

  const dimensionBody = allDimensions.map((dimension) => {
    if (isTimeDimension(dimension, time.timeDimension)) {
      return {
        name: time.timeDimension,
        timeGrain: getTimeGrainFromDimension(dimension),
        timeZone: time.timeZone,
        alias: dimension,
      };
    } else return { name: dimension };
  });
  const measureBody: V1MetricsViewAggregationMeasure[] = measureNames.map(
    (m) => ({ name: m }),
  );

  // Flat tables produce one query for all row dimensions, so request URI
  // measures here for any row dimension that declares a `uri`.
  if (isFlat) {
    measureBody.push(...getUriMeasuresForDimensions(rowDimensionNames, config));
  }

  const { filters: filterForInitialTable, queryTimeFilters } =
    getFilterForPivotTable(
      config,
      columnDimensionAxesData,
      totalsRow,
      rowDimensionValues,
      anchorDimension,
    );

  const mergedFilter =
    mergeFilters(filterForInitialTable, whereFilter) ?? createAndExpression([]);

  let sortBy: V1MetricsViewAggregationSort[] = [];
  if (isFlat) {
    const sortConfig = config.pivot.sorting?.[0];
    // For flat tables, the sort id is directly the measure or dimension name.
    // A sort whose field left the pivot (it outlives the field in URLs,
    // bookmarks and reports) falls back to the default sort, since the
    // runtime rejects names that are not in the query.
    if (sortConfig && canSortPivotBy(sortConfig.id, config)) {
      sortBy = [
        {
          desc: sortConfig.desc,
          name: sortConfig.id,
        },
      ];
    } else {
      // Default sort if no sort config provided
      sortBy = [
        {
          desc: measureNames[0] ? true : false,
          name: measureNames[0] || allDimensions[0],
        },
      ];
    }
  } else {
    sortBy = [
      {
        desc: false,
        name: anchorDimension || measureNames[0],
      },
    ];
  }

  return concatAggregationQueries(
    queryTimeFilters.map((timeFilters) =>
      createPivotAggregationRowQuery(
        ctx,
        config,
        measureBody,
        dimensionBody,
        mergedFilter,
        sortBy,
        limit,
        offset,
        getTimeForQuery(time, timeFilters),
      ),
    ),
  );
}

function getEmptyState(isFetching: boolean): PivotDataState {
  return {
    isFetching,
    data: [],
    columnDef: [],
    assembled: false,
    totalColumns: 0,
  };
}

type Stores =
  | Readable<unknown>
  | [Readable<unknown>, ...Array<Readable<unknown>>]
  | Array<Readable<unknown>>;
type StoresValues<T> =
  T extends Readable<infer U>
    ? U
    : { [K in keyof T]: T[K] extends Readable<infer U> ? U : never };

/**
 * Like `derived`, but the callback can return either a plain value or
 * another store. A returned store is subscribed to and its values are
 * forwarded, so stages of dependent queries chain linearly instead of
 * nesting derived stores inside each other.
 */
function derivedSwitch<S extends Stores, T>(
  stores: S,
  fn: (values: StoresValues<S>) => T | Readable<T>,
): Readable<T> {
  return derived(stores, (values: StoresValues<S>, set: (value: T) => void) => {
    const result = fn(values);
    if (isReadable(result)) return result.subscribe(set);
    set(result);
  });
}

function isReadable<T>(value: T | Readable<T>): value is Readable<T> {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as Readable<T>).subscribe === "function"
  );
}

/**
 * Memoized version of the store. Currently, memoized by metrics view name.
 */
export const usePivotForExplore = memoizeMetricsStore<PivotDataStore>(
  (ctx: StateManagers) => {
    const pivotConfig = getPivotConfig(ctx);
    const pivotDashboardContext: PivotDashboardContext = {
      runtimeClient: ctx.runtimeClient,
      metricsViewName: ctx.metricsViewName,
      queryClient: ctx.queryClient,
      enabled: readable(!!ctx.dashboardStore),
    };
    return createPivotDataStore(pivotDashboardContext, pivotConfig, {
      queryShownRowsOnly: true,
    });
  },
);
