import type { SortingState } from "tanstack-table-8-svelte-5";
import { PIVOT_ROW_HEADER_KEY, PIVOT_ROW_TOTAL_KEY } from "./pivot-constants";
import { pivotHasMeasuresOnRows } from "./pivot-row-levels";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotChipData,
  PivotChipType,
  type PivotDataStoreConfig,
  type PivotState,
} from "./types";

// A measure under one column value in a nested table, as getAccessorForCell
// builds it: `c<column>v<value>` per column dimension joined by `_`, then
// `m<measure>`; just `m<measure>` when there are no column dimensions.
const MinimizedAccessorRegex = /^((?:c\d+v\d+(?:_c\d+v\d+)*)?)m(\d+)$/;

export interface NestedPivotAccessor {
  columns: Array<{ dimensionIndex: number; valueIndex: number }>;
  measureIndex: number;
}

export function parseNestedAccessor(
  accessor: string,
): NestedPivotAccessor | undefined {
  const match = MinimizedAccessorRegex.exec(accessor);
  if (!match) return undefined;

  const [, columnPath, measureIndex] = match;
  return {
    columns: Array.from(
      columnPath.matchAll(/c(\d+)v(\d+)/g),
      ([, dimensionIndex, valueIndex]) => ({
        dimensionIndex: Number(dimensionIndex),
        valueIndex: Number(valueIndex),
      }),
    ),
    measureIndex: Number(measureIndex),
  };
}

/**
 * Whether a sort id is a minimized accessor, which points at its column
 * dimensions and measure by position rather than by name.
 */
export function isMinimizedAccessor(sortId: string): boolean {
  return MinimizedAccessorRegex.test(sortId);
}

/**
 * Whether a sort names its measure by position, so a measure added or removed
 * before it points it at another measure: a measure under one column value,
 * and with measures on rows the totals column too, as every value column
 * then sorts by the first measure (see getSortForAccessor).
 */
export function sortsByMeasurePosition(
  sortId: string,
  measuresOnRows: boolean,
): boolean {
  return (
    isMinimizedAccessor(sortId) ||
    (measuresOnRows && sortId.startsWith(PIVOT_ROW_TOTAL_KEY))
  );
}

/**
 * Whether a sort is on a row or column chip's column. A time chip's id is
 * its grain, while its column, and so its sort, is `<time>_rill_<grain>`.
 */
export function isSortOnChip(
  sortId: string,
  chip: PivotChipData | undefined,
): boolean {
  if (!chip) return false;
  if (sortId === chip.id) return true;
  return (
    chip.type === PivotChipType.Time && sortId.endsWith(`_rill_${chip.id}`)
  );
}

/**
 * Whether the pivot still holds the field a sort refers to. A sort id is a
 * table column id: a dimension or measure name, a measure's comparison column
 * (`<measure>__delta_abs`), a time column (`<time dimension>_rill_<grain>`,
 * matched by its grain since the time dimension is not always at hand) or,
 * in a nested table, a measure under one column value (`c0v2m0`), which is
 * positional and so only checked for its shape here.
 * With measures on rows, the merged row header and the totals column have
 * keys of their own instead of a field name (see pivot-row-levels.ts).
 * A sort outlives its field in URLs, bookmarks, reports and the editor
 * preview, so state loaders drop it when this is false.
 */
export function pivotHasSortField(
  sortId: string,
  pivot: Pick<PivotState, "rows" | "columns" | "tableMode">,
): boolean {
  if (pivot.tableMode !== "flat" && isMinimizedAccessor(sortId)) {
    return true;
  }
  const field = stripComparisonSuffix(sortId);
  if (
    pivotHasMeasuresOnRows(pivot) &&
    (sortId === PIVOT_ROW_HEADER_KEY || field === PIVOT_ROW_TOTAL_KEY)
  ) {
    return true;
  }
  return [...pivot.rows, ...pivot.columns].some((chip) =>
    isSortOnChip(field, chip),
  );
}

/**
 * Whether the pivot's queries can sort by `sortId` once the config is
 * resolved: in a flat table any of its dimension or measure columns; in a
 * nested table the first row dimension (the row axis), a measure (its row
 * total) or a measure under one column value whose column and measure
 * indexes exist. Comparison columns are in `measureNames` only while a
 * comparison is active, so a comparison sort stops applying when the
 * comparison is switched off.
 * With measures on rows, the rows nested under a measure sort by the merged
 * row header, by the totals column or by a value column, whose measure index
 * is that of a value slot: the value, or a comparison column while a
 * comparison is active (see pivot-row-levels.ts). The merged row header is
 * the first row dimension's column, so a sort on that dimension, as canvas
 * YAML, Explore links and "Go to Explore" name it, sorts it as well.
 */
