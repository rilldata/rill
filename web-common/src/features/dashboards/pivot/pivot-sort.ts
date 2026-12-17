import type { SortingState } from "tanstack-table-8-svelte-5";
import { getRowHeaderKey } from "./pivot-row-levels";
import { parseNestedAccessor, stripComparisonSuffix } from "./pivot-sorting";
import type {
  PivotDataStoreConfig,
  PivotSortColumnValue,
  PivotSortTarget,
} from "./types";

type PivotSortAxes = Readonly<Record<string, readonly unknown[]>>;

function isSortValue(value: unknown): value is PivotSortColumnValue["value"] {
  return (
    value === null ||
    typeof value === "string" ||
    typeof value === "boolean" ||
    (typeof value === "number" && Number.isFinite(value))
  );
}

function isColumnValue(entry: unknown): entry is PivotSortColumnValue {
  return (
    typeof entry === "object" &&
    entry !== null &&
    "dimension" in entry &&
    typeof entry.dimension === "string" &&
    entry.dimension.length > 0 &&
    "value" in entry &&
    isSortValue(entry.value) &&
    Object.keys(entry).length === 2
  );
}

/** Validate the untyped renderer properties before the query or inspector reads them. */
export function parsePivotSortTarget(
  value: unknown,
): PivotSortTarget | undefined {
  if (
    typeof value !== "object" ||
    value === null ||
    !("desc" in value) ||
    typeof value.desc !== "boolean"
  ) {
    return undefined;
  }

  if ("field" in value) {
    if (
      typeof value.field === "string" &&
      value.field &&
      Object.keys(value).length === 2
    ) {
      return { field: value.field, desc: value.desc };
    }
    return undefined;
  }

  if (
    !("measure" in value) ||
    typeof value.measure !== "string" ||
    !value.measure ||
    !("column_values" in value) ||
    !Array.isArray(value.column_values) ||
    !value.column_values.every(isColumnValue) ||
    Object.keys(value).length !== 3
  ) {
    return undefined;
  }

  const columnValues: PivotSortColumnValue[] = value.column_values;
  if (
    new Set(columnValues.map(({ dimension }) => dimension)).size !==
    columnValues.length
  ) {
    return undefined;
  }
  return {
    measure: value.measure,
    column_values: columnValues,
    desc: value.desc,
  };
}

/** Fields that can identify a sortable column without a column-dimension path. */
function getStablePivotSortFields(config: PivotDataStoreConfig): string[] {
  const dimensions = config.isFlat
    ? config.rowDimensionNames
    : config.rowDimensionNames.slice(0, 1);
  return [...dimensions, ...config.measureNames];
}

/** Converts a current TanStack sort ID into a stable sort target. */
export function decodePivotSort(
  sorting: SortingState | undefined,
  config: PivotDataStoreConfig,
  columnDimensionAxes: PivotSortAxes = {},
): PivotSortTarget | undefined {
  const sort = sorting?.[0];
  if (!sort) return undefined;

  const rowDimension = config.rowDimensionNames[0];
  const field =
    rowDimension && sort.id === getRowHeaderKey(config)
      ? rowDimension
      : sort.id;
  if (getStablePivotSortFields(config).includes(field)) {
    return { field, desc: sort.desc };
  }

  if (config.isFlat || config.measuresOnRows) return undefined;

  const parsed = parseNestedAccessor(sort.id);
  if (!parsed || parsed.columns.length !== config.colDimensionNames.length) {
    return undefined;
  }
  const measure = config.measureNames[parsed.measureIndex];
  if (!measure) return undefined;
  if (!parsed.columns.length) return { field: measure, desc: sort.desc };

  const columnValues: PivotSortColumnValue[] = [];
  for (const [
    index,
    { dimensionIndex, valueIndex },
  ] of parsed.columns.entries()) {
    if (dimensionIndex !== index) return undefined;
    const dimension = config.colDimensionNames[index];
    const value = columnDimensionAxes[dimension]?.[valueIndex];
    if (!isSortValue(value)) return undefined;
    columnValues.push({ dimension, value });
  }

  return { measure, column_values: columnValues, desc: sort.desc };
}

/** Resolves the sort for both the table headers and the query. */
export function getPivotSorting(
  config: PivotDataStoreConfig,
  columnDimensionAxes: PivotSortAxes = {},
): SortingState {
  const sorting = config.pivot?.sorting;
  if (sorting?.length) return sorting;

  const defaultSorting = encodePivotSort(
    config.defaultSort,
    config,
    columnDimensionAxes,
  );
  return defaultSorting.length ? defaultSorting : (config.initialSorting ?? []);
}

/** Resolves a stable target against the table's current fields and column axes. */
export function encodePivotSort(
  target: PivotSortTarget | undefined,
  config: PivotDataStoreConfig,
  columnDimensionAxes: PivotSortAxes = {},
): SortingState {
  if (!target) return [];
  const { desc } = target;

  if ("field" in target) {
    const stableFields = getStablePivotSortFields(config);
    const field = stableFields.includes(target.field)
      ? target.field
      : resolveSavedMeasure(target.field, config.measureNames);
    if (!stableFields.includes(field)) return [];
    if (config.isFlat) return [{ id: field, desc }];

    const rowHeader = getRowHeaderKey(config);
    if (field === config.rowDimensionNames[0] && rowHeader) {
      return [{ id: rowHeader, desc }];
    }

    // Without column dimensions, a measure renders as a single leaf (m0, m1, ...).
    const id =
      config.measuresOnRows || config.colDimensionNames.length
        ? field
        : `m${config.measureNames.indexOf(field)}`;
    return [{ id, desc }];
  }

  if (
    config.isFlat ||
    config.measuresOnRows ||
    target.column_values.length !== config.colDimensionNames.length
  ) {
    return [];
  }
  const measureIndex = config.measureNames.indexOf(
    resolveSavedMeasure(target.measure, config.measureNames),
  );
  if (measureIndex < 0) return [];

  const accessorParts: string[] = [];
  for (const [index, dimension] of config.colDimensionNames.entries()) {
    const entry = target.column_values.find(
      (entry) => entry.dimension === dimension,
    );
    if (!entry) return [];
    const valueIndex =
      columnDimensionAxes[dimension]?.indexOf(entry.value) ?? -1;
    if (valueIndex < 0) return [];
    accessorParts.push(`c${index}v${valueIndex}`);
  }
  return [{ id: `${accessorParts.join("_")}m${measureIndex}`, desc }];
}

// A comparison column disappears when comparison is off. Keep the same measure
// and pivot column value until that comparison column becomes available again.
function resolveSavedMeasure(name: string, measureNames: string[]): string {
  if (measureNames.includes(name)) return name;
  const base = stripComparisonSuffix(name);
  return measureNames.includes(base) ? base : name;
}

export function pivotSortTargetsEqual(
  left: PivotSortTarget | undefined,
  right: PivotSortTarget | undefined,
): boolean {
  if (!left || !right || left.desc !== right.desc) return false;
  if ("field" in left || "field" in right) {
    return "field" in left && "field" in right && left.field === right.field;
  }
  return (
    left.measure === right.measure &&
    left.column_values.length === right.column_values.length &&
    left.column_values.every(({ dimension, value }) =>
      right.column_values.some(
        (entry) => entry.dimension === dimension && entry.value === value,
      ),
    )
  );
}
