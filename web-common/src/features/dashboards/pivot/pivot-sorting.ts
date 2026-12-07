import { PIVOT_ROW_HEADER_KEY, PIVOT_ROW_TOTAL_KEY } from "./pivot-constants";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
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
  const measuresOnRows =
    pivot.tableMode !== "flat" &&
    pivot.rows.some((chip) => chip.type === PivotChipType.Measure);
  if (
    measuresOnRows &&
    (sortId === PIVOT_ROW_HEADER_KEY || field === PIVOT_ROW_TOTAL_KEY)
  ) {
    return true;
  }
  return [...pivot.rows, ...pivot.columns].some((chip) =>
    chip.type === PivotChipType.Time
      ? sortId === chip.id || sortId.endsWith(`_rill_${chip.id}`)
      : chip.id === field,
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
 * comparison is active (see pivot-row-levels.ts).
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
  >,
): boolean {
  const { rowDimensionNames, colDimensionNames, measureNames, isFlat } = config;
  if (measureNames.includes(sortId)) return true;
  // A flat table keeps all of its dimensions in rowDimensionNames.
  if (isFlat) return rowDimensionNames.includes(sortId);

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
  } else if (rowDimensionNames[0] === sortId) {
    return true;
  }

  const parsed = parseNestedAccessor(sortId);
  return (
    !!parsed &&
    parsed.columns.every(
      ({ dimensionIndex }) => dimensionIndex < colDimensionNames.length,
    ) &&
    parsed.measureIndex < measureSlots
  );
}

export function stripComparisonSuffix(sortId: string) {
  for (const suffix of [COMPARISON_DELTA, COMPARISON_PERCENT]) {
    if (sortId.endsWith(suffix)) return sortId.slice(0, -suffix.length);
  }
  return sortId;
}
