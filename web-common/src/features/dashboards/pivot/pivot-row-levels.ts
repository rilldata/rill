import {
  LOADING_CELL,
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
  SHOW_MORE_BUTTON,
} from "./pivot-constants";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  ComparisonModifierSuffixRegex,
  type PivotDataRow,
  type PivotDataStoreConfig,
} from "./types";

/**
 * The row levels of a nested pivot.
 *
 * In the classic layout every level is a row dimension and every row stores
 * its header value under the first row dimension's name. With measures on
 * rows the outermost level is the measures themselves: each measure is a
 * top-level row whose cells are that measure's totals per column value, the
 * row dimensions nest below it, and every row stores its header value under
 * PIVOT_ROW_HEADER_KEY and the measure it belongs to under
 * PIVOT_ROW_MEASURE_KEY. The rows of one measure query and render with the
 * config reduced to that measure's group (see withMeasureGroup), so the cell
 * accessors have a single measure slot (`m0`, plus `m1` and `m2` for the
 * comparison columns) that every measure row shares.
 *
 * With the measures last (measuresLast) they are the innermost level instead:
 * the queries are those of the classic layout, and toMeasureRowsLast turns
 * every row of the last row dimension into a row per measure, which shares
 * the same value slots. The query levels are then the row dimensions alone,
 * while the rows the table shows end with the measure level.
 */

/** Whether the measures are rows of the table, in either position. */
export function hasMeasuresOnRows(config: PivotDataStoreConfig): boolean {
  return config.measuresOnRows === true && !config.isFlat;
}

/** Whether the measures are the innermost row level, after the row dimensions. */
export function hasMeasuresLast(config: PivotDataStoreConfig): boolean {
  return (
    hasMeasuresOnRows(config) &&
    config.measuresLast === true &&
    config.rowDimensionNames.length > 0
  );
}

/**
 * Whether the measures are the outermost row level, which the queries build
 * one measure at a time (see withMeasureGroup).
 */
export function hasMeasuresFirst(config: PivotDataStoreConfig): boolean {
  return hasMeasuresOnRows(config) && !hasMeasuresLast(config);
}

/** The measures of the config without their comparison companions, in order. */
export function getBaseMeasureNames(config: PivotDataStoreConfig): string[] {
  return config.measureNames.filter(
    (name) => !ComparisonModifierSuffixRegex.test(name),
  );
}

/**
 * A base measure followed by the comparison companions the config requests
 * for it, in the order the leaf columns render them.
 */
export function getMeasureGroup(
  config: PivotDataStoreConfig,
  baseMeasure: string,
): string[] {
  return [
    baseMeasure,
    `${baseMeasure}${COMPARISON_DELTA}`,
    `${baseMeasure}${COMPARISON_PERCENT}`,
  ].filter((name) => config.measureNames.includes(name));
}

/**
 * The config reduced to one base measure's group. With measures on rows this
 * is the shape every measure row and the rows nested below it query and
 * render with.
 */
export function withMeasureGroup(
  config: PivotDataStoreConfig,
  baseMeasure: string,
): PivotDataStoreConfig {
  return { ...config, measureNames: getMeasureGroup(config, baseMeasure) };
}

/** The keys of the row levels the table shows, in nesting order. */
export function getRowLevelKeys(config: PivotDataStoreConfig): string[] {
  if (hasMeasuresLast(config)) {
    return [...config.rowDimensionNames, PIVOT_ROW_HEADER_KEY];
  }
  return hasMeasuresOnRows(config)
    ? [PIVOT_ROW_HEADER_KEY, ...config.rowDimensionNames]
    : config.rowDimensionNames;
}

/**
 * The keys of the row levels the queries fill, in nesting order. With the
 * measures last the measure level is not queried (see toMeasureRowsLast).
 */
export function getQueryRowLevelKeys(config: PivotDataStoreConfig): string[] {
  return hasMeasuresLast(config)
    ? config.rowDimensionNames
    : getRowLevelKeys(config);
}

/**
 * The key of the merged row-header column: the first row dimension, or the
 * shared header key when measures are on rows.
 */
export function getRowHeaderKey(
  config: PivotDataStoreConfig,
): string | undefined {
  return hasMeasuresOnRows(config)
    ? PIVOT_ROW_HEADER_KEY
    : config.rowDimensionNames[0];
}

/** The row dimension of a nesting depth; undefined at the measure level. */
export function getRowDimensionForDepth(
  config: PivotDataStoreConfig,
  depth: number,
): string | undefined {
  return hasMeasuresFirst(config)
    ? config.rowDimensionNames[depth - 1]
    : config.rowDimensionNames[depth];
}

/**
 * Whether the rows of a nesting depth have the measure rows as their sub-rows,
 * which the table always shows: the rows of the last row dimension when the
 * measures are last.
 */
