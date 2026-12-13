import type {
  PivotDataRow,
  PivotDataStoreConfig,
  TimeFilters,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  getRowMeasureSlotAccessor,
  hasMeasuresOnRows,
} from "./pivot-row-levels";
import { parseNestedAccessor } from "./pivot-sorting";
import {
  getTimeFilterSpanningValues,
  isTimeDimension,
  sortAcessors,
} from "./pivot-utils";

/**
 * We need to make sure that when we update these limits, we also update the
 * limit of the query in `pivot-data-store.ts`
 */
export const NUM_COLUMNS_PER_PAGE = 50;
export const NUM_ROWS_PER_PAGE = 50;

function getColumnsPerPage(config: PivotDataStoreConfig) {
  return config.enableComparison
    ? NUM_COLUMNS_PER_PAGE * 3
    : NUM_COLUMNS_PER_PAGE;
}

/**
 * Whether the column pages hold value-slot columns: measures on rows under
 * row dimensions, whose cells a cell query fetches for each page. The
 * measure rows alone come from the totals-row query, whose single-slot totals
 * row already has one key per column (see pivot-data-store.ts), and page as
 * the measures on columns do.
 */
function pagesValueSlots(config: PivotDataStoreConfig): boolean {
  return hasMeasuresOnRows(config) && config.rowDimensionNames.length > 0;
}

/**
 * The leaf columns of the totals row, in column order. The totals row has a
 * cell per measure under each column value; with measures on rows those
 * measures share one column per value slot (see pivot-row-levels.ts), so the
 * page counts those columns rather than the cells.
 */
function getSortedColumnKeys(
  config: PivotDataStoreConfig,
  totalsRow: PivotDataRow,
) {
  const { measureNames, rowDimensionNames } = config;

  const allColumnKeys = totalsRow ? Object.keys(totalsRow) : [];
  let colHeaderKeys = allColumnKeys.filter(
    (key) => !(measureNames.includes(key) || rowDimensionNames[0] === key),
  );
  if (pagesValueSlots(config)) {
    colHeaderKeys = [
      ...new Set(
        colHeaderKeys.map((key) => getRowMeasureSlotAccessor(config, key)),
      ),
    ];
  }
  return sortAcessors(colHeaderKeys);
}

/**
 * Parse a column accessor such as `c0v3_c1v0m2` into the index of each
 * column dimension and of its value.
 */
function getColumnValueIndices(accessor: string) {
  return parseNestedAccessor(accessor)?.columns ?? [];
}

/**
 * The column pages of a pivot with measures on rows: its value-slot columns
 * (see getSortedColumnKeys) in column order, at most a page's worth each.
 * A page's cell query narrows every column dimension to the range of values
 * its columns hold (see getColumnFiltersForPage), so it also returns the
 * combinations inside those ranges that the page leaves out, as days a
 * country has no data for. A page ends before those ranges cover more than
 * NUM_COLUMNS_PER_PAGE combinations, which keeps the cell query's rows (row
 * values times combinations) within its limit. Every page holds a column.
 */
function getRowMeasureColumnPages(
  config: PivotDataStoreConfig,
  totalsRow: PivotDataRow,
): string[][] {
  // The page lookups of the table and of every expanded sub-table share the
  // totals row, so its pages are computed once per layout
  const layoutKey = [
    getColumnsPerPage(config),
    config.rowDimensionNames[0],
    ...config.measureNames,
  ].join("|");
  const cached = columnPagesCache.get(totalsRow)?.get(layoutKey);
  if (cached) return cached;
  const pages = computeRowMeasureColumnPages(config, totalsRow);
  const byLayout = columnPagesCache.get(totalsRow) ?? new Map();
  byLayout.set(layoutKey, pages);
  columnPagesCache.set(totalsRow, byLayout);
  return pages;
}

const columnPagesCache = new WeakMap<PivotDataRow, Map<string, string[][]>>();

function computeRowMeasureColumnPages(
  config: PivotDataStoreConfig,
  totalsRow: PivotDataRow,
): string[][] {
  const keys = getSortedColumnKeys(config, totalsRow);
  const combinations = [
    ...new Set(keys.map((key) => key.slice(0, key.lastIndexOf("m")))),
  ].map((prefix) => getColumnValueIndices(`${prefix}m0`));

  const pages: string[][] = [];
  let page: string[] = [];
  let ranges: Array<[number, number]> = [];
  for (const key of keys) {
    const widened = [...ranges];
    getColumnValueIndices(key).forEach(({ dimensionIndex, valueIndex }) => {
      const [min, max] = widened[dimensionIndex] ?? [valueIndex, valueIndex];
      widened[dimensionIndex] = [
        Math.min(min, valueIndex),
        Math.max(max, valueIndex),
      ];
    });
    const covered = combinations.filter((combination) =>
      combination.every(
        ({ dimensionIndex, valueIndex }) =>
          valueIndex >= widened[dimensionIndex][0] &&
          valueIndex <= widened[dimensionIndex][1],
      ),
    ).length;
    if (
      page.length &&
      (page.length >= getColumnsPerPage(config) ||
        covered > NUM_COLUMNS_PER_PAGE)
    ) {
      pages.push(page);
      page = [];
      ranges = getColumnValueIndices(key).map(({ valueIndex }) => [
        valueIndex,
        valueIndex,
      ]);
    } else {
      ranges = widened;
    }
    page.push(key);
  }
  if (page.length) pages.push(page);
  return pages;
}

