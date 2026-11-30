import {
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_MEASURE_KEY,
  PIVOT_ROW_TOTAL_KEY,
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
 */

export function hasMeasuresOnRows(config: PivotDataStoreConfig): boolean {
  return config.measuresOnRows === true && !config.isFlat;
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

/** The keys of the row levels in nesting order. */
export function getRowLevelKeys(config: PivotDataStoreConfig): string[] {
  return hasMeasuresOnRows(config)
    ? [PIVOT_ROW_HEADER_KEY, ...config.rowDimensionNames]
    : config.rowDimensionNames;
}

/**
 * The key every nested row stores its header value under: the first row
 * dimension, or the shared header key when measures are on rows.
 */
export function getRowHeaderKey(
  config: PivotDataStoreConfig,
): string | undefined {
  return getRowLevelKeys(config)[0];
}

/** The row dimension of a nesting depth; undefined at the measure level. */
export function getRowDimensionForDepth(
  config: PivotDataStoreConfig,
  depth: number,
): string | undefined {
  return hasMeasuresOnRows(config)
    ? config.rowDimensionNames[depth - 1]
    : config.rowDimensionNames[depth];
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
