import {
  itemsInTag,
  type TagIndex,
} from "@rilldata/web-common/components/menu/tag-utils";
import { buildExpandKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import { getValuesForExpandedKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expansion";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import { grainBucketCount } from "@rilldata/web-common/lib/time/new-grains";
import { getOffset } from "@rilldata/web-common/lib/time/transforms";
import {
  TimeOffsetType,
  type AvailableTimeGrain,
  type TimeRangeString,
} from "@rilldata/web-common/lib/time/types";
import type {
  MetricsViewSpecDimension,
  MetricsViewSpecMeasure,
  V1Expression,
  V1MetricsViewAggregationMeasure,
  V1MetricsViewAggregationResponse,
  V1MetricsViewAggregationSort,
} from "@rilldata/web-common/runtime-client";
import { connectCodeToHTTPStatus } from "@rilldata/web-common/lib/errors";
import type { ConnectError } from "@connectrpc/connect";
import type { QueryObserverResult } from "@tanstack/svelte-query";
import { DateTime, Interval } from "luxon";
import type { Column, Row } from "tanstack-table-8-svelte-5";
import type { PrecisionChipProps } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
import { getURIRequestMeasure } from "@rilldata/web-common/features/dashboards/dashboard-utils";
import {
  MAX_PIVOT_COMPARISON_MEASURES,
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_TOTAL_KEY,
  PIVOT_TOTALS_ROW_ID,
  SHOW_MORE_BUTTON,
} from "./pivot-constants";
import {
  getColumnFiltersForPage,
  NUM_COLUMNS_PER_PAGE,
} from "./pivot-infinite-scroll";
import { mergeFilters } from "./pivot-merge-filters";
import {
  getDimensionEntriesForPath,
  getRowLevelKeys,
} from "./pivot-row-levels";
import { canSortPivotBy } from "./pivot-sorting";
import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import {
  applyExactMeasures,
  mapEphemeralMeasuresForRequest,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  PivotChipType,
  type PivotChipData,
  type PivotDataRow,
  type PivotDataState,
  type PivotDataStoreConfig,
  type PivotFilter,
  type PivotNestLayout,
  type PivotQueryError,
  type PivotState,
  type PivotTimeColumnOrder,
  type PivotTimeConfig,
  type TimeFilters,
} from "./types";

/**
 * Returns URI request measures for the given row dimensions that declare a
 * `uri` in their spec. These resolve a per-value URL so dimension values can
 * be rendered as clickable links. Time dimensions are skipped since they
 * cannot have a URI.
 */
export function getUriMeasuresForDimensions(
  dimensionNames: string[],
  config: PivotDataStoreConfig,
): V1MetricsViewAggregationMeasure[] {
  return dimensionNames
    .filter(
      (name) =>
        !isTimeDimension(name, config.time.timeDimension) &&
        !!config.allDimensions.find((d) => d.name === name)?.uri,
    )
    .map((name) => getURIRequestMeasure(name));
}

/**
 * Construct a key for a pivot config to store expanded table data
 * in the cache
 */
export function getPivotConfigKey(config: PivotDataStoreConfig) {
  const {
    time,
    colDimensionNames,
    rowDimensionNames,
    measureNames,
    whereFilter,
    enableComparison,
    comparisonTime,
    pivot,
  } = config;

  const {
    sorting,
    tableMode: tableModeKey,
    rowLimit,
    outermostRowLimit,
  } = pivot;
  const showTotalsColumn = pivot.showTotalsColumn !== false;
  const showTotalsRow = pivot.showTotalsRow !== false;
  const timeKey = JSON.stringify(time);
  const sortingKey = JSON.stringify(sorting);
  const filterKey = JSON.stringify(whereFilter);
  const comparisonTimeKey = JSON.stringify(comparisonTime);
  const timeOrdersKey = JSON.stringify(getColumnTimeOrders(config));
  const dimsAndMeasures = rowDimensionNames
    .concat(measureNames, colDimensionNames)
    .join("_");
  // Ephemeral measure definitions are part of the key so editing an
  // expression (without renaming) refetches instead of serving cached data.
  const ephemeralMeasuresKey = JSON.stringify(config.ephemeralMeasures ?? []);
  // The exact selection is part of the key so switching a measure to exact
  // refetches instead of serving cached approximate rows.
  const exactMeasuresKey = JSON.stringify(config.exactMeasures ?? []);

  // The layout is part of the key: the same fields produce a different table
  // with the measures on rows.
  const layoutKey = config.measuresOnRows ? "_measures_on_rows" : "";

  return `${dimsAndMeasures}_${timeKey}_${sortingKey}_${timeOrdersKey}_${tableModeKey}_${filterKey}_${enableComparison}_${comparisonTimeKey}_${showTotalsColumn}_${showTotalsRow}_${rowLimit ?? "all"}_${outermostRowLimit ?? "none"}_${ephemeralMeasuresKey}_${exactMeasuresKey}${layoutKey}`;
}

/**
 * The order of each time column dimension of a nested table, keyed by its
 * alias in `colDimensionNames`. Pills in the default order are left out.
 */
export function getColumnTimeOrders(
  config: PivotDataStoreConfig,
): Record<string, PivotTimeColumnOrder> {
  if (config.isFlat) return {};
  const orders: Record<string, PivotTimeColumnOrder> = {};
  for (const chip of config.pivot.columns) {
    if (chip.type === PivotChipType.Time && chip.timeOrder === "desc") {
      orders[`${config.time.timeDimension}_rill_${chip.id}`] = "desc";
    }
  }
  return orders;
}

/**
 * Apply the time filters on global start and end time to get the
 * start and end time for the query
 */
export function getTimeForQuery(
  time: PivotTimeConfig,
  timeFilters: TimeFilters[],
): TimeRangeString {
  let { timeStart, timeEnd } = time;
  const { timeZone } = time;

  if (!timeStart || !timeEnd) {
    return { start: timeStart, end: timeEnd };
  }

  timeFilters.forEach((filter) => {
    const startTimeDt = new Date(filter.timeStart);
    let startTimeOfLastInterval: Date | undefined = undefined;

    if (filter.timeEnd) {
      startTimeOfLastInterval = new Date(filter.timeEnd);
    } else {
      startTimeOfLastInterval = startTimeDt;
    }

    const duration = TIME_GRAIN[filter.interval]?.duration;
    const endTimeDt = getOffset(
      startTimeOfLastInterval,
      duration,
      TimeOffsetType.ADD,
      timeZone,
    );

    if (startTimeDt > new Date(timeStart as string)) {
      timeStart = filter.timeStart;
    }
    if (endTimeDt < new Date(timeEnd as string)) {
      timeEnd = endTimeDt.toISOString();
    }
  });

  return { start: timeStart, end: timeEnd };
}

/**
 * Time filter spanning the given buckets of a time dimension,
 * from the first bucket through the end of the last one.
 */
export function getTimeFilterSpanningValues(
  dimension: string,
  values: string[],
): TimeFilters {
  const dates = values.map((d) => new Date(d).getTime());
  return {
    timeStart: new Date(Math.min(...dates)).toISOString(),
    timeEnd: new Date(Math.max(...dates)).toISOString(),
    interval: getTimeGrainFromDimension(dimension),
  };
}

/**
 * Splits buckets of a time dimension into groups, in time order, that each
 * span at most `maxBuckets` buckets from their first bucket through their last.
 */
export function groupTimeValuesBySpan(
  dimension: string,
  values: string[],
  timeZone: string,
  maxBuckets: number,
): string[][] {
  const grain = getTimeGrainFromDimension(dimension);
  const groups: string[][] = [];
  let groupStart: DateTime | undefined;
  const sortedValues = [...values].sort(
    (a, b) => new Date(a).getTime() - new Date(b).getTime(),
  );
  for (const value of sortedValues) {
    const time = DateTime.fromISO(value, { zone: timeZone });
    if (
      groupStart &&
      grainBucketCount(
        Interval.fromDateTimes(groupStart, time) as Interval<true>,
        grain,
      ) < maxBuckets
    ) {
      groups[groups.length - 1].push(value);
    } else {
      groups.push([value]);
      groupStart = time;
    }
  }
  return groups;
}

/**
 * Returns the intersection of two time ranges
 */
export function mergeTimeStrings(
  time1: TimeRangeString,
  time2: TimeRangeString,
): TimeRangeString {
  if (!time1.start || !time1.end) {
    return time2;
  }
  if (!time2.start || !time2.end) {
    return time1;
  }

  const start1 = new Date(time1.start);
  const start2 = new Date(time2.start);
  const end1 = new Date(time1.end);
  const end2 = new Date(time2.end);

  const start = start1 > start2 ? start1 : start2;
  const end = end1 < end2 ? end1 : end2;

  return {
    start: start.toISOString(),
    end: end.toISOString(),
  };
}

export function isTimeDimension(
  dimension: string | undefined,
  timeDimension: string,
) {
  if (!dimension) return false;
  return dimension.startsWith(`${timeDimension}_rill_`);
}

export function getTimeGrainFromDimension(dimension: string) {
  const grainLabel = dimension.split("_rill_")[1];
  return grainLabel as AvailableTimeGrain;
}

/**
 * Alternative to flexRender for performant rendering of cells
 */
export const cellComponent = (
  component: unknown,
  props: Record<string, unknown>,
) => ({
  component,
  props,
});

/**
 * Create a value to index map for a given array
 */
export function createIndexMap<T>(arr: T[]): Map<T, number> {
  const indexMap = new Map<T, number>();
  arr.forEach((element, index) => {
    indexMap.set(element, index);
  });
  return indexMap;
}

/**
 * Returns total number of columns for the table
 * excluding row and group totals columns
 */
export function getTotalColumnCount(totalsRow: PivotDataRow) {
  return Object.keys(totalsRow).length;
}

/***
 * Get filter to be applied on aggregrate query for table cells.
 * The cells take one query, or one per group of time rows (see below);
 * `queryTimeFilters` holds the time filters of each.
 */
export function getFilterForPivotTable(
  config: PivotDataStoreConfig,
  colDimensionAxes: Record<string, string[]> = {},
  totalsRow: PivotDataRow,
  rowDimensionValues: string[] = [],
  anchorDimension: string | undefined = undefined,
  yLimit = 100,
) {
  const { isFlat, time } = config;

  let rowFilters: V1Expression | undefined;
  if (
    anchorDimension &&
    !isFlat &&
    !isTimeDimension(anchorDimension, time.timeDimension)
  ) {
    rowFilters = createInExpression(
      anchorDimension,
      rowDimensionValues.slice(0, yLimit),
    );
  }

  const { filters: colFiltersForPage, timeFilters } = getColumnFiltersForPage(
    config,
    colDimensionAxes,
    totalsRow,
  );
  // A time anchor has no row filter, and its cell query would scan the whole
  // time range from the oldest bucket. With measures on rows the column page
  // is as wide as the single-measure layout's (see getColumnFiltersForPage),
  // so the queries cover the rows' buckets only, to stay within their limit.
  // A page covers at most NUM_COLUMNS_PER_PAGE column combinations, so a
  // query spans at most 5,000 / NUM_COLUMNS_PER_PAGE buckets. Rows sorted by a
  // measure can be scattered far apart, so they are queried in groups.
  let queryTimeFilters = [timeFilters];
  if (
    anchorDimension &&
    config.measuresOnRows &&
    !isFlat &&
    rowDimensionValues.length &&
    isTimeDimension(anchorDimension, time.timeDimension)
  ) {
    queryTimeFilters = groupTimeValuesBySpan(
      anchorDimension,
      rowDimensionValues.slice(0, yLimit),
      time.timeZone,
      Math.floor(5000 / NUM_COLUMNS_PER_PAGE),
    ).map((values) => [
      ...timeFilters,
      getTimeFilterSpanningValues(anchorDimension, values),
    ]);
  }

  const filters = createAndExpression([
    ...colFiltersForPage,
    ...(rowFilters ? [rowFilters] : []),
  ]);

  return { filters, queryTimeFilters };
}

/**
 * Create a nested accessor for a cell in the table.
 * This is used to map the cell data to the table data.
 *
 * Column names are converted to c0, c1, c2, etc.
 * Column values are converted to v0, v1, v2, etc.
 * Measure names are converted to m0, m1, m2, etc.
 */
export function getAccessorForCell(
  colDimensionNames: string[],
  colValuesIndexMaps: Map<string, number>[],
  numMeasures: number,
  cell: { [key: string]: string | number },
) {
  const nestedColumnValueAccessor = colDimensionNames
    .map((colName, i) => {
      let accessor = `c${i}`;

      const colValue = cell[colName] as string;
      const colValueIndex = colValuesIndexMaps[i].get(colValue);
      accessor += `v${colValueIndex}`;

      return accessor;
    })
    .join("_");

  return Array(numMeasures)
    .fill(null)
    .map((_, i) => `${nestedColumnValueAccessor}m${i}`);
}

/**
 * Extract the numbers after c and v in a accessor part string
 */
export function extractNumbers(str: string) {
  const indexOfC = str.indexOf("c");
  const indexOfV = str.indexOf("v");

  const numberAfterC = parseInt(str.substring(indexOfC + 1, indexOfV));
  const numberAfterV = parseInt(str.substring(indexOfV + 1));

  return { c: numberAfterC, v: numberAfterV };
}

export function sortAcessors(accessors: string[]) {
  function parseParts(str: string): number[] {
    // Extract all occurrences of patterns like c<num>v<num>
    const matches = str.match(/c(\d+)v(\d+)/g);
    if (!matches) {
      return [];
    }
    // Map each found pattern to its numeric components
    const parts: number[] = matches.flatMap((match) => {
      const result = /c(\d+)v(\d+)/.exec(match);
      if (!result) return [];
      const [, cPart, vPart] = result;
      return [parseInt(cPart, 10), parseInt(vPart, 10)]; // Convert to numbers for proper comparison
    });

    // Extract m<num> part
    const mPartMatch = str.match(/m(\d+)$/);
    if (mPartMatch) {
      parts.push(parseInt(mPartMatch[1], 10)); // Add m<num> part as a number
    }
    return parts;
  }

  return accessors.sort((a: string, b: string): number => {
    const partsA = parseParts(a);
    const partsB = parseParts(b);

    // Compare each part until a difference is found
    for (let i = 0; i < Math.max(partsA.length, partsB.length); i++) {
      const partA = partsA[i] || 0; // Default to 0 if undefined
      const partB = partsB[i] || 0; // Default to 0 if undefined
      if (partA !== partB) {
        return partA - partB;
      }
    }

    // If all parts are equal, consider them equal
    return 0;
  });
}

/**
 * Extract column dimension name/value pairs from a minimized accessor string.
 * Used by getFiltersForCell/getFiltersFromRow to combine with row dim entries
 * before passing to buildPivotFilter.
 */
function getColumnDimEntriesFromAccessor(
  config: PivotDataStoreConfig,
  accessor: string,
  columnDimensionAxes: Record<string, string[]> = {},
): Array<{ name: string; value: string }> {
  const { colDimensionNames } = config;
  const [accessorWithoutMeasure] = accessor.split("m");
  const accessorParts = accessorWithoutMeasure.split("_");

  if (accessorParts[0] === "") return [];

  return accessorParts.map((part) => {
    const { c, v } = extractNumbers(part);
    const name = colDimensionNames[c];
    const value = columnDimensionAxes[name][v];
    return { name, value };
  });
}

/**
 * Legacy wrapper: returns column filters as V1Expression + timeRange.
 * Still used by sorting and other non-click-to-filter code paths.
 */
function getColumnFiltersFromMinimizedAccessor(
  config: PivotDataStoreConfig,
  accessor: string,
  columnDimensionAxes: Record<string, string[]> = {},
) {
  const entries = getColumnDimEntriesFromAccessor(
    config,
    accessor,
    columnDimensionAxes,
  );

  const timeFilters: TimeFilters[] = [];
  const dimExprs: V1Expression[] = [];

  for (const { name, value } of entries) {
    if (isTimeDimension(name, config.time.timeDimension)) {
      timeFilters.push({
        timeStart: value,
        interval: getTimeGrainFromDimension(name),
      });
    } else {
      dimExprs.push(createInExpression(name, [value]));
    }
  }

  const filterForSort =
    dimExprs.length > 0 ? createAndExpression(dimExprs) : undefined;
  const timeRange: TimeRangeString = getTimeForQuery(config.time, timeFilters);
  return { filters: filterForSort, timeRange };
}

/**
 * Returns column dimension entries for a cell click, or an empty array
 * when the column is a row header dimension, a measure, or the table is flat.
 */
function getColumnDimEntries(
  config: PivotDataStoreConfig,
  colId: string,
  colDimensionAxes: Record<string, string[]>,
): Array<{ name: string; value: string }> {
  const { rowDimensionNames, measureNames, isFlat } = config;
  const firstDimension = rowDimensionNames?.[0];
  if (
    firstDimension === colId ||
    measureNames.includes(colId) ||
    colId === PIVOT_ROW_HEADER_KEY ||
    colId.startsWith(PIVOT_ROW_TOTAL_KEY) ||
    isFlat
  ) {
    return [];
  }
  return getColumnDimEntriesFromAccessor(config, colId, colDimensionAxes);
}

/**
 * For a given accessor created by getAccessorForCell, get the filter
 * that can be applied to the table to get sorted data based on the
 * accessor.
 */
export function getSortForAccessor(
  anchorDimension: string,
  config: PivotDataStoreConfig,
  columnDimensionAxes: Record<string, string[]> = {},
): {
  where?: V1Expression;
  sortPivotBy: V1MetricsViewAggregationSort[];
  timeRange: TimeRangeString;
  // Set when the sort is by a measure under a column value: `where`,
  // `timeRange` or both then narrow the sort to that column.
  sortsByColumnValue?: boolean;
} {
  let sortPivotBy: V1MetricsViewAggregationSort[] = [];

  const defaultTimeRange = {
    start: config.time.timeStart,
    end: config.time.timeEnd,
  };

  const sorting = config.pivot?.sorting?.[0];
  // No sort to apply for a flat table (its cell query sorts) or when the
  // sort's field is no longer in the pivot: a sort outlives its field in
  // URLs, bookmarks and reports, and the runtime rejects unknown names.
  if (!sorting || config.isFlat || !canSortPivotBy(sorting.id, config)) {
    return {
      sortPivotBy,
      timeRange: defaultTimeRange,
    };
  }

  const { rowDimensionNames, measureNames } = config;
  const accessor = sorting.id;

  // For the first column, the accessor is the row dimension name, or the
  // shared row-header key when measures are on rows
  const firstDimension = rowDimensionNames?.[0];
  if (firstDimension === accessor || accessor === PIVOT_ROW_HEADER_KEY) {
    sortPivotBy = [
      {
        desc: sorting.desc,
        name: anchorDimension,
      },
    ];
    return {
      sortPivotBy,
      timeRange: defaultTimeRange,
    };
  }

  // For the row totals, the accessor is the measure name. With measures on
  // rows it is the totals key with the companion's suffix, and the measures of
  // the config are the group of the row's measure (see pivot-row-levels.ts).
  const rowTotalMeasure = accessor.startsWith(PIVOT_ROW_TOTAL_KEY)
    ? measureNames.find(
        (name) =>
          name ===
          `${measureNames[0]}${accessor.slice(PIVOT_ROW_TOTAL_KEY.length)}`,
      )
    : undefined;
  if (measureNames.includes(accessor) || rowTotalMeasure) {
    sortPivotBy = [
      {
        desc: sorting.desc,
        name: rowTotalMeasure ?? accessor,
      },
    ];
    return {
      sortPivotBy,
      timeRange: defaultTimeRange,
    };
  }

  const measureIndex = accessor.split("m")[1];
  const { filters, timeRange } = getColumnFiltersFromMinimizedAccessor(
    config,
    accessor,
    columnDimensionAxes,
  );

  const measureName = measureNames[parseInt(measureIndex)];

  if (measureName) {
    sortPivotBy = [
      {
        desc: sorting.desc,
        name: measureName,
      },
    ];
  }

  return {
    where: filters,
    sortPivotBy,
    timeRange,
    sortsByColumnValue: true,
  };
}

export function getFilterForMeasuresTotalsAxesQuery(
  config: PivotDataStoreConfig,
  anchorDimension: string,
  rowDimensionValues: string[],
): V1Expression | undefined {
  if (isTimeDimension(anchorDimension, config.time.timeDimension)) {
    return config.whereFilter;
  }
  const rowFilters = createAndExpression([
    createInExpression(anchorDimension, rowDimensionValues),
  ]);
  const mergedFilters = mergeFilters(rowFilters, config.whereFilter);

  return mergedFilters;
}

export function prepareMeasureForComparison(
  measures: V1MetricsViewAggregationMeasure[],
): V1MetricsViewAggregationMeasure[] {
  return measures.map((measure) => {
    if (measure.name?.endsWith(COMPARISON_PERCENT)) {
      return {
        ...measure,
        comparisonRatio: {
          measure: measure.name.replace(COMPARISON_PERCENT, ""),
        },
      };
    } else if (measure.name?.endsWith(COMPARISON_DELTA)) {
      return {
        ...measure,
        comparisonDelta: {
          measure: measure.name.replace(COMPARISON_DELTA, ""),
        },
      };
    }

    return measure;
  });
}

/**
 * Maps plain measure names to request measures: comparison-suffixed names get
 * their comparison compute, ephemeral measure names get the `expression`
 * compute carrying their definition, and exact measures (and the comparison
 * measures derived from them) get `exact: true`.
 */
export function prepareMeasuresForRequest(
  measures: V1MetricsViewAggregationMeasure[],
  ephemeralMeasures: EphemeralMeasureDef[] | undefined,
  exactMeasures?: Iterable<string>,
): V1MetricsViewAggregationMeasure[] {
  return applyExactMeasures(
    mapEphemeralMeasuresForRequest(
      prepareMeasureForComparison(measures),
      ephemeralMeasures,
    ),
    exactMeasures ? new Set(exactMeasures) : undefined,
  );
}

/**
 * The precision chip of a pivot column header. Only the main measure columns
 * get one: their delta and percent companions share the base measure in their
 * column meta but are named with a comparison suffix.
 */
export function precisionForColumn(
  column: Column<PivotDataRow, unknown>,
  precisionFor:
    | ((measureName: string) => PrecisionChipProps | undefined)
    | undefined,
): PrecisionChipProps | undefined {
  if (!precisionFor) return undefined;
  const measureName = column.columnDef.meta?.measureName;
  const columnName = (column.columnDef as { name?: string }).name;
  if (!measureName || columnName !== measureName) return undefined;
  return precisionFor(measureName);
}

export function canEnablePivotComparison(
  pivotState: PivotState,
  comparisonStart: string | Date | undefined,
) {
  // Disable if there are too many measures to compare. The measures sit in
  // the columns, or in the rows when measures are on rows.
  const measureCount =
    splitPivotChips(pivotState.columns).measure.length +
    splitPivotChips(pivotState.rows).measure.length;
  if (measureCount > MAX_PIVOT_COMPARISON_MEASURES) {
    return false;
  }
  // Disable if time comparison is not present
  if (!comparisonStart) {
    return false;
  }

  return true;
}

/**
 * Whether the pivot's fields show any data: a measure, or row dimensions without column dimensions.
 * It takes the counts after a flat table's dimension columns are moved into rows, as `getPivotConfig` does.
 */
export function pivotShowsData({
  rowDimensions,
  columnDimensions,
  measures,
}: {
  rowDimensions: number;
  columnDimensions: number;
  measures: number;
}): boolean {
  if (measures > 0) return true;
  return rowDimensions > 0 && columnDimensions === 0;
}

/**
 * A sort by a measure under a column value orders the rows by that measure
 * alone, narrowed to the column by a filter, a time range or both. Its values
 * are not the rows' totals, so `isMeasureSortAccessor` tells the caller to
 * query those separately (see getAxisQueryForMeasureTotals).
 */
export function getSortFilteredMeasureBody(
  measureBody: V1MetricsViewAggregationMeasure[],
  sortPivotBy: V1MetricsViewAggregationSort[],
  measureWhere: V1Expression | undefined,
  sortsByColumnValue: boolean | undefined,
) {
  let sortFilteredMeasureBody: V1MetricsViewAggregationMeasure[] = measureBody;
  let isMeasureSortAccessor = false;
  let sortAccessor: string | undefined = undefined;

  if (sortPivotBy.length && sortsByColumnValue) {
    sortAccessor = sortPivotBy[0]?.name;

    isMeasureSortAccessor = measureBody.some((m) => m.name === sortAccessor);
    if (isMeasureSortAccessor && sortAccessor) {
      sortFilteredMeasureBody = [{ name: sortAccessor, filter: measureWhere }];
      // A comparison resolves its base measure from the metrics view or from
      // the same query, so an ad hoc base has to come along. Without a measure
      // filter (a time column narrows the time range) the query can hold both,
      // and it takes any base along, which is harmless for a metrics view
      // measure. canSortPivotBy rules out the filtered case for an ad hoc base.
      const suffix = [COMPARISON_DELTA, COMPARISON_PERCENT].find((suffix) =>
        sortAccessor?.endsWith(suffix),
      );
      if (!measureWhere && suffix) {
        sortFilteredMeasureBody = [
          { name: sortAccessor.slice(0, -suffix.length) },
          { name: sortAccessor },
        ];
      }
    }
  }

  return { sortFilteredMeasureBody, isMeasureSortAccessor, sortAccessor };
}

export function getValuesForFlatTable(
  tableData: PivotDataRow[],
  rowDimensions: string[],
  rowId: string,
): string[] {
  // The totals row is not part of the table data and has no dimension values.
  if (rowId === PIVOT_TOTALS_ROW_ID) return [];

  const row = tableData?.find(
    (candidate) =>
      buildExpandKey(
        rowDimensions,
        rowDimensions.map((dim) => candidate[dim]),
      ) === rowId,
  );
  if (!row) return [];

  return rowDimensions
    .filter((dim) => dim in row)
    .map((dim) => row[dim] as string);
}

/**
 * Shared core for all pivot filter builders. Takes dimension name/value pairs,
 * separates time dimensions into TimeFilters, creates IN expressions for the rest,
 * and computes the narrowed time range.
 *
 * The returned expression describes only the clicked element; the dashboard's
 * global where filter is deliberately left out. Click-to-filter reads these
 * expressions back to decide which dimension values to toggle, so folding the
 * global filter in here would make deselecting a pivot cell also drop unrelated
 * global filters. Callers that query data with the result (the rows viewer)
 * merge config.whereFilter themselves.
 *
 * Every public getFiltersFor* function delegates here after extracting its
 * dimension entries from whichever data source it uses (value-based rowId,
 * direct rowData, column header path, etc.).
 */
export function buildPivotFilter(
  config: PivotDataStoreConfig,
  dimEntries: Array<{ name: string; value: string | null }>,
): PivotFilter {
  const timeFilters: TimeFilters[] = [];
  const dimExprs: V1Expression[] = [];

  for (const { name, value } of dimEntries) {
    const expr = createInExpression(name, [value]);
    if (isTimeDimension(name, config.time.timeDimension)) {
      timeFilters.push({
        timeStart: value as string,
        interval: getTimeGrainFromDimension(name),
      });
    } else {
      dimExprs.push(expr);
    }
  }

  const dimFilter =
    dimExprs.length > 0 ? createAndExpression(dimExprs) : undefined;
  const timeRange = getTimeForQuery(config.time, timeFilters);

  return { filters: dimFilter, timeRange };
}

export function getFiltersForCell(
  config: PivotDataStoreConfig,
  rowId: string,
  colId: string,
  colDimensionAxes: Record<string, string[]> = {},
  tableData: PivotDataRow[],
  upToDimensionIndex?: number,
): PivotFilter {
  const { rowDimensionNames, isFlat } = config;

  let rowEntries: Array<{ name: string; value: string }>;
  if (isFlat) {
    let values = getValuesForFlatTable(tableData, rowDimensionNames, rowId);
    if (upToDimensionIndex !== undefined && upToDimensionIndex >= 0) {
      values = values.slice(0, upToDimensionIndex + 1);
    }
    rowEntries = values.map((value, index) => ({
      name: rowDimensionNames[index],
      value,
    }));
  } else {
    // The path lists the header value at every depth. With measures on rows
    // the last level is the measure, which has no dimension to filter by.
    const values = getValuesForExpandedKey(
      tableData,
      getRowLevelKeys(config),
      rowId,
    );
    rowEntries = getDimensionEntriesForPath(config, values);
  }

  const colEntries = getColumnDimEntries(config, colId, colDimensionAxes);
  return buildPivotFilter(config, [...rowEntries, ...colEntries]);
}

/**
 * Like getFiltersForCell but reads dimension values directly from a
 * PivotDataRow object instead of doing parseInt(rowId) array indexing.
 * This makes selections stable across sorting and data refreshes.
 */
export function getFiltersFromRow(
  config: PivotDataStoreConfig,
  rowData: PivotDataRow,
  colId: string,
  colDimensionAxes: Record<string, string[]> = {},
  upToDimensionIndex?: number,
): PivotFilter {
  let dimNames = config.rowDimensionNames;
  if (upToDimensionIndex !== undefined && upToDimensionIndex >= 0) {
    dimNames = config.rowDimensionNames.slice(0, upToDimensionIndex + 1);
  }

  const rowEntries: Array<{ name: string; value: string | null }> = [];
  for (const dim of dimNames) {
    const val = rowData[dim];
    if (val === undefined) continue;
    if (val === null) {
      rowEntries.push({ name: dim, value: null });
    } else if (typeof val === "string" || typeof val === "number") {
      rowEntries.push({ name: dim, value: String(val) });
    }
  }

  const colEntries = getColumnDimEntries(config, colId, colDimensionAxes);
  return buildPivotFilter(config, [...rowEntries, ...colEntries]);
}

export function getErrorFromResponse(
  queryResult: QueryObserverResult<
    V1MetricsViewAggregationResponse,
    ConnectError
  >,
): PivotQueryError {
  const err = queryResult?.error;
  const statusCode = err ? connectCodeToHTTPStatus(err.code) : null;
  const message = err?.rawMessage || err?.message;
  return { statusCode, message };
}

export function getErrorFromResponses(
  queryResults: (QueryObserverResult<
    V1MetricsViewAggregationResponse,
    ConnectError
  > | null)[],
): PivotQueryError[] {
  return queryResults
    .filter((result) => result?.isError)
    .map(getErrorFromResponse);
}

export function getErrorState(errors: PivotQueryError[]): PivotDataState {
  return {
    error: errors,
    isFetching: false,
    data: [],
    columnDef: [],
    assembled: false,
    totalColumns: 0,
  };
}

export function isElement(target: EventTarget | null): target is HTMLElement {
  return target instanceof HTMLElement;
}

export function splitPivotChips(data: PivotChipData[]): {
  dimension: PivotChipData[];
  measure: PivotChipData[];
} {
  return {
    dimension: data?.filter((c) => c.type !== PivotChipType.Measure) || [],
    measure: data?.filter((c) => c.type === PivotChipType.Measure) || [],
  };
}

/**
 * Check if a row is a "show more" button row by inspecting the first cell value
 */
export function isShowMoreRow(row: Row<PivotDataRow>): boolean {
  const firstCell = row?.getVisibleCells()?.[0];
  return firstCell?.getValue() === SHOW_MORE_BUTTON;
}

/**
 * Project a dimension or measure spec into the PivotChipData shape used by
 * the sidebar and bulk-add paths. Mirrors the projection in
 * state-managers/selectors/pivot.ts so chips look identical regardless of
 * whether they came from drag-and-drop or a tag bulk-add.
 */
export function dimensionToChipData(
  d: MetricsViewSpecDimension,
): PivotChipData {
  return {
    id: d.name || d.column || "Unknown",
    title: d.displayName || d.name || d.column || "Unknown",
    type: PivotChipType.Dimension,
    description: d.description,
  };
}

export function measureToChipData(m: MetricsViewSpecMeasure): PivotChipData {
  return {
    id: m.name || "Unknown",
    title: m.displayName || m.name || "Unknown",
    type: PivotChipType.Measure,
    description: m.description,
  };
}

/**
 * Split the items in a tag into dimension chips and measure chips, preserving
 * spec order. Used by the pivot sidebar's bulk-add actions: "Add all to rows"
 * consumes the dimensions output, "Add all to columns" concatenates both, and
 * "Auto-arrange" routes each list to its natural zone.
 */
export function splitTagItems(
  tagName: string,
  dimensionTagIndex: TagIndex,
  measureTagIndex: TagIndex,
): { dimensions: PivotChipData[]; measures: PivotChipData[] } {
  const dimensions = itemsInTag(dimensionTagIndex, tagName).map((d) =>
    dimensionToChipData(d as MetricsViewSpecDimension),
  );
  const measures = itemsInTag(measureTagIndex, tagName).map((m) =>
    measureToChipData(m as MetricsViewSpecMeasure),
  );
  return { dimensions, measures };
}

/**
 * Append new chips to a zone, skipping any whose id already exists in the
 * zone or in the opposite zone. Used for tag bulk-add when the caller has
 * access to both zones (cross-zone dedup keeps a dimension from appearing
 * in both rows and columns). Returns a new array; preserves the original
 * order of the zone followed by the new items.
 */
export function appendChipsToZone(
  zoneItems: PivotChipData[],
  otherZoneItems: PivotChipData[],
  newItems: PivotChipData[],
): PivotChipData[] {
  const existing = new Set([
    ...zoneItems.map((c) => c.id),
    ...otherZoneItems.map((c) => c.id),
  ]);
  const additions: PivotChipData[] = [];
  for (const item of newItems) {
    if (existing.has(item.id)) continue;
    existing.add(item.id);
    additions.push(item);
  }
  return [...zoneItems, ...additions];
}

/**
 * Replace a zone's contents with new chips, removing those chips' ids from
 * the opposite zone so a dimension never appears in both zones at once.
 */
export function replaceZoneCleaningOther(
  newItems: PivotChipData[],
  otherZoneItems: PivotChipData[],
): { zone: PivotChipData[]; other: PivotChipData[] } {
  const ids = new Set(newItems.map((v) => v.id));
  return {
    zone: newItems,
    other: otherZoneItems.filter((c) => !ids.has(c.id)),
  };
}

/**
 * The columns of a flat table made from a nested table's rows and columns.
 * A flat table has no rows and no measure axis, so every field becomes a
 * column: the dimensions of both zones, then their measures.
 */
export function flattenPivotChips(
  rows: PivotChipData[],
  columns: PivotChipData[],
): PivotChipData[] {
  const splitRows = splitPivotChips(rows);
  const splitColumns = splitPivotChips(columns);
  return [
    ...splitColumns.dimension,
    ...splitRows.dimension,
    ...splitColumns.measure,
    ...splitRows.measure,
  ];
}

/**
 * The rows and columns of a nested table made from a flat table's columns,
 * which hold every field. The current chips are placed as the nested table
 * had them before it was flattened (`lastNest`): its row dimensions that are
 * still there come back to the rows, in their order, and the measures go to
 * the axis they were on, with any added meanwhile. Without an earlier layout,
 * the dimensions become the rows.
 */
export function unflattenPivotChips(
  columns: PivotChipData[],
  lastNest: PivotNestLayout | null,
): { rows: PivotChipData[]; columns: PivotChipData[] } {
  const { dimension, measure } = splitPivotChips(columns);
  if (!lastNest) return { rows: dimension, columns: measure };

  // The saved position of every flat chip that was a row. A time chip's id
  // is its grain, so a time chip whose grain changed while flat takes the
  // place of a saved time row that no chip matches any more.
  const flatIds = new Set(columns.map((chip) => chip.id));
  const rowOrder = new Map<string, number>();
  lastNest.rows.forEach((row, i) => {
    if (flatIds.has(row.id)) rowOrder.set(row.id, i);
  });
  const regrainedRows = lastNest.rows
    .map((row, i) => ({ row, i }))
    .filter(
      ({ row }) => row.type === PivotChipType.Time && !rowOrder.has(row.id),
    );
  for (const chip of dimension) {
    if (chip.type !== PivotChipType.Time || rowOrder.has(chip.id)) continue;
    const saved = regrainedRows.shift();
    if (saved) rowOrder.set(chip.id, saved.i);
  }
  const order = (chips: PivotChipData[]) =>
    chips
      .filter((chip) => rowOrder.has(chip.id))
      .sort((a, b) => rowOrder.get(a.id)! - rowOrder.get(b.id)!);
  const rowDimensions = order(dimension);
  const columnDimensions = dimension.filter((chip) => !rowOrder.has(chip.id));
  if (!lastNest.measuresOnRows) {
    return {
      rows: rowDimensions,
      columns: [...columnDimensions, ...measure],
    };
  }
  // The measures on rows keep their order, after the row dimensions, and
  // measures added while flat follow them
  return {
    rows: [
      ...rowDimensions,
      ...order(measure),
      ...measure.filter((chip) => !rowOrder.has(chip.id)),
    ],
    columns: columnDimensions,
  };
}

/**
 * The rows and columns after the rows zone changed. Measures are one axis, so
 * a measure placed in the rows pulls every other measure out of the columns,
 * and the measures follow the row dimensions as one block: they are the
 * innermost row level (see pivot-row-levels.ts), as they are the innermost
 * column level in the columns.
 */
export function placePivotRows(
  rows: PivotChipData[],
  columns: PivotChipData[],
): { rows: PivotChipData[]; columns: PivotChipData[] } {
  const { dimension: dimensions, measure: measures } = splitPivotChips(rows);
  if (!measures.length) return { rows: dimensions, columns };

  const placed = new Set(measures.map((m) => m.id));
  const movedFromColumns = splitPivotChips(columns).measure.filter(
    (m) => !placed.has(m.id),
  );
  return {
    rows: [...dimensions, ...measures, ...movedFromColumns],
    columns: columns.filter((c) => c.type !== PivotChipType.Measure),
  };
}

/**
 * The rows and columns after the columns zone changed: a measure placed in the
 * columns pulls every other measure out of the rows, so the measures are
 * never split across the two zones.
 */
export function placePivotColumns(
  columns: PivotChipData[],
  rows: PivotChipData[],
): { rows: PivotChipData[]; columns: PivotChipData[] } {
  const { measure: measures } = splitPivotChips(columns);
  const rowMeasures = splitPivotChips(rows).measure;
  if (!measures.length || !rowMeasures.length) return { rows, columns };

  const placed = new Set(measures.map((m) => m.id));
  return {
    rows: rows.filter((c) => c.type !== PivotChipType.Measure),
    columns: [...columns, ...rowMeasures.filter((m) => !placed.has(m.id))],
  };
}

/**
 * Names the values of a dimension in English, for copy such as "Show more cities":
 * the last word of the label is pluralized and words in title case are lowercased.
 * Acronyms keep their case ("Landing Page URL" gives "landing page URLs"),
 * and a label that already ends in a plural is kept ("Tags" gives "tags").
 * Labels that don't end in a Latin letter come back unchanged.
 */
export function pluralDimensionLabel(label: string): string {
  const words = label.trim().split(/\s+/);
  const last = words.pop() ?? "";
  if (!/[a-z]$/i.test(last)) return label;

  const caps = last === last.toUpperCase();
  const suffix = (s: string) => (caps ? s.toUpperCase() : s);
  let plural: string;
  if (/[^aeiou]y$/i.test(last)) {
    plural = last.slice(0, -1) + suffix("ies");
  } else if (/is$/i.test(last) && !caps) {
    plural = last.slice(0, -2) + "es";
  } else if (/(ss|us|x|z|ch|sh)$/i.test(last) && !caps) {
    plural = last + "es";
  } else if (/s$/i.test(last)) {
    plural = last;
  } else {
    plural = last + "s";
  }

  // Title-case words read as common nouns in a sentence; acronyms keep their case.
  const lower = (word: string) =>
    /^[A-Z][a-z]/.test(word) ? word.toLowerCase() : word;
  return [...words, plural].map(lower).join(" ");
}
