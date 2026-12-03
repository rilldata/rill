import {
  LOADING_CELL,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { childExpandKey } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
import { getExpandedRowKeys } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-level";
import {
  getMeasureRowCount,
  getRowHeaderKey,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-row-levels";
import {
  getTimeGrainFromDimension,
  isTimeDimension,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
import {
  ComparisonModifierSuffixRegex,
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  COMPARISON_VALUE,
  type PivotDataRow,
  type PivotDataState,
  type PivotDataStoreConfig,
  type PivotState,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import {
  computePivotMeasureDomains,
  toExportConditionalFormats,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-conditional-formatting";
import { WorkbookColumnType } from "@rilldata/web-common/proto/gen/rill/runtime/v1/workbook_pb";
import type { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import { excelNumberFormat, PERCENT_FORMAT } from "./number-format";
import {
  excelDateFormat,
  formatTimeLabel,
  localIsoInZone,
  timeColumnType,
} from "./time-format";
import type {
  ExportColumn,
  ExportTable,
  ExportTableConditionalFormat,
} from "./payload";

interface LeafColumn {
  // The row field the column reads: a measure or dimension name, or a cell
  // key like "c0v1m0" under column dimensions.
  key: string;
  // Headers of the column groups above the leaf, outermost first.
  groups: string[];
  header: string;
  // The measure the column shows, with its comparison suffix if it has one;
  // undefined for dimension columns.
  measure?: string;
  // The measure whose conditional formatting colors the column. As on the
  // dashboard, only a measure's value columns have it, not its comparison
  // columns or the row totals.
  formattedMeasure?: string;
  // Set on the value columns of a pivot with measures on rows, which show a
  // different measure in every row: "" for the value, or the comparison suffix.
  rowMeasureSuffix?: string;
}

// Turns the pivot's rendered state into a flat table: the leaf columns of the
// (possibly nested) column definitions, the rows the viewer sees, with expanded
// rows followed by their sub-rows, and the totals row when the pivot shows one.
// Nested row headers share one column, so their time values become labels; a
// flat table's time columns stay typed. With measures on rows that column also
// holds the measures' names, and the conditional formatting is left out: it
// colors a measure's columns, and here a measure is a row.
export function flattenPivotData(
  state: PivotDataState,
  config: PivotDataStoreConfig,
): ExportTable {
  const leaves = leafColumns(state.columnDef);
  const timeZone = config.time.timeZone || "UTC";
  const timeDimension = config.time.timeDimension;
  const nestedRowHeader = config.isFlat ? undefined : getRowHeaderKey(config);

  const visible = visibleRows(
    state.data,
    config.pivot,
    config.rowDimensionNames,
    getMeasureRowCount(config),
  );
  const columns = leaves.map((leaf) =>
    columnFor(
      leaf,
      config,
      nestedRowHeader,
      visible.map(({ row }) => row[leaf.key]),
    ),
  );

  const toCells = (row: PivotDataRow, depth: number) =>
    leaves.map((leaf, i) =>
      cellValue(row[leaf.key], columns[i], leaf.key, depth, {
        config,
        nestedRowHeader,
        timeDimension,
        timeZone,
      }),
    );

  const rows = visible.map(({ row, depth }) => toCells(row, depth));
  const conditionalFormats = tableConditionalFormats(
    leaves,
    config,
    state.data,
  );
  const totals = state.totalsRowData;
  if (!totals || config.pivot.showTotalsRow === false) {
    return { columns, rows, conditionalFormats };
  }
  return {
    columns,
    rows,
    totals: toCells(totalsRow(totals, leaves), 0),
    totalsLast: config.pivot.totalsRowPosition === "bottom",
    conditionalFormats,
  };
}

// The conditional formatting of the table's measures. A measure's format spans
// its value columns under every column dimension value, which share one color
// domain on the dashboard.
function tableConditionalFormats(
  leaves: LeafColumn[],
  config: PivotDataStoreConfig,
  data: PivotDataRow[] | undefined,
): ExportTableConditionalFormat[] {
  const domains = computePivotMeasureDomains(
    data,
    leaves.flatMap(({ key, formattedMeasure }) =>
      formattedMeasure ? [{ key, measureName: formattedMeasure }] : [],
    ),
    config.pivot.measureFormatting,
  );
  return Object.entries(config.pivot.measureFormatting ?? {}).flatMap(
    ([measureName, fmt]) => {
      const columns = leaves
        .filter((leaf) => leaf.formattedMeasure === measureName)
        .map((leaf) => leaf.key);
      if (!columns.length) return [];
      const lowerIsBetter =
        config.allMeasures.find((m) => m.name === measureName)?.lowerIsBetter ??
        false;
      const domain = domains.get(measureName);
      return toExportConditionalFormats(fmt, lowerIsBetter).map((format) => ({
        columns,
        format,
        ...(domain && { domain: { min: domain[0], max: domain[1] } }),
      }));
    },
  );
}

// The leaf columns in display order, each with the headers of the groups above
// it ("US" for a column dimension value, "Total" for the row totals).
// A group without a header, like the levels under the row-totals label, adds nothing,
// and neither does a leaf without one below such a group.
export function leafColumns(
  defs: ColumnDef<PivotDataRow>[],
  groups: string[] = [],
): LeafColumn[] {
  return defs.flatMap((def) => {
    const group = def as ColumnDef<PivotDataRow> & {
      columns?: ColumnDef<PivotDataRow>[];
    };
    const rawHeader = typeof def.header === "string" ? def.header : "";
    const header = rawHeader.replace(/\u00A0/g, "").trim();
    if (group.columns) {
      return leafColumns(group.columns, header ? [...groups, header] : groups);
    }
    const accessor = (def as { accessorKey?: string }).accessorKey;
    const key = accessor ? String(accessor) : (def.id ?? "");
    // Measure leaves carry the measure's name (see pivot-column-definition.ts),
    // which their key no longer holds under column dimensions.
    const measure = (def as { name?: string }).name;
    const meta = def.meta;
    const formattedMeasure =
      meta?.conditionalFormat && !meta.isRowTotal
        ? meta.measureName
        : undefined;
    return [
      {
        key,
        groups,
        header: header || (groups.length ? "" : key),
        measure,
        formattedMeasure,
        ...(meta?.rowMeasureSuffix !== undefined && {
          rowMeasureSuffix: meta.rowMeasureSuffix,
        }),
      },
    ];
  });
}

// The rows in the order the table shows them: a row, then its sub-rows when it
// is expanded. Placeholder rows (show more, loading) are skipped. With measures
// on rows (`measureRows` above 0), the rows of the last row dimension always
// show their measure rows, as in the table.
export function visibleRows(
  rows: PivotDataRow[] | undefined,
  pivot: Pick<
    PivotState,
    "expanded" | "expandLevel" | "rowLimit" | "nestedRowLimits"
  >,
  rowDimensionNames: string[],
  measureRows = 0,
): { row: PivotDataRow; depth: number }[] {
  const expanded = new Set(
    getExpandedRowKeys(pivot, rowDimensionNames, rows ?? [], { measureRows }),
  );
  const lastDepth = rowDimensionNames.length - 1;
  const visit = (
    rows: PivotDataRow[] | undefined,
    parentKey: string,
    depth: number,
  ): { row: PivotDataRow; depth: number }[] => {
    if (!rows) return [];
    return rows.flatMap((row) => {
      if (isPlaceholderRow(row)) return [];
      // Measure rows have no key and nothing below them.
      if (depth > lastDepth) return [{ row, depth }];
      // Nested rows store their own value under rowDimensionNames[0] at every
      // depth; the key matches the table's row id (see PivotTable.svelte).
      const key = childExpandKey(
        parentKey,
        rowDimensionNames[depth],
        row[rowDimensionNames[0]],
      );
      const open =
        expanded.has(key) || (measureRows > 0 && depth === lastDepth);
      const children = open ? visit(row.subRows, key, depth + 1) : [];
      return [{ row, depth }, ...children];
    });
  };
  return visit(rows, "", 0);
}

// A "show more" or loading row the pivot renders in place of data.
export function isPlaceholderRow(row: PivotDataRow): boolean {
  return Object.values(row).some(
    (value) => value === SHOW_MORE_BUTTON || value === LOADING_CELL,
  );
}

function totalsRow(totals: PivotDataRow, leaves: LeafColumn[]): PivotDataRow {
  const row: PivotDataRow = { ...totals };
  const first = leaves[0]?.key;
  if (
    first &&
    (row[first] === undefined || row[first] === null || row[first] === "")
  ) {
    row[first] = "Total";
  }
  return row;
}

// `values` are the column's values in the visible rows; they size the decimals
// of measures whose format depends on them.
function columnFor(
  leaf: LeafColumn,
  config: PivotDataStoreConfig,
  nestedRowHeader: string | undefined,
  values: unknown[],
): ExportColumn {
  // A value column of a pivot with measures on rows has no measure of its own,
  // so its number format follows its values instead of a measure's format.
  if (leaf.rowMeasureSuffix !== undefined) {
    return {
      name: leaf.key,
      displayName: displayName(leaf, leaf.header),
      type: WorkbookColumnType.NUMBER,
      numberFormat:
        leaf.rowMeasureSuffix === COMPARISON_PERCENT
          ? PERCENT_FORMAT
          : excelNumberFormat(undefined, values),
    };
  }

  const measureName = leaf.measure ?? leaf.key;
  const base = measureName.replace(ComparisonModifierSuffixRegex, "");
  const measure =
    config.allMeasures.find((m) => m.name === base) ??
    config.ephemeralMeasures?.find((m) => m.name === base);
  const isMeasure = !!measure || config.measureNames.includes(base);
  if (isMeasure) {
    return {
      name: leaf.key,
      displayName: displayName(
        leaf,
        measureHeader(measureName, measure?.displayName || base, leaf.header),
      ),
      type: WorkbookColumnType.NUMBER,
      numberFormat: measureName.endsWith(COMPARISON_PERCENT)
        ? PERCENT_FORMAT
        : excelNumberFormat(measure, values),
    };
  }
  if (
    leaf.key !== nestedRowHeader &&
    isTimeDimension(leaf.key, config.time.timeDimension)
  ) {
    const grain = getTimeGrainFromDimension(leaf.key) as V1TimeGrain;
    return {
      name: leaf.key,
      displayName: displayName(leaf, leaf.header),
      type: timeColumnType(grain),
      numberFormat: excelDateFormat(grain),
    };
  }
  return {
    name: leaf.key,
    displayName: displayName(leaf, leaf.header),
    type: WorkbookColumnType.STRING,
  };
}

// A header with the column's groups folded in: "US / Impressions".
function displayName(leaf: LeafColumn, header: string): string {
  return [...leaf.groups, header].filter(Boolean).join(" / ");
}

// The header of a measure column. A comparison column's own header ("Δ",
// "Δ %") relies on the measure column beside it, so on a data sheet it names
// the measure, like the leaderboard sheets do.
function measureHeader(
  measureName: string,
  measureLabel: string,
  header: string,
): string {
  if (measureName.endsWith(COMPARISON_DELTA)) return `${measureLabel} change`;
  if (measureName.endsWith(COMPARISON_PERCENT)) {
    return `${measureLabel} % change`;
  }
  if (measureName.endsWith(COMPARISON_VALUE)) {
    return `${measureLabel} (previous)`;
  }
  return header;
}

function cellValue(
  value: unknown,
  column: ExportColumn,
  key: string,
  depth: number,
  ctx: {
    config: PivotDataStoreConfig;
    nestedRowHeader: string | undefined;
    timeDimension: string;
    timeZone: string;
  },
): unknown {
  if (value === undefined || value === null) return null;
  if (Array.isArray(value)) return null;
  if (
    column.type === WorkbookColumnType.DATE ||
    column.type === WorkbookColumnType.TIMESTAMP
  ) {
    return localIsoInZone(value, ctx.timeZone);
  }
  // The row header of a nested pivot holds a different dimension at every
  // depth, and the measure's name below them when measures are on rows.
  if (key === ctx.nestedRowHeader && typeof value === "string") {
    const dimension = ctx.config.rowDimensionNames[depth];
    if (dimension === undefined) {
      const measure =
        ctx.config.allMeasures.find((m) => m.name === value) ??
        ctx.config.ephemeralMeasures?.find((m) => m.name === value);
      return measure?.displayName || value;
    }
    if (isTimeDimension(dimension, ctx.timeDimension)) {
      return formatTimeLabel(
        value,
        getTimeGrainFromDimension(dimension) as V1TimeGrain,
        ctx.timeZone,
      );
    }
  }
  return value;
}