export function hasMeasureSubRows(
  config: PivotDataStoreConfig,
  depth: number,
): boolean {
  return (
    hasMeasuresLast(config) && depth === config.rowDimensionNames.length - 1
  );
}

/** The base measure a row belongs to when measures are on rows. */
export function getRowMeasure(
  row: PivotDataRow | undefined,
): string | undefined {
  const measure = row?.[PIVOT_ROW_MEASURE_KEY];
  return typeof measure === "string" ? measure : undefined;
}

/**
 * The totals-column key of a measure of a group: the base measure maps to the
 * plain key and its comparison companions to the key with the same suffix.
 */
export function getRowTotalKey(
  baseMeasure: string,
  measureName: string,
): string {
  return `${PIVOT_ROW_TOTAL_KEY}${measureName.slice(baseMeasure.length)}`;
}

/**
 * Copies the measure totals of `source` (keyed by measure name, as the
 * aggregation API returns them) into the totals-column keys of `row`.
 */
export function applyRowTotals(
  row: PivotDataRow,
  config: PivotDataStoreConfig,
  baseMeasure: string,
  source: PivotDataRow,
) {
  for (const name of getMeasureGroup(config, baseMeasure)) {
    if (name in source) {
      row[getRowTotalKey(baseMeasure, name)] = source[name] as
        | string
        | number
        | null;
    }
  }
}

/**
 * The dimension name/value pairs of a row path, which lists the header value
 * at every nesting depth. The measure level has no dimension and is skipped.
 */
export function getDimensionEntriesForPath<T>(
  config: PivotDataStoreConfig,
  values: T[],
): Array<{ name: string; value: T }> {
  return values.flatMap((value, depth) => {
    const name = getRowDimensionForDepth(config, depth);
    return name === undefined ? [] : [{ name, value }];
  });
}

// A cell of the classic layout: the column values' prefix and the measure's
// index in config.measureNames (see getAccessorForCell).
const CellAccessorRegex = /^((?:c\d+v\d+(?:_c\d+v\d+)*)?m)(\d+)$/;

// The value slots in order (see getRowMeasureSlots), by measure name suffix.
const SlotSuffixes = ["", COMPARISON_DELTA, COMPARISON_PERCENT];

/**
 * The rows of a pivot with the measures last, from the classic rows the
 * queries produce. Every row of the last row dimension gets one sub-row per
 * measure, with that measure's cells moved into the value slots and its total
 * into the totals keys. The dimension rows keep their value but none of the
 * measure values, since one row cannot show several measures. Every row stores
 * its header value under PIVOT_ROW_HEADER_KEY, and the measure rows also under
 * the first row dimension, where the classic rows keep theirs (row ids and
 * expand keys read it).
 */
export function toMeasureRowsLast(
  config: PivotDataStoreConfig,
  rows: PivotDataRow[],
  depth = 0,
): PivotDataRow[] {
  const [anchor] = config.rowDimensionNames;
  return rows.map((row) => {
    const value = row[anchor];
    if (value === SHOW_MORE_BUTTON || value === LOADING_CELL) {
      return { ...row, [PIVOT_ROW_HEADER_KEY]: value };
    }

    const dimensionRow: PivotDataRow = {};
    for (const [key, cell] of Object.entries(row)) {
      if (
        key === "subRows" ||
        CellAccessorRegex.test(key) ||
        config.measureNames.includes(key)
      ) {
        continue;
      }
      dimensionRow[key] = cell;
    }
    dimensionRow[PIVOT_ROW_HEADER_KEY] = value;

    if (hasMeasureSubRows(config, depth)) {
      dimensionRow.subRows = getBaseMeasureNames(config).map((measure) =>
        getMeasureRowLast(config, row, measure),
      );
    } else if (row.subRows) {
      dimensionRow.subRows = toMeasureRowsLast(config, row.subRows, depth + 1);
    }
    return dimensionRow;
  });
}

function getMeasureRowLast(
  config: PivotDataStoreConfig,
  row: PivotDataRow,
  measure: string,
): PivotDataRow {
  const measureRow: PivotDataRow = {
    [config.rowDimensionNames[0]]: measure,
    [PIVOT_ROW_HEADER_KEY]: measure,
    [PIVOT_ROW_MEASURE_KEY]: measure,
  };

  // The measure's cells by their index in config.measureNames, moved to the
  // index of their slot
  const slotByIndex = new Map<number, number>();
  SlotSuffixes.forEach((suffix, slot) => {
    const index = config.measureNames.indexOf(`${measure}${suffix}`);
    if (index !== -1) slotByIndex.set(index, slot);
  });
  for (const [key, cell] of Object.entries(row)) {
    const match = CellAccessorRegex.exec(key);
    const slot = match ? slotByIndex.get(Number(match[2])) : undefined;
    if (match && slot !== undefined) {
      measureRow[`${match[1]}${slot}`] = cell as string | number | null;
    }
  }

  applyRowTotals(measureRow, config, measure, row);
  return measureRow;
}
