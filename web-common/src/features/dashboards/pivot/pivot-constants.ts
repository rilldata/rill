import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import type { PivotTimeColumnOrder } from "./types";

export const SHOW_MORE_BUTTON = "__rill_type_SHOW_MORE_BUTTON";
export const LOADING_CELL = "__rill_type_LOADING_CELL";
// Row id of the grand-totals row. It is rendered from a standalone tanstack row
// that is not part of the table's row model, so it never collides with data row ids.
export const PIVOT_TOTALS_ROW_ID = "__rill_totals_row";

// Keys of the rows of a pivot whose measures are on rows (see pivot-row-levels.ts).
// The merged row header: the measure name on a measure row, the dimension value
// on the rows nested below it.
export const PIVOT_ROW_HEADER_KEY = "__rill_row_header";
// The base measure a row belongs to.
export const PIVOT_ROW_MEASURE_KEY = "__rill_measure";
// A row's total, shown in the totals column. The comparison companions of the
// measure append their suffix to it.
export const PIVOT_ROW_TOTAL_KEY = "__rill_total";

export const MAX_ROW_EXPANSION_LIMIT = 100;

/**
 * Column headers are built from at most this many values per column dimension,
 * and from at most COLUMN_COMBINATIONS_LIMIT combinations of those values.
 * Past either limit, the number of columns the data has is unknown.
 */
export const COLUMN_DIMENSION_VALUES_LIMIT = 100;
export const COLUMN_COMBINATIONS_LIMIT = 300;

/**
 * Time comparison is switched off in the pivot once more measures than this
 * are in its columns. Every compared measure fans out into three request
 * measures (value, delta and delta percent), so the query cost grows quickly.
 */
export const MAX_PIVOT_COMPARISON_MEASURES = 20;

/**
 * Allowed row limit values for the pivot table.
 * These values are used both in the UI dropdown and for URL validation.
 * undefined represents unlimited rows (displayed as "All" in the UI)
 */
export const PIVOT_ROW_LIMIT_OPTIONS = [5, 10, 25, 50, 100] as const;

/**
 * Choices for the order of the time columns, shared by the explore pivot
 * toolbar and the canvas pivot inspector.
 */
export function pivotTimeColumnOrderOptions(): {
  value: PivotTimeColumnOrder;
  label: string;
}[] {
  return [
    { value: "asc", label: m.dashboard_time_columns_oldest_first() },
    { value: "desc", label: m.dashboard_time_columns_newest_first() },
  ];
}

/**
 * Calculates the effective row limit to apply for a query based on the configured
 * row limit, current offset, and page size.
 *
 * @param rowLimit - The maximum number of rows to fetch (undefined = unlimited)
 * @param rowOffset - The current row offset (for pagination)
 * @param pageSize - The number of rows per page
 * @param respectPageSize - Whether to constrain by page size (default: true). Set to false for explicit user-requested limits.
 * @returns The limit to apply as a string for the query
 */
export function calculateEffectiveRowLimit(
  rowLimit: number | undefined,
  rowOffset: number,
  pageSize: number,
  respectPageSize: boolean = true,
): string {
  if (rowLimit === undefined) {
    return pageSize.toString();
  }
  const remainingRows = rowLimit - rowOffset;
  if (remainingRows <= 0) {
    return "0";
  }
  // When respectPageSize is false (e.g., for explicit user-requested limits like "Show more" button),
  // don't constrain by page size to allow fetching the full requested amount
  if (!respectPageSize) {
    return remainingRows.toString();
  }
  return Math.min(remainingRows, pageSize).toString();
}

/**
 * Gets the next limit in the progression: 5 → 10 → 25 → 50 → 100
 * If current limit is not in the standard progression, returns the next higher value.
 *
 * @param currentLimit - The current row limit
 * @returns The next limit in the progression, or undefined if at/beyond 100
 */
export function getNextRowLimit(currentLimit: number): number | undefined {
  const limits = [...PIVOT_ROW_LIMIT_OPTIONS]; // [5, 10, 25, 50, 100]
  return limits.find((limit) => limit > currentLimit) ?? undefined;
}
