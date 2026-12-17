import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import { type TimeRangeString } from "@rilldata/web-common/lib/time/types";
import type {
  MetricsViewSpecDimension,
  MetricsViewSpecMeasure,
  V1Expression,
  V1MetricsViewAggregationResponseDataItem,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { QueryClient } from "@tanstack/svelte-query";
import type {
  ColumnDef,
  ExpandedState,
  SortingState,
} from "tanstack-table-8-svelte-5";
import type { Readable } from "svelte/store";

export const COMPARISON_VALUE = "__previous";
export const COMPARISON_DELTA = "__delta_abs";
export const COMPARISON_PERCENT = "__delta_rel";
export const ComparisonModifierSuffixRegex =
  /__(?:previous|delta_abs|delta_rel)/;

export interface PivotDataState {
  isFetching: boolean;
  error?: PivotQueryError[];
  data: PivotDataRow[];
  columnDef: ColumnDef<PivotDataRow>[];
  assembled: boolean;
  totalColumns: number; // total columns excluding row and group totals columns
  // Set when the table leaves out columns that the data has.
  columnTruncation?: PivotColumnTruncation;
  reachedEndForRowData?: boolean;
  totalsRowData?: PivotDataRow;
  activeCellFilters?: PivotFilter;
  columnDimensionAxes?: Record<string, string[]>;
  // Set when the store queries the children of only the expanded rows the
  // table has shown; the table reports the expanded rows in view. It rides on
  // the state so it survives stores that wrap this one, such as memoized ones.
  showRows?: (keys: string[]) => void;
}

/**
 * A nested table with column dimensions renders a limited number of leaf
 * columns (one per measure under each combination of column values).
 */
export interface PivotColumnTruncation {
  shown: number;
  // Undefined when the column queries hit their own limits,
  // so the number of columns the data has is unknown.
  total: number | undefined;
}

export type PivotDataStore = Readable<PivotDataState>;

export interface PivotCell {
  rowId: string;
  columnId: string;
}

export interface PivotDashboardContext {
  runtimeClient: RuntimeClient;
  metricsViewName: Readable<string>;
  queryClient: QueryClient;
  enabled: Readable<boolean>;
}

export interface PivotState {
  columns: PivotChipData[];
  rows: PivotChipData[];
  // Rows toggled by hand against the expand level (see pivot-expand-level.ts).
  expanded: ExpandedState;
  // How many row dimension levels are open below the top. Undefined means 0.
  expandLevel?: number;
  sorting: SortingState;
  columnPage: number;
  rowPage: number;
  enableComparison: boolean;
  tableMode: PivotTableMode;
  activeCell: PivotCell | null;
  showTotalsColumn: boolean;
  showTotalsRow: boolean;
  // Where the grand-totals row is pinned. Undefined means "top".
  totalsRowPosition?: PivotTotalsRowPosition;
  // Order of the time values pivoted into columns. Undefined means "asc"
  // (oldest first). Independent of `sorting`, which orders the rows.
  timeColumnOrder?: PivotTimeColumnOrder;
  rowLimit?: number;
  outermostRowLimit?: number; // Local limit for outermost dimension only
  nestedRowLimits?: Record<string, number>; // Local per-row limits keyed by value-based row id (see pivot-expand-keys.ts)
  // Per-measure conditional formatting, keyed by measure name. Measures not
  // present here render without any cell formatting.
  measureFormatting?: Record<string, PivotMeasureFormatting>;
  // A flat table's rows before it was flattened, which switching back to a
  // nested table restores (see unflattenPivotChips). URLs and bookmarks do
  // not carry it, so a table they load goes back to the default layout.
  nestLayout?: PivotNestLayout;
}

export interface PivotSortColumnValue {
  dimension: string;
  value: string | number | boolean | null;
}

/**
 * Stable description of a pivot sort. TanStack column IDs for nested pivot
 * leaves are positional (for example, `c0v2m0`), so they must not be persisted
 * as configuration.
 */
export type PivotSortTarget =
  | {
      field: string;
      desc: boolean;
    }
  | {
      measure: string;
      column_values: PivotSortColumnValue[];
      desc: boolean;
    };

/** What a nested pivot's rows held before it was flattened. */
export type PivotNestLayout = {
  // The row chips, in order
  rows: Array<Pick<PivotChipData, "id" | "type">>;
  measuresOnRows: boolean;
};

export type PivotTableMode = "flat" | "nest";

export type PivotColumnAlign = "left" | "center" | "right";

// Presentation overrides for one column, keyed in PivotColumnStyles by the
// tanstack column id: the field name in flat tables; the measure name or the
// first row dimension name in nested tables.
export interface PivotColumnStyle {
  // Pixel width; the column is pinned, so stretch and fit never change it.
  width?: number;
  // Wrap cell text instead of truncating it. Dimension columns only.
  wrap?: boolean;
  align?: PivotColumnAlign;
}

export type PivotColumnStyles = Record<string, PivotColumnStyle>;

export type PivotTotalsRowPosition = "top" | "bottom";
export const PIVOT_TOTALS_ROW_POSITIONS: readonly PivotTotalsRowPosition[] = [
  "top",
  "bottom",
];

// "asc" runs time columns oldest first, "desc" newest first.
export type PivotTimeColumnOrder = "asc" | "desc";
export const PIVOT_TIME_COLUMN_ORDERS: readonly PivotTimeColumnOrder[] = [
  "asc",
  "desc",
];

// Conditional formatting applied to a measure's cells in the pivot table,
// discriminated on `mode`.
export type PivotMeasureFormatting =
  | PivotScaleFormatting
  | PivotRulesFormatting;

// Value-scaled formatting: a color gradient (heatmap) or proportional bar
// (data_bar) over the measure's min-max domain in the current result.
export type PivotScaleFormatting = {
  mode: "heatmap" | "data_bar";
  // For heatmap: the gradient color scheme. For data_bar: the source of the bar
  // color. Keyed into PIVOT_FORMATTING_SCHEMES (e.g. "greens", "redYellowGreen",
  // "theme-sequential").
  scheme: string;
};

// Threshold-based formatting: an ordered rule list where the first matching
// rule colors the cell (Excel convention). Cells matching no rule are left
// unformatted.
export type PivotRulesFormatting = {
  mode: "rules";
  rules: PivotFormatRule[];
};

export type PivotFormatRuleOperator =
  | "gt"
  | "gte"
  | "lt"
  | "lte"
  | "eq"
  | "between";

export type PivotFormatRule = {
  operator: PivotFormatRuleOperator;
  value: number;
  // Upper bound (inclusive), only for "between".
  value2?: number;
  // A semantic color key from PIVOT_RULE_COLORS (e.g. "positive") or a raw hex
  // string (with or without the leading "#").
  color: string;
};

export interface PivotDataRow {
  subRows?: PivotDataRow[];

  [key: string]: string | number | null | PivotDataRow[] | undefined;
}

export interface TimeFilters {
  timeStart: string;
  interval: V1TimeGrain;
  // Time end represents the start time of the last interval for a range
  timeEnd?: string;
}

export interface PivotTimeConfig {
  timeStart: string | undefined;
  timeEnd: string | undefined;
  timeZone: string;
  timeDimension: string;
}

export interface PivotQueryError {
  statusCode: number | null;
  message?: string;
  traceId?: string;
}

/**
 * This is the config that is passed to the pivot data store methods
 */
export interface PivotDataStoreConfig {
  ready?: boolean;
  measureNames: string[];
  rowDimensionNames: string[];
  colDimensionNames: string[];
  allMeasures: MetricsViewSpecMeasure[];
  allDimensions: MetricsViewSpecDimension[];
  whereFilter: V1Expression;
  pivot: PivotState;
  time: PivotTimeConfig;
  enableComparison: boolean;
  comparisonTime: TimeRangeString | undefined;
  searchText: string | undefined;
  isFlat: boolean;
  /** Canvas-only persisted default. Interactive sorting remains in pivot.sorting. */
  defaultSort?: PivotSortTarget;
  /** Initial column sort from a canvas table's sort_by settings. */
  initialSorting?: PivotState["sorting"];
  // The measures are the innermost row level instead of the leaf columns:
  // every row of the last row dimension lists one row per measure. Only for
  // nested tables; see pivot-row-levels.ts.
  measuresOnRows?: boolean;
  // ephemeral measure definitions available to this pivot.
  // Sourced from the explore state in explore dashboards, and from the
  // component spec in canvas table/pivot components.
  ephemeralMeasures?: EphemeralMeasureDef[];
  // Measures to request with `exact: true` (see `requestExactNames`).
  // Sourced from the viewer's exact selection in explore dashboards, and from
  // the canvas exact selection plus the component's `exact` pin in canvas
  // table/pivot components.
  exactMeasures?: string[];
}

export interface PivotAxesData {
  isFetching: boolean;
  data?: Record<string, string[]> | undefined;
  totals?:
    | Record<string, V1MetricsViewAggregationResponseDataItem[]>
    | undefined;
  error?: PivotQueryError[];
}

export interface PivotFilter {
  filters: V1Expression | undefined;
  timeRange: TimeRangeString;
}

// OLD PIVOT TYPES
export type PivotMeasure = {
  def: string;
  minichart?: boolean;
  minichartDimension?: string;
  /* expand with other props over time as needed */
};

export type PivotDimension = {
  def: string;
  /* other props like sort criteria, limits can go here */
};

export type PivotColumnSet = {
  dims: PivotDimension[];
  measures: PivotMeasure[];
};

export type PivotConfig = {
  rowDims: PivotDimension[];
  colSets: PivotColumnSet[];
  sort: any; // TBD
  expanded: any[];
};

export type PivotPos = {
  x0: number;
  x1: number;
  y0: number;
  y1: number;
};

export type PivotRenderCallback = (data: {
  x: number;
  y: number;
  value: any;
  element: HTMLElement;
}) => string | void;

export type PivotSidebarSection = "Time" | "Measures" | "Dimensions";

export type PivotChipData = {
  id: string;
  title: string;
  type: PivotChipType;
  description?: string;
};

export enum PivotChipType {
  Time = "time",
  Measure = "measure",
  Dimension = "dimension",
}

export type MeasureType = "measure" | "comparison_delta" | "comparison_percent";