export function canSortPivotBy(
  sortId: string,
  config: Pick<
    PivotDataStoreConfig,
    | "rowDimensionNames"
    | "colDimensionNames"
    | "measureNames"
    | "isFlat"
    | "measuresOnRows"
  > &
    Partial<Pick<PivotDataStoreConfig, "time" | "ephemeralMeasures">>,
): boolean {
  const { rowDimensionNames, colDimensionNames, measureNames, isFlat } = config;
  if (measureNames.includes(sortId)) return true;
  // A flat table keeps all of its dimensions in rowDimensionNames.
  if (isFlat) return rowDimensionNames.includes(sortId);

  if (rowDimensionNames[0] === sortId) return true;

  let measureSlots = measureNames.length;
  if (config.measuresOnRows) {
    if (sortId === PIVOT_ROW_HEADER_KEY) return true;
    const slotSuffixes = ["", COMPARISON_DELTA, COMPARISON_PERCENT].filter(
      (suffix) =>
        suffix === "" || measureNames.some((name) => name.endsWith(suffix)),
    );
    if (sortId.startsWith(PIVOT_ROW_TOTAL_KEY)) {
      return slotSuffixes.includes(sortId.slice(PIVOT_ROW_TOTAL_KEY.length));
    }
    measureSlots = slotSuffixes.length;
  }

  const parsed = parseNestedAccessor(sortId);
  return (
    !!parsed &&
    parsed.columns.every(
      ({ dimensionIndex }) => dimensionIndex < colDimensionNames.length,
    ) &&
    parsed.measureIndex < measureSlots &&
    !needsFilteredAdHocBase(
      config,
      parsed.columns.map(({ dimensionIndex }) => dimensionIndex),
      measureNames[parsed.measureIndex],
    )
  );
}

/**
 * Whether a sort under a column value would query an ad hoc measure's
 * comparison under a dimension filter. The comparison needs its base
 * expression in the same query, and the runtime takes a measure filter only
 * with a single measure, so the sort cannot run (see getSortFilteredMeasureBody).
 * A time column narrows the time range instead, which allows both measures.
 */
function needsFilteredAdHocBase(
  config: Pick<PivotDataStoreConfig, "colDimensionNames"> &
    Partial<Pick<PivotDataStoreConfig, "time" | "ephemeralMeasures">>,
  columnIndexes: number[],
  measureName: string | undefined,
): boolean {
  const base = measureName && stripComparisonSuffix(measureName);
  if (!base || base === measureName) return false;
  if (!config.ephemeralMeasures?.some((def) => def.name === base)) {
    return false;
  }
  const timeDimension = config.time?.timeDimension;
  return columnIndexes.some(
    (index) =>
      !timeDimension ||
      !config.colDimensionNames[index].startsWith(`${timeDimension}_rill_`),
  );
}

/**
 * The sorting the table shows for the pivot state's sorting. With measures on
 * rows the first row dimension's column is the merged row header, so a sort on
 * that dimension shows on the header, which can then toggle it.
 */
export function toTableSorting(
  sorting: SortingState,
  config: Pick<
    PivotDataStoreConfig,
    "rowDimensionNames" | "isFlat" | "measuresOnRows"
  >,
): SortingState {
  const dimension = getRowHeaderSortDimension(config);
  if (!dimension) return sorting;
  return sorting.map((sort) =>
    sort.id === dimension ? { ...sort, id: PIVOT_ROW_HEADER_KEY } : sort,
  );
}

/**
 * The pivot state's sorting for a sorting the table produced. A sort on the
 * merged row header is kept as a sort on the first row dimension, as in the
 * classic layout, so it survives adding row dimensions and moving the
 * measures back to the columns, and canvas can write it to its YAML.
 */
export function fromTableSorting(
  sorting: SortingState,
  config: Pick<
    PivotDataStoreConfig,
    "rowDimensionNames" | "isFlat" | "measuresOnRows"
  >,
): SortingState {
  const dimension = getRowHeaderSortDimension(config);
  if (!dimension) return sorting;
  return sorting.map((sort) =>
    sort.id === PIVOT_ROW_HEADER_KEY ? { ...sort, id: dimension } : sort,
  );
}

// The row dimension whose column is the merged row header: the first one, when
// the measures are on rows.
function getRowHeaderSortDimension(
  config: Pick<
    PivotDataStoreConfig,
    "rowDimensionNames" | "isFlat" | "measuresOnRows"
  >,
): string | undefined {
  return config.measuresOnRows && !config.isFlat
    ? config.rowDimensionNames[0]
    : undefined;
}

export function stripComparisonSuffix(sortId: string) {
  for (const suffix of [COMPARISON_DELTA, COMPARISON_PERCENT]) {
    if (sortId.endsWith(suffix)) return sortId.slice(0, -suffix.length);
  }
  return sortId;
}
