/**
 * Row expansion in a nested pivot is a rule plus exceptions.
 * The expand level opens every loaded row down to that depth,
 * and `expanded` holds the rows toggled by hand against it:
 * true opens a row the level leaves closed, false closes one it opens.
 *
 * A row the level opens lists only its top EXPAND_LEVEL_CHILD_LIMIT children,
 * so each level adds a bounded number of sub-table queries per parent row.
 */
import {
  LOADING_CELL,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import {
  childExpandKey,
  expandKeyDepth,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import type { ExpandedState } from "tanstack-table-8-svelte-5";
import type { PivotDataRow, PivotState } from "./types";

export const EXPAND_LEVEL_CHILD_LIMIT = 3;

type PivotExpansion = Pick<PivotState, "expanded" | "expandLevel">;

function isOpenedByLevel(pivot: PivotExpansion, key: string): boolean {
  return expandKeyDepth(key) <= (pivot.expandLevel ?? 0);
}

export function isRowExpanded(pivot: PivotExpansion, key: string): boolean {
  if (pivot.expanded === true) return true;
  return pivot.expanded[key] ?? isOpenedByLevel(pivot, key);
}

/**
 * True when the expand level, not a hand toggle, opened the row.
 * Such a row lists only its top EXPAND_LEVEL_CHILD_LIMIT children.
 */
export function isExpandedByLevel(pivot: PivotExpansion, key: string): boolean {
  return (
    pivot.expanded !== true &&
    pivot.expanded[key] === undefined &&
    isOpenedByLevel(pivot, key)
  );
}

/**
 * Returns the keys of the expanded rows in the loaded table data,
 * parents before their children.
 * Rows of the last row dimension have nothing to expand into.
 */
export function getExpandedRowKeys(
  pivot: PivotExpansion,
  rowDimensionNames: string[],
  tableData: PivotDataRow[],
): string[] {
  const keys: string[] = [];
  const visit = (
    rows: PivotDataRow[] | undefined,
    parentKey: string,
    depth: number,
  ) => {
    if (depth >= rowDimensionNames.length - 1) return;
    for (const row of rows ?? []) {
      // Nested rows store their own value under rowDimensionNames[0] at every depth.
      const value = row[rowDimensionNames[0]];
      if (value === LOADING_CELL || value === SHOW_MORE_BUTTON) continue;
      const key = childExpandKey(parentKey, rowDimensionNames[depth], value);
      if (!isRowExpanded(pivot, key)) continue;
      keys.push(key);
      visit(row.subRows, key, depth + 1);
    }
  };
  visit(tableData, "", 0);
  return keys;
}

/**
 * Turns the table's next expanded rows into the hand toggles to store.
 * A row whose state changed is recorded only where it differs from the level.
 */
export function toExpandedOverrides(
  pivot: PivotExpansion,
  current: Record<string, boolean>,
  next: ExpandedState,
): ExpandedState {
  if (next === true) return true;
  // Leaving "every row open" keeps the rows that stay open.
  const overrides =
    pivot.expanded === true ? { ...current } : { ...pivot.expanded };
  for (const key of new Set([...Object.keys(current), ...Object.keys(next)])) {
    const open = !!next[key];
    if (open === !!current[key]) continue;
    if (open === isOpenedByLevel(pivot, key)) delete overrides[key];
    else overrides[key] = open;
  }
  return overrides;
}
