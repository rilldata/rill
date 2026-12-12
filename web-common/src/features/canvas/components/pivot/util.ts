import {
  ephemeralSpecsToDefs,
  type EphemeralMeasureSpec,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import {
  appendEphemeralSpecMeasures,
  ephemeralMeasureNameSet,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
import type { CanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
import { canvasExactRequestNames } from "@rilldata/web-common/features/canvas/components/exact-measures";
import { createPivotDataStore } from "@rilldata/web-common/features/dashboards/pivot/pivot-data-store";
import {
  canEnablePivotComparison,
  getPivotConfigKey,
  getTimeGrainFromDimension,
  isTimeDimension,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  type PivotChipData,
  PivotChipType,
  type PivotDashboardContext,
  type PivotDataStoreConfig,
  type PivotState,
  type PivotTimeColumnOrder,
  PIVOT_TIME_COLUMN_ORDERS,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { withTimeOrder } from "@rilldata/web-common/features/dashboards/pivot/time-pill-utils";
import { createAndExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  V1Operation,
  type V1Expression,
  type V1MetricsViewSpec,
  type V1TimeRange,
} from "@rilldata/web-common/runtime-client";
import {
  derived,
  readable,
  writable,
  type Readable,
  type Writable,
} from "svelte/store";
import type { CanvasEntity } from "../../stores/canvas-entity";
import type { PivotSpec, TableSpec } from "./";
import {
  applyFieldConfigToMetricsView,
  fieldConfig,
  fieldNames,
  splitComparisonColumnId,
} from "./field-config";

/**
 * Strips filters for the pivot's own dimensions from the where filter.
 * This lets the pivot query return all rows; selection highlighting
 * (via rowSelectionState) shows which rows match the active filters.
 * Same pattern as leaderboard's getFiltersForOtherDimensions but for
 * multiple dimensions at once.
 */
function excludeOwnDimensionFilters(
  where: V1Expression | undefined,
  dimensionNames: string[],
): V1Expression | undefined {
  if (!where?.cond?.exprs || dimensionNames.length === 0) return where;
  const dimSet = new Set(dimensionNames);
  // Only exclude IN expressions whose ident matches a self-filtered dimension.
  // Other filter types (LIKE, NIN) are never produced by click-to-filter and
  // must be preserved even if they share a dimension name.
  const filtered = where.cond.exprs.filter((e) => {
    if (e.cond?.op !== V1Operation.OPERATION_IN) return true;
    return !dimSet.has(e.cond?.exprs?.[0]?.ident ?? "");
  });
  return createAndExpression(filtered);
}

export const ROW_LIMIT_ALL_VALUE = "all";

export function normalizeRowLimit(
  rowLimit: string | undefined,
): number | undefined {
  if (!rowLimit || rowLimit === ROW_LIMIT_ALL_VALUE) return undefined;
  const parsed = parseInt(rowLimit, 10);
  return Number.isFinite(parsed) ? parsed : undefined;
}

type CacheEntry = {
  store: ReturnType<typeof createPivotDataStore>;
  unsubscribe: () => void;
};

const tableStoreCache = writable<Map<string, CacheEntry>>(new Map());
export function clearTableCache(componentName?: string) {
  tableStoreCache.update(
    (cache: Map<string, CacheEntry>): Map<string, CacheEntry> => {
      if (!componentName) {
        // Clear all cache entries if componentName is undefined
        for (const entry of cache.values()) {
          entry.unsubscribe();
        }
        cache.clear();
      } else {
        // Clear only entries matching componentName
        for (const [key, entry] of cache.entries()) {
          if (key.startsWith(componentName)) {
            entry.unsubscribe();
            cache.delete(key);
          }
        }
      }
      return cache;
    },
  );
}
export function createPivotConfig(
  canvas: CanvasEntity,
  // The exact-selection surface of the component; see `canvasExactSurface`.
  surface: string,
  tableSpecStore: Readable<PivotSpec | TableSpec>,
  pivotState: Writable<PivotState>,
  timeAndFilterStore: Readable<TimeAndFilterStore>,
  selfFilteredDimensions?: Readable<Set<string>>,
): Readable<PivotDataStoreConfig> {
  const selfFilteredStore = selfFilteredDimensions ?? readable(null);
  // The key of the config this component last built. Each component keeps its
  // own: a key shared by the tables of a canvas would differ on every rebuild
  // (as on each canvas refresh), resetting the paging of every scrolled table.
  let lastKey: string | undefined;

  return derived(
    [
      canvas.specStore,
      tableSpecStore,
      pivotState,
      timeAndFilterStore,
      selfFilteredStore,
      canvas.exactMeasures,
    ],
    ([
      $canvasData,
      $tableSpec,
      $pivotState,
      $timeAndFilterStore,
      $selfFiltered,
    ]) => {
      const { timeRange, comparisonTimeRange, where } = $timeAndFilterStore;
      const metricsViewName = $tableSpec.metrics_view;
      // The exact selection of this component. Read through the entity so the
      // context-key check applies; `canvas.exactMeasures` above re-runs this
      // derivation when the selection changes.
      const selectedExact = canvas.currentExactMeasures(surface);
      const metricsView =
        $canvasData?.data?.metricsViews[metricsViewName]?.state?.validSpec;
      const ready =
        !!metricsViewName &&
        !!metricsView &&
        ($timeAndFilterStore.hasTimeSeries === false ||
          ($timeAndFilterStore.hasTimeSeries === true &&
            !!timeRange?.start &&
            !!timeRange?.end));

      let queryWhere: V1Expression | undefined;
      if (!$selfFiltered || $selfFiltered.size === 0) {
        queryWhere = where;
      } else {
        // Only exclude dimensions the pivot itself applied via click-to-filter
        queryWhere = excludeOwnDimensionFilters(where, [...$selfFiltered]);
      }

      const config =
        "columns" in $tableSpec
          ? processFlat(
              $tableSpec,
              $pivotState,
              queryWhere,
              metricsView,
              $timeAndFilterStore,
              comparisonTimeRange,
              timeRange,
              ready,
              selectedExact,
            )
          : processPivot(
              $tableSpec,
              $pivotState,
              queryWhere,
              metricsView,
              $timeAndFilterStore,
              comparisonTimeRange,
              timeRange,
              ready,
              selectedExact,
            );

      // A changed config starts the rows from the first page again.
      const currentKey = getPivotConfigKey(config);
      if (lastKey !== currentKey) {
        lastKey = currentKey;
        if (config.pivot.rowPage !== 1) {
          pivotState.update((state) => ({
            ...state,
            rowPage: 1,
          }));
          config.pivot.rowPage = 1;
        }
      }

      return config;
    },
  );
}

function processPivot(
  $tableSpec: PivotSpec,
  $pivotState: PivotState,
  where: V1Expression | undefined,
  metricsView: V1MetricsViewSpec | undefined,
  $timeAndFilterStore: TimeAndFilterStore,
  comparisonTimeRange: V1TimeRange | undefined,
  timeRange: V1TimeRange,
  ready: boolean,
  selectedExact: ReadonlySet<string> = new Set(),
) {
  const enableComparison =
    canEnablePivotComparison($pivotState, comparisonTimeRange?.start) &&
    $timeAndFilterStore.showTimeComparison;
  const pivot = withoutStaleComparisonSort($pivotState, enableComparison);

  const ephemeralMeasures = ephemeralSpecsToDefs($tableSpec.adhoc_measures);
  const ephemeralMeasureNames = ephemeralMeasureNameSet(ephemeralMeasures);

  // Per-field label and format overrides are applied to the metrics view
  // fields here, so the shared column definitions need no knowledge of them.
  const fields = applyFieldConfigToMetricsView(
    appendEphemeralSpecMeasures(metricsView?.measures || [], ephemeralMeasures),
    metricsView?.dimensions || [],
    $tableSpec,
  );

  const baseMeasureNames = fieldNames($tableSpec.measures);
  const exactMeasures = canvasExactRequestNames(
    baseMeasureNames,
    selectedExact,
  );

  const config: PivotDataStoreConfig = {
    ready,
    exactMeasures,
    measureNames: baseMeasureNames.flatMap((name) => {
      const group = [name];
      // Comparison columns are not supported for ephemeral measures.
      if (enableComparison && !ephemeralMeasureNames.has(name)) {
        group.push(
          `${name}${COMPARISON_DELTA}`,
          `${name}${COMPARISON_PERCENT}`,
        );
      }
      return group;
    }),
    rowDimensionNames: fieldNames($tableSpec.row_dimensions),
    colDimensionNames: fieldNames($tableSpec.col_dimensions),
    allMeasures: fields.measures,
    ephemeralMeasures,
    allDimensions: fields.dimensions,
    whereFilter: where ?? createAndExpression([]),
    searchText: "",
    isFlat: false,
    measuresOnRows: $tableSpec.measures_on === "rows",
    pivot,
    enableComparison,
    comparisonTime: {
      start: comparisonTimeRange?.start,
      end: comparisonTimeRange?.end,
    },
    time: {
      timeStart: timeRange?.start,
      timeEnd: timeRange?.end,
      timeZone: timeRange.timeZone || "UTC",
      timeDimension: metricsView?.timeDimension || "",
    },
  };

  return config;
}

function processFlat(
  $tableSpec: TableSpec,
  $pivotState: PivotState,
  where: V1Expression | undefined,
  metricsView: V1MetricsViewSpec | undefined,
  $timeAndFilterStore: TimeAndFilterStore,
  comparisonTimeRange: V1TimeRange | undefined,
  timeRange: V1TimeRange,
  ready: boolean,
  selectedExact: ReadonlySet<string> = new Set(),
) {
  const columns = fieldNames($tableSpec.columns);
  const ephemeralMeasures = ephemeralSpecsToDefs($tableSpec.adhoc_measures);
  const ephemeralMeasureNames = ephemeralMeasureNameSet(ephemeralMeasures);
  const allMeasureNames = [
    ...(metricsView?.measures?.map((m) => m.name as string) || []),
    ...ephemeralMeasureNames,
  ];

  const measures = columns.filter((c) => allMeasureNames.includes(c)) || [];
  const dimensions = columns.filter((c) => !measures.includes(c)) || [];

  const enableComparison =
    canEnablePivotComparison($pivotState, comparisonTimeRange?.start) &&
    $timeAndFilterStore.showTimeComparison;
  const pivot = withoutStaleComparisonSort($pivotState, enableComparison);

  // Per-field label and format overrides are applied to the metrics view
  // fields here, so the shared column definitions need no knowledge of them.
  const fields = applyFieldConfigToMetricsView(
    appendEphemeralSpecMeasures(metricsView?.measures || [], ephemeralMeasures),
    metricsView?.dimensions || [],
    $tableSpec,
  );

  const exactMeasures = canvasExactRequestNames(measures, selectedExact);

  const config: PivotDataStoreConfig = {
    ready,
    exactMeasures,
    measureNames: (measures || []).flatMap((name) => {
      const group = [name];
      // Comparison columns are not supported for ephemeral measures.
      if (enableComparison && !ephemeralMeasureNames.has(name)) {
        group.push(
          `${name}${COMPARISON_DELTA}`,
          `${name}${COMPARISON_PERCENT}`,
        );
      }
      return group;
    }),
    rowDimensionNames: dimensions || [],
    colDimensionNames: [],
    allMeasures: fields.measures,
    ephemeralMeasures,
    allDimensions: fields.dimensions,
    whereFilter: where ?? createAndExpression([]),
    searchText: "",
    isFlat: true,
    pivot,
    enableComparison,
    comparisonTime: {
      start: comparisonTimeRange?.start,
      end: comparisonTimeRange?.end,
    },
    time: {
      timeStart: timeRange?.start,
      timeEnd: timeRange?.end,
      timeZone: timeRange.timeZone || "UTC",
      timeDimension: metricsView?.timeDimension || "",
    },
  };

  return config;
}

/**
 * A sort on a measure's delta or percent-change column cannot outlive the
 * comparison columns (the comparison may be switched off after the sort was
 * seeded or clicked), so it falls back to the measure's own value.
 */
function withoutStaleComparisonSort(
  state: PivotState,
  enableComparison: boolean,
): PivotState {
  const first = state.sorting[0];
  if (enableComparison || !first) return state;
  const split = splitComparisonColumnId(first.id);
  if (!split) return state;
  return { ...state, sorting: [{ ...first, id: split.measure }] };
}

export const usePivotForCanvas = (
  canvas: CanvasEntity,
  metricsViewStore: Readable<string>,
  pivotConfig: Readable<PivotDataStoreConfig>,
  visible: Readable<boolean>,
) => {
  const pivotDashboardContext: PivotDashboardContext = {
    runtimeClient: canvas.client,
    metricsViewName: metricsViewStore,
    queryClient: queryClient,
    enabled: visible,
  };

  const pivotDataStore = createPivotDataStore(
    pivotDashboardContext,
    pivotConfig,
  );

  return pivotDataStore;
};

/**
 * The row and column chips of a canvas pivot from its YAML, as "Go to
 * Explore" carries them. With `measures_on: rows` the measure chips follow
 * the row dimensions, as the innermost row level (see pivot-row-levels.ts).
 */
export function pivotChipsFromSpec(
  spec: PivotSpec,
  metricsViewSpec: V1MetricsViewSpec | undefined,
): { rows: PivotChipData[]; columns: PivotChipData[] } {
  const measureChips = tableFieldMapper(
    fieldNames(spec.measures),
    metricsViewSpec,
    spec.adhoc_measures,
  );
  const measuresOnRows = spec.measures_on === "rows";
  // A time column dimension's own order, or else the pivot's.
  const defaultTimeOrder = PIVOT_TIME_COLUMN_ORDERS.includes(
    spec.time_column_order as PivotTimeColumnOrder,
  )
    ? spec.time_column_order
    : undefined;
  const colDimensionNames = fieldNames(spec.col_dimensions);
  return {
    rows: [
      ...tableFieldMapper(fieldNames(spec.row_dimensions), metricsViewSpec),
      ...(measuresOnRows ? measureChips : []),
    ],
    columns: [
      ...tableFieldMapper(colDimensionNames, metricsViewSpec).map((chip, i) =>
        chip.type === PivotChipType.Time
          ? withTimeOrder(
              chip,
              fieldConfig(spec.col_dimensions, colDimensionNames[i])?.order ??
                defaultTimeOrder,
            )
          : chip,
      ),
      ...(measuresOnRows ? [] : measureChips),
    ],
  };
}

export function tableFieldMapper(
  fields: string[],
  metricViewSpec: V1MetricsViewSpec | undefined,
  ephemeralMeasures?: EphemeralMeasureSpec[],
) {
  const timeDimension = metricViewSpec?.timeDimension;
  const measures = metricViewSpec?.measures?.map((m) => m.name as string) || [];
  const ephemeralByName = new Map(
    (ephemeralMeasures ?? []).map((c) => [c.name, c]),
  );
  return fields.map((field) => {
    if (timeDimension && isTimeDimension(field, timeDimension)) {
      const grain = getTimeGrainFromDimension(field);
      return {
        id: grain,
        title: `Time ${grain}`,
        type: PivotChipType.Time,
      };
    }
    if (measures.includes(field) || ephemeralByName.has(field)) {
      return {
        id: field,
        title: ephemeralByName.get(field)?.display_name || field,
        type: PivotChipType.Measure,
      };
    }
    return {
      id: field,
      title: field,
      type: PivotChipType.Dimension,
    };
  });
}

export function memoizePivotConfig<
  Store extends Readable<PivotDataStoreConfig>,
>(
  storeGetter: (
    ctx: CanvasStore,
    metricsViewName: string,
    tableSpecStore: Readable<TableSpec | PivotSpec>,
    pivotState: Writable<PivotState>,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
  ) => Store,
) {
  const cache = new Map<string, Store>();
  return (
    ctx: CanvasStore,
    metricsViewName: string,
    tableSpecStore: Readable<TableSpec | PivotSpec>,
    pivotState: Writable<PivotState>,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
  ): Store => {
    return derived(tableSpecStore, ($tableSpec, set) => {
      const key = JSON.stringify($tableSpec);
      let store = cache.get(key);
      if (!store) {
        store = storeGetter(
          ctx,
          metricsViewName,
          tableSpecStore,
          pivotState,
          timeAndFilterStore,
        );
        cache.set(key, store);
      }
      return store.subscribe(set);
    }) as Store;
  };
}
