import {
  LOADING_CELL,
  MAX_ROW_EXPANSION_LIMIT,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_TOTALS_ROW_ID,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import {
  applyRowTotals,
  getDimensionEntriesForPath,
  getRowLevelKeys,
  hasMeasuresOnRows,
  withMeasureGroup,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-row-levels";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeRangeString } from "@rilldata/web-common/lib/time/types";
import type {
  V1Expression,
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationResponse,
  V1MetricsViewAggregationResponseDataItem,
} from "@rilldata/web-common/runtime-client";
import type { ConnectError } from "@connectrpc/connect";
import type { CreateQueryResult } from "@tanstack/svelte-query";
import { type Readable, derived, readable, writable } from "svelte/store";
import {
  createPivotAggregationRowQuery,
  getAxisForDimensions,
  getAxisQueryForMeasureTotals,
} from "./pivot-queries";
import {
  mergeRowTotalsInOrder,
  reduceTableCellDataIntoRows,
} from "./pivot-table-transformations";
import {
  getErrorFromResponses,
  getFilterForPivotTable,
  getSortFilteredMeasureBody,
  getSortForAccessor,
  getTimeForQuery,
  getTimeGrainFromDimension,
  isTimeDimension,
  mergeTimeStrings,
} from "./pivot-utils";
import type {
  PivotDashboardContext,
  PivotDataRow,
  PivotDataStoreConfig,
  PivotQueryError,
  TimeFilters,
} from "./types";

/**
 * Extracts and organizes dimension values from a nested array structure
 * based on a given dimensions and an expanded key.
 *
 * This function iterates over a key in the `expanded` object, which
 * indicates whether a particular path in the nested array is expanded.
 * For each expanded path, it navigates through the table data
 * following the path defined by the key (split into indices) and extracts
 * the dimension values at each level.
 */
export function getValuesForExpandedKey(
  tableData: PivotDataRow[],
  rowDimensions: string[],
  key: string,
): string[] {
  const dimensionValues: string[] = [];
  // The totals row is not part of the table data and has no dimension values.
  if (key === PIVOT_TOTALS_ROW_ID) return dimensionValues;

  const indices = key.split(".").map((index) => parseInt(index, 10));

  // Retrieve the value from the nested array
  let currentValue: PivotDataRow[] | undefined = tableData;

  indices.forEach((index, i) => {
    if (!currentValue?.[index]) {
      return;
    }
    dimensionValues.push(currentValue[index]?.[rowDimensions[i]] as string);
    currentValue = currentValue[index]?.subRows;
  });
  return dimensionValues;
}

/**
 * Returns a query for cell data for a sub table. The values are
 * sorted by anchor dimension so that then can be reduced into
 * rows optimally.
 */
export function createSubTableCellQuery(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  anchorDimension: string,
  columnDimensionAxesData: Record<string, string[]> | undefined,
  totalsRow: PivotDataRow,
  rowDimensionValues: string[],
  rowNestFilters: V1Expression,
  timeFilters: TimeFilters[],
) {
  const allDimensions = config.colDimensionNames.concat([anchorDimension]);

  const { time } = config;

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
  const measureBody = config.measureNames.map((m) => ({ name: m }));

  const { filters: filterForSubTable, timeFilters: colTimeFilters } =
    getFilterForPivotTable(
      config,
      columnDimensionAxesData,
      totalsRow,
      rowDimensionValues,
      anchorDimension,
    );

  const timeRange: TimeRangeString = getTimeForQuery(
    time,
    timeFilters.concat(colTimeFilters),
  );

  filterForSubTable.cond?.exprs?.push(...(rowNestFilters?.cond?.exprs ?? []));

  const sortBy = [
    {
      desc: false,
      name: anchorDimension,
    },
  ];
  return createPivotAggregationRowQuery(
    ctx,
    config,
    measureBody,
    dimensionBody,
    filterForSubTable,
    sortBy,
    "5000",
    "0",
    timeRange,
  );
}

interface ExpandedRowMeasureValues {
  isFetching: boolean;
  expandIndex: string;
  error?: PivotQueryError[];
  rowDimensionValues: string[];
  data: V1MetricsViewAggregationResponseDataItem[];
  totals: V1MetricsViewAggregationResponseDataItem[];
  hasMore?: boolean; // True if we got limit+1 results (indicates more data available)
  effectiveLimit?: number; // The limit that was applied to this query
  // The base measure the expanded rows belong to, when measures are on rows
  measure?: string;
}

export function getExpandedErrorState(
  errors: PivotQueryError[],
  expandIndex: string,
): ExpandedRowMeasureValues {
  return {
    isFetching: false,
    error: errors,
    expandIndex,
    rowDimensionValues: [],
    totals: [],
    data: [],
  };
}

/**
 * For each expanded row, create a query for the sub table
 * and return the query result along with the expanded row index
 * and the row dimension values
 */
export function queryExpandedRowMeasureValues(
  ctx: PivotDashboardContext,
  config: PivotDataStoreConfig,
  tableData: PivotDataRow[],
  columnDimensionAxesData: Record<string, string[]> | undefined,
  totalsRow: PivotDataRow,
): Readable<ExpandedRowMeasureValues[] | null> {
  const rowLevelKeys = getRowLevelKeys(config);
  const expanded = config.pivot.expanded;
  if (!tableData || Object.keys(expanded).length == 0) return readable(null);

  return derived(
    Object.keys(expanded)?.map((expandIndex) => {
      const nestLevel = expandIndex?.split(".")?.length;

      if (nestLevel >= rowLevelKeys.length)
        return readable({
          isFetching: false,
          expandIndex,
          rowDimensionValues: [],
          data: [],
          totals: [],
        });
      const anchorDimension = rowLevelKeys[nestLevel];
      const values = getValuesForExpandedKey(
        tableData,
        rowLevelKeys,
        expandIndex,
      );

      if (
        !anchorDimension ||
        !values.length ||
        values.some((v) => v === undefined || v === LOADING_CELL)
      )
        return readable({
          isFetching: true,
          expandIndex,
          rowDimensionValues: [],
          data: [],
          totals: [],
        });

      // With measures on rows the first level is the measure itself: the rows
      // nested below it query and render with that measure's group only (see
      // pivot-row-levels.ts).
      const rowMeasure = hasMeasuresOnRows(config) ? values[0] : undefined;
      const levelConfig =
        rowMeasure === undefined
          ? config
          : withMeasureGroup(config, rowMeasure);

      let measureBody: V1MetricsViewAggregationMeasure[] =
        levelConfig.measureNames.map((m) => ({ name: m }));
      if (measureBody.length === 0) {
        measureBody = [
          { name: "__count", builtinMeasure: "BUILTIN_MEASURE_COUNT" },
        ];
      }

      const rowNestTimeFilters: TimeFilters[] = [];
      const rowNestFilters = getDimensionEntriesForPath(config, values)
        .map(({ name, value }) => createInExpression(name, [value]))
        .filter((f) => {
          // We map first and filter later to ensure that dimensions are in order
          if (
            isTimeDimension(f.cond?.exprs?.[0].ident, config.time.timeDimension)
          ) {
            rowNestTimeFilters.push({
              timeStart: f.cond?.exprs?.[1].val as string,
              interval: getTimeGrainFromDimension(
                f.cond?.exprs?.[0].ident as string,
              ),
            });
            return false;
          } else return true;
        });

      let filterForRowDimensionAxes: V1Expression | undefined = undefined;
      if (rowNestFilters.length) {
        filterForRowDimensionAxes = createAndExpression(rowNestFilters);
      }

      const {
        where: measureWhere,
        sortPivotBy,
        timeRange: timeRangeSortedCol,
      } = getSortForAccessor(
        anchorDimension,
        levelConfig,
        columnDimensionAxesData,
      );

      const mergeRowAndSortFilters = mergeFilters(
        filterForRowDimensionAxes,
        measureWhere,
      );

      const timeRangeRow: TimeRangeString = getTimeForQuery(
        config.time,
        rowNestTimeFilters,
      );
      const timeRange = mergeTimeStrings(timeRangeRow, timeRangeSortedCol);

      const { sortFilteredMeasureBody, isMeasureSortAccessor, sortAccessor } =
        getSortFilteredMeasureBody(
          measureBody,
          sortPivotBy,
          mergeRowAndSortFilters,
        );

      const subTableMergedFilters =
        mergeFilters(filterForRowDimensionAxes, config.whereFilter) ??
        createAndExpression([]);

      // Get effective limit (local limit overrides global limit)
      const localLimit = config.pivot.nestedRowLimits?.[expandIndex];
      const effectiveLimit =
        localLimit ?? config.pivot.rowLimit ?? MAX_ROW_EXPANSION_LIMIT;

      // Query for limit+1 to detect if more data is available
      const queryLimit = (effectiveLimit + 1).toString();

      return derived(
        [
          writable(expandIndex),
          getAxisForDimensions(
            ctx,
            levelConfig,
            [anchorDimension],
            sortFilteredMeasureBody,
            subTableMergedFilters,
            sortPivotBy,
            timeRange,
            queryLimit,
            "0",
            true,
          ),
        ],
        ([expandIndex, subRowDimensions], axisSet) => {
          // Every result of a measure row's expansion carries its measure
          const set = (values: ExpandedRowMeasureValues) =>
            axisSet(
              rowMeasure === undefined
                ? values
                : { ...values, measure: rowMeasure },
            );

          if (subRowDimensions?.error?.length) {
            return set(
              getExpandedErrorState(subRowDimensions.error, expandIndex),
            );
          }
          if (subRowDimensions?.isFetching) {
            const rowMeasureValuesEmpty: ExpandedRowMeasureValues = {
              isFetching: true,
              expandIndex,
              rowDimensionValues: [],
              totals: [],
              data: [],
            };

            return set(rowMeasureValuesEmpty);
          }

          const subRowDimensionValues =
            subRowDimensions?.data?.[anchorDimension] || [];

          // Detect if more data is available (we got limit+1 results)
          const hasMore = subRowDimensionValues.length > effectiveLimit;

          // Trim to effective limit (remove the +1 row we fetched for detection)
          const trimmedValues = hasMore
            ? subRowDimensionValues.slice(0, effectiveLimit)
            : subRowDimensionValues;

          // Also trim the totals to match the trimmed values
          const allSubRowDimensionTotals =
            subRowDimensions?.totals?.[anchorDimension] || [];
          const subRowDimensionTotals = hasMore
            ? allSubRowDimensionTotals.slice(0, effectiveLimit)
            : allSubRowDimensionTotals;

          const subRowAxesQueryForMeasureTotals = getAxisQueryForMeasureTotals(
            ctx,
            levelConfig,
            isMeasureSortAccessor,
            sortAccessor,
            anchorDimension,
            trimmedValues,
            timeRangeRow,
            subTableMergedFilters,
          );

          let subTableQuery:
            | Readable<null>
            | CreateQueryResult<
                V1MetricsViewAggregationResponse,
                ConnectError
              > = readable(null);

          if (config.colDimensionNames.length) {
            subTableQuery = createSubTableCellQuery(
              ctx,
              levelConfig,
              anchorDimension,
              columnDimensionAxesData,
              totalsRow,
              trimmedValues,
              subTableMergedFilters,
              rowNestTimeFilters,
            );
          }

          return derived(
            [subRowAxesQueryForMeasureTotals, subTableQuery],
            ([subRowTotals, subTableData]) => {
              const subTableQueryError = getErrorFromResponses([subTableData]);
              if (subTableQueryError.length || subRowTotals?.error?.length) {
                const allErrors = subTableQueryError.concat(
                  subRowTotals?.error || [],
                );
                return getExpandedErrorState(allErrors, expandIndex);
              }
              if (subRowTotals?.isFetching) {
                const rowMeasureValueWithoutSubTable: ExpandedRowMeasureValues =
                  {
                    isFetching: true,
                    expandIndex,
                    rowDimensionValues: trimmedValues,
                    totals: [],
                    data: subTableData?.data?.data || [],
                    hasMore,
                    effectiveLimit,
                  };
                return rowMeasureValueWithoutSubTable;
              }

              const mergedRowTotals = mergeRowTotalsInOrder(
                trimmedValues,
                subRowDimensionTotals,
                subRowTotals?.data?.[anchorDimension] || [],
                subRowTotals?.totals?.[anchorDimension] || [],
              );

              if (!subTableData) {
                const rowMeasureValueWithoutSubTable: ExpandedRowMeasureValues =
                  {
                    isFetching: false,
                    expandIndex,
                    rowDimensionValues: trimmedValues,
                    totals: mergedRowTotals,
                    data: mergedRowTotals,
                    hasMore,
                    effectiveLimit,
                  };
                return rowMeasureValueWithoutSubTable;
              }

              if (subTableData?.isFetching) {
                const rowMeasureValueWithTotals: ExpandedRowMeasureValues = {
                  isFetching: true,
                  expandIndex,
                  rowDimensionValues: trimmedValues,
                  totals: mergedRowTotals,
                  data: subTableData?.data?.data || [],
                  hasMore,
                  effectiveLimit,
                };

                return rowMeasureValueWithTotals;
              }

              const rowMeasureValue: ExpandedRowMeasureValues = {
                isFetching: false,
                expandIndex,
                rowDimensionValues: trimmedValues,
                totals: mergedRowTotals,
                data: subTableData?.data?.data || [],
                hasMore,
                effectiveLimit,
              };
              return rowMeasureValue;
            },
          ).subscribe(set);
        },
      );
    }) ?? [],
    (combos: ExpandedRowMeasureValues[]) => {
      return combos;
    },
  );
}

/***
 * For each expanded row, add the sub table data to the pivot table
 * data at the correct position.
 *
 * Note: Since the nested dimension values are present in the outermost
 * dimension's column, their accessor is the same as the anchor dimension.
 * Therefore, we change the key of the nested dimension to the anchor.
 */
export function addExpandedDataToPivot(
  config: PivotDataStoreConfig,
  tableData: PivotDataRow[],
  rowDimensions: string[],
  columnDimensionAxes: Record<string, string[]>,
  expandedRowMeasureValues: ExpandedRowMeasureValues[],
): PivotDataRow[] {
  const pivotData = tableData;
  const numRowDimensions = rowDimensions.length;

  expandedRowMeasureValues.forEach((expandedRowData) => {
    const rowValues = expandedRowData.rowDimensionValues;

    if (rowValues.length === 0) return;

    // The rows nested under a measure row use that measure's group (see
    // pivot-row-levels.ts)
    const levelConfig =
      expandedRowData.measure === undefined
        ? config
        : withMeasureGroup(config, expandedRowData.measure);

    const indices = expandedRowData.expandIndex
      .split(".")
      .map((index) => parseInt(index, 10));

    let parent: PivotDataRow[] = pivotData; // Keep a reference to the parent array
    let lastIdx = 0;

    // Traverse the data array to the right position
    for (let i = 0; i < indices.length; i++) {
      if (!parent[indices[i]]) break;
      if (i < indices.length - 1) {
        const subRows = parent[indices[i]].subRows;
        if (!subRows) break;
        parent = subRows;
      }
      lastIdx = indices[i];
    }

    // Update the specific array at the position
    if (parent[lastIdx] && parent[lastIdx].subRows) {
      const anchorDimension = rowDimensions[indices.length];

      let skeletonSubTable: PivotDataRow[] = [
        { [anchorDimension]: LOADING_CELL },
      ];
      if (expandedRowData?.totals?.length) {
        skeletonSubTable = expandedRowData?.totals as PivotDataRow[];
      }

      let subTableData = skeletonSubTable;
      if (expandedRowData?.data?.length) {
        subTableData = reduceTableCellDataIntoRows(
          levelConfig,
          anchorDimension,
          rowValues,
          columnDimensionAxes,
          skeletonSubTable,
          expandedRowData?.data,
          true,
        );
      }

      const mappedSubRows =
        subTableData?.map((row) => {
          const newRow: PivotDataRow = {
            ...row,
            [rowDimensions[0]]: row[anchorDimension],
          };

          if (expandedRowData.measure !== undefined) {
            newRow[PIVOT_ROW_MEASURE_KEY] = expandedRowData.measure;
            applyRowTotals(newRow, config, expandedRowData.measure, row);
          }

          /**
           * Add sub rows to the new row if number of row dimensions
           * is greater than number of nest levels expanded except
           * for the last level
           */
          if (numRowDimensions - 1 > indices.length) {
            newRow.subRows = [{ [rowDimensions[0]]: LOADING_CELL }];
          }
          return newRow;
        }) || [];

      // Add "Show More" button row if more data is available and we're not at max limit (100)
      if (
        expandedRowData.hasMore &&
        expandedRowData.effectiveLimit &&
        expandedRowData.effectiveLimit < MAX_ROW_EXPANSION_LIMIT
      ) {
        mappedSubRows.push({
          [rowDimensions[0]]: SHOW_MORE_BUTTON,
          __currentLimit: expandedRowData.effectiveLimit,
        } as PivotDataRow);
      }

      parent[lastIdx].subRows = mappedSubRows;
    }
  });
  return pivotData;
}

export function getExpandedQueryErrors(
  expandedRowMeasureValues: ExpandedRowMeasureValues[],
): PivotQueryError[] {
  return expandedRowMeasureValues
    .flatMap((expandedRow) => expandedRow.error || [])
    .filter((error) => error !== undefined);
}
