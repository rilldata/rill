/**
 * Row expansion in a nested pivot is a rule plus exceptions.
 * The expand level opens loaded rows down to that depth, at most MAX_EXPAND_LEVELS row dimensions,
 * and `expanded` holds the rows toggled by hand against it:
 * true opens a row the level leaves closed, false closes one it opens.
 *
 * A row the level opens lists the pivot's row limit of children,
 * or DEFAULT_EXPAND_LEVEL_ROW_LIMIT when the pivot shows all rows.
 * The level adds at most EXPAND_LEVEL_ROW_BUDGET rows below the outermost ones,
 * counting the measure rows of the last row dimension when measures are on rows;
 * rows past the budget stay closed until opened by hand.
 * Rows that "Show more" adds take no room and stay closed until opened by hand.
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

export const DEFAULT_EXPAND_LEVEL_ROW_LIMIT = 5;
export const EXPAND_LEVEL_ROW_BUDGET = 2000;
// The row dimensions the level opens at most, the outermost included;
// deeper ones open by hand.
export const MAX_EXPAND_LEVELS = 10;

type PivotExpansion = Pick<PivotState, "expanded" | "expandLevel" | "rowLimit">;

/**
 * The deepest level for `rowDimensionCount` row dimensions:
 * rows of the last row dimension have nothing to expand into,
 * and the level opens at most MAX_EXPAND_LEVELS row dimensions.
 */
export function getDeepestExpandLevel(rowDimensionCount: number): number {
  return Math.max(Math.min(rowDimensionCount, MAX_EXPAND_LEVELS) - 1, 0);
}

/**
 * The number of children a row the expand level opens lists,
 * capped so they fit in the budget with their "Show more" row.
 * `childRowSize` is the rows each child takes:
 * 1 plus its measure rows when the children are the last row dimension.
 */
export function getExpandLevelRowLimit(
  pivot: Pick<PivotState, "rowLimit">,
  childRowSize = 1,
  budget = EXPAND_LEVEL_ROW_BUDGET,
): number {
  return Math.min(
    pivot.rowLimit ?? DEFAULT_EXPAND_LEVEL_ROW_LIMIT,
    Math.floor((budget - 1) / childRowSize),
  );
}

/**
 * True when the row is open and no hand toggle opened it,
 * so the expand level did. Such a row lists getExpandLevelRowLimit children.
 */
export function isExpandedByLevel(
  pivot: Pick<PivotState, "expanded" | "expandLevel">,
  key: string,
): boolean {
  return (
    pivot.expanded !== true &&
    pivot.expanded[key] === undefined &&
    expandKeyDepth(key) <=
      Math.min(pivot.expandLevel ?? 0, MAX_EXPAND_LEVELS - 1)
  );
}

export interface RowExpansionOptions {
  // The rows each row of the last row dimension always lists:
  // one per measure when the measures are on rows (see getMeasureRowCount).
  measureRows?: number;
  budget?: number;
}

export interface PivotRowExpansion {
  // The open rows in the loaded table data, parents before their children.
  keys: string[];
  // The rows the expand level opens, before hand toggles.
  levelKeys: Set<string>;
  // Whether the budget left a loaded row closed that the level would open.
  closedByBudget: boolean;
}

/**
 * Decides which loaded rows are open.
 *
 * The level opens rows in the order the table shows them,
 * a row and all of its rows before the next one,
 * while the rows it adds fit in `budget`.
 * A row whose children have loaded takes as many rows as it has, up to the level's count;
 * one whose children haven't takes room for a full set of them,
 * and for theirs down to the level.
 * A row of the last row dimension also takes its measure rows.
 * Loading children can only free room, so a row the level opened stays open.
 * Children past the level's count, added by "Show more", take no room and the level leaves them closed,
 * so "Show more" never closes a row.
 * Hand toggles apply on top:
 * a row opened by hand takes no room, and one closed by hand keeps its room.
 */
