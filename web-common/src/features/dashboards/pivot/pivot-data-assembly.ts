import { SHOW_MORE_BUTTON } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { type Readable, writable } from "svelte/store";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import {
  getFiltersForCell,
  getPivotConfigKey,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
import { mergeFilters } from "./pivot-merge-filters";
import {
  hasMeasuresOnRows,
  hasOnlyMeasureRows,
  toMeasureRows,
} from "./pivot-row-levels";
import { reduceTableCellDataIntoRows } from "./pivot-table-transformations";
import type {
  PivotColumnTruncation,
  PivotDataRow,
  PivotDataState,
  PivotDataStoreConfig,
  PivotFilter,
} from "./types";

export interface PivotDataCache {
  // Column truncation of the last assembled table, keyed by its config key.
  columnTruncationMap: Record<string, PivotColumnTruncation | undefined>;
  // The last table with its expanded rows filled in,
  // for the config and row page it was built for.
  expandedTable:
    | { configKey: string; rowPage: number; data: PivotDataRow[] }
    | undefined;
  lastPivotColumnDef: ColumnDef<PivotDataRow>[];
  lastPivotData: PivotDataRow[];
  // The config lastPivotData was built for
  lastPivotConfig: PivotDataStoreConfig | undefined;
  lastProcessedConfigKey: string;
  lastProcessedRowPage: number;
  lastTotalColumns: number;
  // The expanded rows the table has shown for the current config. When set,
  // only these rows' children are queried; otherwise every expanded row's are.
  shownRows: ShownRowsStore | undefined;
}

/**
 * The keys of the expanded rows the table has shown. It notifies only when a
 * row is shown for the first time, so scrolling over shown rows queries nothing.
 */
export interface ShownRowsStore extends Readable<Set<string>> {
  add(keys: string[]): void;
  // Forgets every row without notifying.
  clear(): void;
}

function createShownRowsStore(): ShownRowsStore {
  const keys = new Set<string>();
  const { subscribe, set } = writable(keys);
  return {
    subscribe,
    add(newKeys) {
      const before = keys.size;
      newKeys.forEach((key) => keys.add(key));
      if (keys.size > before) set(keys);
    },
    clear() {
      keys.clear();
    },
  };
}

export interface BasePivotDataResult {
  isCellDataEmpty: boolean;
  pivotData: PivotDataRow[];
  pivotSkeleton: PivotDataRow[];
}

export interface FinalPivotStateDetails {
  activeCellFilters: PivotFilter | undefined;
  data: PivotDataRow[];
  reachedEndForRowData: boolean;
}

export function createPivotDataCache(
  queryShownRowsOnly = false,
): PivotDataCache {
  return {
    columnTruncationMap: {},
    expandedTable: undefined,
    lastPivotColumnDef: [],
    lastPivotData: [],
    lastPivotConfig: undefined,
    lastProcessedConfigKey: "",
    lastProcessedRowPage: 0,
    lastTotalColumns: 0,
    shownRows: queryShownRowsOnly ? createShownRowsStore() : undefined,
  };
}

export function syncPivotCacheToConfig(
  cache: PivotDataCache,
  configKey: string,
) {
  if (configKey === cache.lastProcessedConfigKey) return;
  cache.lastProcessedRowPage = 0;
  cache.lastProcessedConfigKey = configKey;
  // A new config starts with no rows shown. The table reports the rows in
  // view again once it renders the new data, which notifies the store.
  cache.shownRows?.clear();
}

export function getPivotSkeletonForPage(
  config: PivotDataStoreConfig,
  cache: PivotDataCache,
  rowTotals: PivotDataRow[],
) {
  const rowPage = config.pivot.rowPage;
  if (config.isFlat || rowPage <= 1) return rowTotals;

  if (rowPage > cache.lastProcessedRowPage) {
    return [...cache.lastPivotData, ...rowTotals];
  }
  return cache.lastPivotData;
}

export function assembleBasePivotData(args: {
  anchorDimension: string;
  cache: PivotDataCache;
  cellData: PivotDataRow[];
  columnDimensionAxes: Record<string, string[]>;
  config: PivotDataStoreConfig;
  configKey: string;
  pivotSkeleton: PivotDataRow[];
  rowDimensionValues: string[];
}): BasePivotDataResult {
  const {
    anchorDimension,
    cache,
    cellData,
    columnDimensionAxes,
    config,
    configKey,
    pivotSkeleton,
    rowDimensionValues,
  } = args;

  const expandedTable = getCachedExpandedTable(
    cache,
    configKey,
    config.pivot.rowPage,
  );
  if (expandedTable) {
    return {
      isCellDataEmpty: cellData.length === 0,
      pivotData: expandedTable,
      pivotSkeleton,
    };
  }

  let tableDataWithCells: PivotDataRow[];
  if (hasOnlyMeasureRows(config)) {
    // The measure rows carry their cells already (see getMeasureRows)
    tableDataWithCells = pivotSkeleton;
  } else if (config.isFlat) {
    tableDataWithCells = assembleFlatPivotRows(config, cache, cellData);
  } else {
    tableDataWithCells = reduceTableCellDataIntoRows(
      config,
      anchorDimension,
      rowDimensionValues,
      columnDimensionAxes,
      pivotSkeleton,
      cellData,
    );
  }

  return {
    isCellDataEmpty: cellData.length === 0,
    pivotData: structuredClone(tableDataWithCells),
    pivotSkeleton,
  };
}

function assembleFlatPivotRows(
  config: PivotDataStoreConfig,
  cache: PivotDataCache,
  cellData: PivotDataRow[],
) {
  const rowPage = config.pivot.rowPage;
  if (rowPage > 1 && rowPage > cache.lastProcessedRowPage) {
    return [...cache.lastPivotData, ...cellData];
  }
  if (rowPage > 1) return cache.lastPivotData;
  return cellData;
}

/**
 * The cached expanded table, if it was built for this config and row page.
 * The row page matters as well as the config:
 * the next page adds top-level rows that a table cached for an earlier page lacks.
 */
export function getCachedExpandedTable(
  cache: PivotDataCache,
  configKey: string,
  rowPage: number,
) {
  const table = cache.expandedTable;
  return table?.configKey === configKey && table.rowPage === rowPage
    ? table.data
    : undefined;
}

export function cacheExpandedPivotData(
  cache: PivotDataCache,
  config: PivotDataStoreConfig,
  tableDataExpanded: PivotDataRow[],
) {
  cache.expandedTable = {
    configKey: getPivotConfigKey(config),
    rowPage: config.pivot.rowPage,
    data: tableDataExpanded,
  };
}

export function buildFinalPivotStateDetails(args: {
  anchorDimension: string;
  columnDimensionAxes: Record<string, string[]> | undefined;
  config: PivotDataStoreConfig;
  data: PivotDataRow[];
  hasMoreRows: boolean;
  isCellDataEmpty: boolean;
  rowDimensionValues: string[];
  rowOffset: number;
}): FinalPivotStateDetails {
  const {
    anchorDimension,
    columnDimensionAxes,
    config,
    hasMoreRows,
    isCellDataEmpty,
    rowDimensionValues,
    rowOffset,
  } = args;

  const data = addOutermostShowMoreRow(
    args.data,
    anchorDimension,
    config.pivot.outermostRowLimit ?? config.pivot.rowLimit,
    hasMoreRows,
    rowOffset + rowDimensionValues.length,
  );

  const activeCellFilters = getActiveCellFilters(
    config,
    columnDimensionAxes,
    data,
  );

  return {
    activeCellFilters,
    data,
    reachedEndForRowData: getReachedEndForRowData(
      config,
      isCellDataEmpty,
      rowDimensionValues,
      rowOffset,
    ),
  };
}

/**
 * Add a "Show more" row once the rows reach the limit and more are left.
 * Past the last limit step the row only notes that the rest is left out.
 * A limit above the page size fills over several pages, and the earlier pages
 * also report more rows, so the row waits for the limit to be reached.
 */
function addOutermostShowMoreRow(
  data: PivotDataRow[],
  anchorDimension: string,
  effectiveOutermostLimit: number | undefined,
  hasMoreRows: boolean,
  loadedRows: number,
) {
  if (
    !hasMoreRows ||
    !effectiveOutermostLimit ||
    loadedRows < effectiveOutermostLimit
  ) {
    return data;
  }

  return [
    ...data,
    {
      [anchorDimension]: SHOW_MORE_BUTTON,
      __currentLimit: effectiveOutermostLimit,
    } as PivotDataRow,
  ];
}

function getActiveCellFilters(
  config: PivotDataStoreConfig,
  columnDimensionAxes: Record<string, string[]> | undefined,
  tableData: PivotDataRow[],
): PivotFilter | undefined {
  const activeCell = config.pivot.activeCell;
  if (!activeCell) return undefined;

  const cellFilter = getFiltersForCell(
    config,
    activeCell.rowId,
    activeCell.columnId,
    columnDimensionAxes,
    tableData,
  );

  // getFiltersForCell only describes the cell itself. The rows viewer queries
  // actual rows with this expression, so it must also honour the dashboard's
  // global filters.
  return {
    ...cellFilter,
    filters: mergeFilters(cellFilter.filters, config.whereFilter),
  };
}

function getReachedEndForRowData(
  config: PivotDataStoreConfig,
  isCellDataEmpty: boolean,
  rowDimensionValues: string[],
  rowOffset: number,
) {
  const rowPage = config.pivot.rowPage;
  if (config.isFlat) return isCellDataEmpty && rowPage > 1;
  // The measure rows are the whole table
  if (hasOnlyMeasureRows(config)) return true;

  const rowLimit = config.pivot.rowLimit;
  if (rowLimit !== undefined) {
    return rowOffset + rowDimensionValues.length >= rowLimit;
  }
  return rowDimensionValues.length === 0 && rowPage > 1;
}

export function updatePivotDataCache(
  cache: PivotDataCache,
  args: {
    columnDef: ColumnDef<PivotDataRow>[];
    columnTruncation: PivotColumnTruncation | undefined;
    config: PivotDataStoreConfig;
    configKey: string;
    data: PivotDataRow[];
    rowPage: number;
    totalColumns: number;
  },
) {
  cache.lastPivotData = args.data;
  cache.lastPivotConfig = args.config;
  cache.lastProcessedRowPage = args.rowPage;
  cache.lastPivotColumnDef = args.columnDef;
  cache.columnTruncationMap = { [args.configKey]: args.columnTruncation };
  cache.lastTotalColumns = args.totalColumns;
}

/**
 * The rows a pivot with measures on rows shows, from the classic rows the
 * stages build (see toMeasureRows). While a new table loads, the stages pass
 * on the last table's rows, with its column definitions or the new table's.
 * Those rows hold the cells of its own measures, in its order and under its
 * row dimensions, so they are converted with its config. They get measure rows
 * only when the column definitions they are shown with read them, so the last
 * table stays as it was in either direction of a switch between layouts.
 */
export function toShownMeasureRows(
  cache: Pick<
    PivotDataCache,
    "lastPivotColumnDef" | "lastPivotData" | "lastPivotConfig"
  >,
  config: PivotDataStoreConfig,
  { data, columnDef }: Pick<PivotDataState, "data" | "columnDef">,
): PivotDataRow[] {
  const lastConfig = cache.lastPivotConfig ?? config;
  const rowsConfig = data === cache.lastPivotData ? lastConfig : config;
  const columnsConfig =
    columnDef === cache.lastPivotColumnDef ? lastConfig : config;
  // The stages build the measure rows of a table with no row dimension, and a
  // table with the measures on columns has none
  const addsMeasureRows = (tableConfig: PivotDataStoreConfig) =>
    hasMeasuresOnRows(tableConfig) && !hasOnlyMeasureRows(tableConfig);
  if (!addsMeasureRows(rowsConfig) || !addsMeasureRows(columnsConfig)) {
    return data;
  }
  return toMeasureRows(rowsConfig, data);
}