/**
 * Slice column axes data based on page
 * number. This is used for column definition in pivot table.
 * Also counts the leaf columns the sliced axes render,
 * out of the leaf columns the totals row has.
 */
export function sliceColumnAxesDataForDef(
  config: PivotDataStoreConfig,
  colDimensionAxes: Record<string, string[]> = {},
  totalsRow: PivotDataRow,
): {
  axes: Record<string, string[]>;
  shownColumns: number;
  totalColumns: number;
  // With measures on rows, the value-slot columns the pages so far hold,
  // which are the columns the table renders
  columnKeys?: string[];
} {
  const { colDimensionNames } = config;
  const colDimensionPageNumber = config.pivot.columnPage;
  if (!colDimensionNames.length) {
    return { axes: colDimensionAxes, shownColumns: 0, totalColumns: 0 };
  }

  const totalColumnsToBeDisplayed =
    getColumnsPerPage(config) * colDimensionPageNumber;

  const maxIndexVisible: Record<string, number> = {};

  const sortedColumnKeys = getSortedColumnKeys(config, totalsRow);

  const rowMeasurePages = pagesValueSlots(config)
    ? getRowMeasureColumnPages(config, totalsRow)
    : undefined;
  const columnKeysForPage =
    rowMeasurePages?.slice(0, colDimensionPageNumber).flat() ??
    sortedColumnKeys.slice(0, totalColumnsToBeDisplayed);

  columnKeysForPage.forEach((accessor) => {
    getColumnValueIndices(accessor).forEach(
      ({ dimensionIndex, valueIndex }) => {
        const columnDimensionName = colDimensionNames[dimensionIndex];
        maxIndexVisible[columnDimensionName] = Math.max(
          maxIndexVisible[columnDimensionName] || 0,
          valueIndex + 1,
        );
      },
    );
  });

  const slicedAxesData: Record<string, string[]> = {};

  Object.keys(maxIndexVisible).forEach((dimensionName) => {
    if (maxIndexVisible[dimensionName] > 0) {
      slicedAxesData[dimensionName] = colDimensionAxes[dimensionName].slice(
        0,
        maxIndexVisible[dimensionName],
      );
    }
  });

  if (rowMeasurePages) {
    return {
      axes: slicedAxesData,
      shownColumns: columnKeysForPage.length,
      totalColumns: sortedColumnKeys.length,
      columnKeys: columnKeysForPage,
    };
  }

  // The column definition renders every combination of the sliced values
  // that the totals row has, which can be a few more than the page holds.
  const shownColumns = sortedColumnKeys.filter((accessor) =>
    getColumnValueIndices(accessor).every(
      ({ dimensionIndex, valueIndex }) =>
        valueIndex <
        (slicedAxesData[colDimensionNames[dimensionIndex]]?.length ?? 0),
    ),
  ).length;

  return {
    axes: slicedAxesData,
    shownColumns,
    totalColumns: sortedColumnKeys.length,
  };
}

/**
 * Slice the column dimension values to the right limit using column
 * page number and page size
 */
export function getColumnFiltersForPage(
  config: PivotDataStoreConfig,
  colDimensionAxes: Record<string, string[]> = {},
  totalsRow: PivotDataRow,
) {
  const { measureNames, colDimensionNames } = config;
  const colDimensionPageNumber = config.pivot.columnPage;
  const totalColumnsToBeDisplayed = getColumnsPerPage(config);

  if (!colDimensionNames.length || measureNames.length == 0)
    return { filters: [], timeFilters: [] };

  const pageStartIndex =
    totalColumnsToBeDisplayed * (colDimensionPageNumber - 1);

  const columnKeysForPage = pagesValueSlots(config)
    ? (getRowMeasureColumnPages(config, totalsRow)[
        colDimensionPageNumber - 1
      ] ?? [])
    : getSortedColumnKeys(config, totalsRow).slice(
        pageStartIndex,
        pageStartIndex + totalColumnsToBeDisplayed,
      );

  const minIndexVisible: Record<string, number> = {};
  const maxIndexVisible: Record<string, number> = {};

  columnKeysForPage.forEach((accessor) => {
    getColumnValueIndices(accessor).forEach(
      ({ dimensionIndex, valueIndex }) => {
        const dimension = colDimensionNames[dimensionIndex];
        maxIndexVisible[dimension] = Math.max(
          maxIndexVisible[dimension] || 0,
          valueIndex + 1,
        );
        minIndexVisible[dimension] = Math.min(
          minIndexVisible[dimension] ?? Number.MAX_SAFE_INTEGER,
          valueIndex,
        );
      },
    );
  });

  const slicedAxesData: Record<string, string[]> = {};

  Object.keys(minIndexVisible).forEach((dimension) => {
    slicedAxesData[dimension] = colDimensionAxes[dimension].slice(
      minIndexVisible[dimension],
      maxIndexVisible[dimension],
    );
  });

  const timeFilters: TimeFilters[] = [];
  const filters = colDimensionNames
    .filter((dimension) => {
      if (isTimeDimension(dimension, config.time.timeDimension)) {
        timeFilters.push(
          getTimeFilterSpanningValues(dimension, slicedAxesData[dimension]),
        );
        return false;
      }
      return true;
    })
    .map((dimension) =>
      createInExpression(dimension, slicedAxesData[dimension]),
    );

  return { filters, timeFilters };
}