export function getRowExpansion(
  pivot: PivotExpansion,
  rowDimensionNames: string[],
  tableData: PivotDataRow[],
  {
    measureRows = 0,
    budget = EXPAND_LEVEL_ROW_BUDGET,
  }: RowExpansionOptions = {},
): PivotRowExpansion {
  const keys: string[] = [];
  const levelKeys = new Set<string>();
  let closedByBudget = false;
  const level = Math.min(
    pivot.expandLevel ?? 0,
    getDeepestExpandLevel(rowDimensionNames.length),
  );
  let remaining = budget;

  // The rows a row at `depth` takes: itself and, in the last row dimension,
  // its measure rows.
  const rowSize = (depth: number) =>
    depth === rowDimensionNames.length - 1 ? 1 + measureRows : 1;
  // The children the level lists under a row at `depth`.
  const limit = (depth: number) =>
    getExpandLevelRowLimit(pivot, rowSize(depth + 1), budget);
  // The rows `count` unloaded children of a row at `depth` take with a "Show more" row.
  const childrenSize = (count: number, depth: number) =>
    count * rowSize(depth + 1) + 1;

  // The rows a row at `depth` adds when the level opens it and every row below it,
  // each listing `limit` children and a "Show more" row.
  const fullSize = (depth: number): number =>
    depth >= level
      ? 0
      : Math.min(
          budget + 1,
          childrenSize(limit(depth), depth) +
            limit(depth) * fullSize(depth + 1),
        );

  // Takes room for `count` rows at `depth` whose own rows haven't loaded,
  // opening them in order while they fit.
  const reserveUnloaded = (count: number, depth: number) => {
    const size = fullSize(depth);
    if (size === 0) return;
    const fitting = Math.min(count, Math.floor(remaining / size));
    remaining -= fitting * size;
    // The next row opens partway: it has room for its children but not all of theirs.
    if (fitting < count && remaining >= childrenSize(limit(depth), depth)) {
      remaining -= childrenSize(limit(depth), depth);
      reserveUnloaded(limit(depth), depth + 1);
    }
  };

  // Rows under a row closed by hand still take their room, so closing a row
  // doesn't open others; they aren't listed as open since they aren't shown.
  // The level may open the first `levelCount` of `rows`.
  const visit = (
    rows: PivotDataRow[] | undefined,
    parentKey: string,
    depth: number,
    levelCount: number,
    shown: boolean,
  ) => {
    if (depth >= rowDimensionNames.length - 1) return;
    let index = 0;
    for (const row of rows ?? []) {
      // Nested rows store their own value under rowDimensionNames[0] at every depth.
      const value = row[rowDimensionNames[0]];
      if (value === LOADING_CELL || value === SHOW_MORE_BUTTON) continue;
      const key = childExpandKey(parentKey, rowDimensionNames[depth], value);

      let openedByLevel = false;
      if (index++ < levelCount && depth < level) {
        const loaded =
          !!row.subRows?.length &&
          !row.subRows.some((r) => r[rowDimensionNames[0]] === LOADING_CELL);
        let size = childrenSize(limit(depth), depth);
        if (loaded) {
          const children = row.subRows!.filter(
            (r) => r[rowDimensionNames[0]] !== SHOW_MORE_BUTTON,
          ).length;
          // The level's children plus a "Show more" row, if there is one.
          size =
            Math.min(children, limit(depth)) * rowSize(depth + 1) +
            row.subRows!.length -
            children;
        }
        if (size <= remaining) {
          remaining -= size;
          openedByLevel = true;
          levelKeys.add(key);
          if (!loaded) reserveUnloaded(limit(depth), depth + 1);
        } else {
          closedByBudget = true;
        }
      }

      const open =
        pivot.expanded === true || (pivot.expanded[key] ?? openedByLevel);
      if (shown && open) keys.push(key);
      if (open || openedByLevel) {
        visit(
          row.subRows,
          key,
          depth + 1,
          openedByLevel ? limit(depth) : 0,
          shown && open,
        );
      }
    }
  };
  visit(tableData, "", 0, Infinity, true);
  return { keys, levelKeys, closedByBudget };
}

/**
 * Returns the keys of the open rows in the loaded table data,
 * parents before their children.
 */
export function getExpandedRowKeys(
  pivot: PivotExpansion,
  rowDimensionNames: string[],
  tableData: PivotDataRow[],
  options?: RowExpansionOptions,
): string[] {
  return getRowExpansion(pivot, rowDimensionNames, tableData, options).keys;
}

/**
 * Turns the table's next expanded rows into the hand toggles to store.
 * A row whose state changed is recorded only where it differs from the level.
 */
export function toExpandedOverrides(
  pivot: Pick<PivotState, "expanded">,
  levelKeys: Set<string>,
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
    if (open === levelKeys.has(key)) delete overrides[key];
    else overrides[key] = open;
  }
  return overrides;
}
