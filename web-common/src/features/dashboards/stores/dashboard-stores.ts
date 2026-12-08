import { LeaderboardContextColumn } from "@rilldata/web-common/features/dashboards/leaderboard-context-column";
import {
  getSelectedValuesInFilter,
  getWhereFilterExpressionIndex,
} from "@rilldata/web-common/features/dashboards/state-managers/selectors/dimension-filters";
import { correctExploreState } from "@rilldata/web-common/features/dashboards/stores/correct-explore-state.ts";
import { type ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import {
  createAndExpression,
  forEachIdentifier,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import { measureSelection } from "@rilldata/web-common/features/dashboards/time-series/measure-selection/measure-selection.ts";
import {
  TimeRangePreset,
  type DashboardTimeControls,
  type ScrubRange,
  type TimeRange,
} from "@rilldata/web-common/lib/time/types";
import { DashboardState_ActivePage } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import type {
  V1ExploreSpec,
  V1Expression,
  V1MetricsViewSpec,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import { V1Operation } from "@rilldata/web-common/runtime-client";
import { derived, writable, type Readable } from "svelte/store";
import type { ExpandedState, SortingState } from "tanstack-table-8-svelte-5";
import {
  SortDirection,
  SortType,
} from "web-common/src/features/dashboards/proto-state/derived-types";
import { dedupePivotChips } from "../pivot/pivot-chip-utils";
import { expandKeyDepth } from "../pivot/pivot-expand-keys";
import {
  flattenPivotChips,
  placePivotColumns,
  placePivotRows,
  splitPivotChips,
  unflattenPivotChips,
} from "../pivot/pivot-utils";
import {
  PivotChipType,
  type PivotChipData,
  type PivotMeasureFormatting,
  type PivotNestLayout,
  type PivotTimeColumnOrder,
  type PivotTotalsRowPosition,
} from "../pivot/types";
import { pivotHasMeasuresOnRows } from "../pivot/pivot-row-levels";
import {
  isMinimizedAccessor,
  isSortOnChip,
  pivotHasSortField,
  sortsByMeasurePosition,
} from "../pivot/pivot-sorting";
import { parseMeasureExpression } from "../ephemeral-measures/expression-parser";
import { notifyEphemeralMeasureChange } from "../ephemeral-measures/notify";
import type { EphemeralMeasureDef } from "../ephemeral-measures/types";
import { getQueryContextKey } from "../exact-measures/query-context-key";
import type { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";

export interface MetricsExplorerStoreType {
  entities: Record<string, ExploreState>;
}
const { update: rawUpdate, subscribe } = writable({
  entities: {},
} as MetricsExplorerStoreType);

/**
 * Every mutation of the store runs through this wrapper, so the exact-measure
 * selection of a dashboard resets as soon as its query context changes
 * (filters, time controls, view, sorting); see `getQueryContextKey`. Doing it
 * here covers reducers, URL sync and navigation alike, and costs nothing while
 * no measure is selected.
 */
const update: typeof rawUpdate = (updater) =>
  rawUpdate((state) => {
    const next = updater(state);
    for (const exploreState of Object.values(next.entities)) {
      if (
        exploreState.exactMeasures &&
        exploreState.exactMeasures.contextKey !==
          getQueryContextKey(exploreState)
      ) {
        delete exploreState.exactMeasures;
      }
    }
    return next;
  });

export const updateMetricsExplorerByName = (
  name: string,
  callback: (exploreState: ExploreState) => void,
) => {
  update((state) => {
    if (!state.entities[name]) {
      return state;
    }

    callback(state.entities[name]);
    return state;
  });
};

export function includeExcludeModeFromFilters(
  filters: V1Expression | undefined,
) {
  const map = new Map<string, boolean>();
  if (!filters) return map;
  forEachIdentifier(filters, (e, ident) => {
    if (
      e.cond?.op === V1Operation.OPERATION_NIN ||
      e.cond?.op === V1Operation.OPERATION_NLIKE ||
      e.cond?.op === V1Operation.OPERATION_NEQ
    ) {
      map.set(ident, true);
    }
  });
  return map;
}

// syncEphemeralMeasures drops ephemeral measures that reference measures no
// longer in the explore, so a spec change never leaves views permanently
// erroring. Must run before syncMeasures/syncDimensions, which treat the
// remaining ephemeral measure names as valid.
function syncEphemeralMeasures(
  explore: V1ExploreSpec,
  exploreState: ExploreState,
) {
  if (!exploreState.ephemeralMeasures?.length) return;
  const measuresSet = new Set(explore.measures ?? []);
  const dimensionsSet = new Set(explore.dimensions ?? []);
  exploreState.ephemeralMeasures = exploreState.ephemeralMeasures.filter(
    (def) => {
      // A field later added to the spec with the same name must win;
      // otherwise the stale definition would silently shadow it in requests.
      if (measuresSet.has(def.name) || dimensionsSet.has(def.name)) {
        return false;
      }
      const parsed = parseMeasureExpression(def.expression);
      if (parsed.error) return false;
      return parsed.refs.every((ref) => measuresSet.has(ref));
    },
  );
  if (!exploreState.ephemeralMeasures.length) {
    exploreState.ephemeralMeasures = undefined;
  }
}

function syncMeasures(explore: V1ExploreSpec, exploreState: ExploreState) {
  const measuresSet = new Set(explore.measures ?? []);
  // Ephemeral measure names are valid anywhere a measure name is used.
  const validNames = new Set([
    ...measuresSet,
    ...(exploreState.ephemeralMeasures?.map((def) => def.name) ?? []),
  ]);

  // sync measures with selected leaderboard measure and ensure default measure is set
  if (explore.measures?.length) {
    const defaultMeasure = explore.measures[0];
    if (!validNames.has(exploreState.leaderboardSortByMeasureName)) {
      exploreState.leaderboardSortByMeasureName = defaultMeasure;
    }
    if (!exploreState.leaderboardMeasureNames?.length) {
      exploreState.leaderboardMeasureNames = [defaultMeasure];
    }
    // Ensure leaderboardSortByMeasureName is in leaderboardMeasureNames (sync invariant)
    if (
      exploreState.leaderboardMeasureNames?.length &&
      exploreState.leaderboardSortByMeasureName &&
      !exploreState.leaderboardMeasureNames.includes(
        exploreState.leaderboardSortByMeasureName,
      )
    ) {
      exploreState.leaderboardSortByMeasureName =
        exploreState.leaderboardMeasureNames[0];
    }
  }

  if (
    exploreState.tdd.expandedMeasureName &&
    !validNames.has(exploreState.tdd.expandedMeasureName)
  ) {
    exploreState.tdd.expandedMeasureName = undefined;
  }

  if (exploreState.allMeasuresVisible) {
    // this makes sure that the visible keys is in sync with list of measures
    // (ephemeral measures count as selectable measures too)
    exploreState.visibleMeasures = [
      ...measuresSet,
      ...(exploreState.ephemeralMeasures?.map((def) => def.name) ?? []),
    ];
  } else {
    // remove any visible measures that doesn't exist anymore
    exploreState.visibleMeasures = exploreState.visibleMeasures.filter((m) =>
      validNames.has(m),
    );
    // If there are no visible measures, make the first measure visible
    if (explore.measures?.length && exploreState.visibleMeasures.length === 0) {
      exploreState.visibleMeasures = [explore.measures[0]];
    }
  }
}

function syncDimensions(explore: V1ExploreSpec, exploreState: ExploreState) {
  // Having a map here improves the lookup for existing dimension name
  const dimensionsSet = new Set(explore.dimensions ?? []);
  const measuresSet = new Set(explore.measures ?? []);

  if (
    exploreState.selectedDimensionName &&
    !dimensionsSet.has(exploreState.selectedDimensionName)
  ) {
    exploreState.selectedDimensionName = undefined;
    exploreState.activePage = DashboardState_ActivePage.DEFAULT;
  }

  const ephemeralMeasureNames = new Set(
    exploreState.ephemeralMeasures?.map((def) => def.name) ?? [],
  );

  // The rows hold dimensions and time grains, and the measures when measures
  // are on rows
  const countRowMeasures = () =>
    exploreState.pivot.rows.filter(
      (chip) => chip.type === PivotChipType.Measure,
    ).length;
  const rowMeasureCount = countRowMeasures();
  exploreState.pivot.rows = exploreState.pivot.rows.filter((chip) => {
    if (chip.type === PivotChipType.Time) return true;
    if (chip.type === PivotChipType.Measure) {
      return measuresSet.has(chip.id) || ephemeralMeasureNames.has(chip.id);
    }
    return dimensionsSet.has(chip.id);
  });

  const columnCount = exploreState.pivot.columns.length;
  exploreState.pivot.columns = exploreState.pivot.columns.filter(
    (col) =>
      measuresSet.has(col.id) ||
      dimensionsSet.has(col.id) ||
      ephemeralMeasureNames.has(col.id) ||
      col.type === PivotChipType.Time,
  );
  const columnRemoved = exploreState.pivot.columns.length !== columnCount;

  const rowMeasureRemoved = countRowMeasures() !== rowMeasureCount;

  // A sort on a field the spec no longer has goes with its chip, as the
  // pivot's queries would fail on it. A sort on a measure under one column
  // value is positional, so it goes once any column chip is removed: its
  // indexes would point at other fields. With measures on rows the totals and
  // value columns sort by the first measure, so a measure removed from the
  // rows retargets those sorts as well (see removeEphemeralMeasure). A row
  // dimension does not: the sorts name column values and measures only.
  exploreState.pivot.sorting = exploreState.pivot.sorting.filter(
    (sort) =>
      pivotHasSortField(sort.id, exploreState.pivot) &&
      !(columnRemoved && isMinimizedAccessor(sort.id)) &&
      !(rowMeasureRemoved && sortsByMeasurePosition(sort.id, true)),
  );

  if (exploreState.allDimensionsVisible) {
    // this makes sure that the visible keys is in sync with list of dimensions
    exploreState.visibleDimensions = [...dimensionsSet];
  } else {
    // remove any visible dimensions that doesn't exist anymore
    exploreState.visibleDimensions = exploreState.visibleDimensions
      ? exploreState.visibleDimensions.filter((d) => dimensionsSet.has(d))
      : [];
  }
}

function applyPivotRows(exploreState: ExploreState, value: PivotChipData[]) {
  exploreState.pivot.rowPage = 1;
  exploreState.pivot.activeCell = null;

  // Measures in the rows put the measures on rows: they follow the row
  // dimensions as one block and take the rest of the measures with them
  const { rows, columns } = placePivotRows(
    dedupePivotChips(value),
    exploreState.pivot.columns,
  );
  const dimensions = splitPivotChips(rows).dimension;

  // Only branches in the unchanged dimension prefix can still be open;
  // measures on rows are the innermost level and never part of a branch.
  // Compare chip types as well as ids so time grains and ordinary
  // dimensions with the same name cannot inherit each other's expansion.
  const previousDimensions = splitPivotChips(exploreState.pivot.rows).dimension;
  let sharedDepth = 0;
  while (
    sharedDepth < dimensions.length &&
    dimensions[sharedDepth].id === previousDimensions[sharedDepth]?.id &&
    dimensions[sharedDepth].type === previousDimensions[sharedDepth]?.type
  ) {
    sharedDepth++;
  }
  const expanded = exploreState.pivot.expanded;
  exploreState.pivot.expanded =
    expanded === true
      ? sharedDepth === previousDimensions.length
        ? true
        : {}
      : Object.fromEntries(
          Object.entries(expanded).filter(([key]) => {
            const depth = expandKeyDepth(key);
            return depth <= sharedDepth && depth < dimensions.length;
          }),
        );

  // The level follows its dimension when rows move.
  // If that dimension is gone, a level past the last dimension drops to the last one,
  // so a dimension added later doesn't open by itself.
  const expandLevel = exploreState.pivot.expandLevel;
  if (expandLevel) {
    const levelChip = previousDimensions[expandLevel];
    const levelIndex = dimensions.findIndex(
      (d) => d.id === levelChip?.id && d.type === levelChip?.type,
    );
    exploreState.pivot.expandLevel =
      levelIndex >= 0
        ? levelIndex
        : Math.min(expandLevel, Math.max(dimensions.length - 1, 0));
  }

  if (exploreState.pivot.sorting.length) {
    const accessor = exploreState.pivot.sorting[0].id;
    if (!isSortOnChip(accessor, dimensions?.[0])) {
      exploreState.pivot.sorting = [];
    }
  }

  exploreState.pivot.rows = rows;
  exploreState.pivot.columns = columns;
}

function applyPivotColumns(exploreState: ExploreState, value: PivotChipData[]) {
  exploreState.pivot.rowPage = 1;
  exploreState.pivot.activeCell = null;

  // A measure placed in the columns takes the rest of the measures out of
  // the rows, so the measures are never split across the zones
  const { rows, columns } = placePivotColumns(
    dedupePivotChips(value),
    exploreState.pivot.rows,
  );

  if (exploreState.pivot.sorting.length) {
    const accessor = exploreState.pivot.sorting[0].id;

    if (exploreState.pivot.tableMode === "flat") {
      const validAccessors = columns.map((d) => d.id);
      if (!validAccessors.includes(accessor)) {
        exploreState.pivot.sorting = [];
      }
    } else if (!isSortOnChip(accessor, rows?.[0])) {
      exploreState.pivot.sorting = [];
    }
  }
  exploreState.pivot.rows = rows;
  exploreState.pivot.columns = columns;
}

const metricsViewReducers = {
  init(name: string, initState: ExploreState) {
    update((state) => {
      state.entities[name] = structuredClone(initState);
      state.entities[name].name = name;

      return state;
    });
  },

  mergePartialExplorerEntity(
    name: string,
    partialExploreState: Partial<ExploreState>,
    expressionFilterManager?: ExpressionFilterManager,
    timeFilterManager?: TimeFilterManager,
  ) {
    partialExploreState = structuredClone(partialExploreState);

    updateMetricsExplorerByName(name, (exploreState) => {
      for (const key in partialExploreState) {
        exploreState[key] = partialExploreState[key];
      }

      if (expressionFilterManager) {
        const mvName =
          expressionFilterManager.metricsViewsProvider.metricsViewNames[0];
        if (mvName) {
          exploreState.whereFilter =
            expressionFilterManager.topLevelJoiner.expr[mvName] ??
            createAndExpression([]);
          exploreState.dimensionsWithInlistFilter =
            expressionFilterManager.inList;
        }
      }

      if (timeFilterManager)
        setFromTimeManager(exploreState, timeFilterManager);

      // this hack is needed since what is shown for comparison is not a single source
      // TODO: use an enum and get rid of this
      if (!partialExploreState.showTimeComparison) {
        exploreState.showTimeComparison = false;
      }
      // Partial comes from convertURLSearchParamsToFullExploreState and is already corrected
    });
  },

  // TODO: There is a single use of this. Find a way to merge this into rest of the flow from DashboardStateSync
  sync(name: string, explore: V1ExploreSpec) {
    if (!name || !explore || !explore.measures) return;
    updateMetricsExplorerByName(name, (exploreState) => {
      // remove ephemeral measures referencing non existent measures
      syncEphemeralMeasures(explore, exploreState);

      // remove references to non existent measures
      syncMeasures(explore, exploreState);

      // remove references to non existent dimensions
      syncDimensions(explore, exploreState);
    });
  },

  syncExpressionFilter(
    name: string,
    expressionFilterManager: ExpressionFilterManager,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      const mvName =
        expressionFilterManager.metricsViewsProvider.metricsViewNames[0];
      if (!mvName) return;

      const newWhereFilter =
        expressionFilterManager.topLevelJoiner.expr[mvName] ??
        createAndExpression([]);
      // Read before whereFilter is replaced, since the pin moves with the values it points at.
      exploreState.tdd.pinIndex = getUpdatedPinIndex(
        exploreState.tdd.pinIndex,
        exploreState.selectedComparisonDimension,
        exploreState.whereFilter,
        newWhereFilter,
      );

      exploreState.whereFilter = newWhereFilter;
      exploreState.dimensionsWithInlistFilter = expressionFilterManager.inList;
    });
  },

  syncTimeFilters(name: string, timeFilterManager: TimeFilterManager) {
    if (!name) return;
    updateMetricsExplorerByName(name, (exploreState) => {
      const showedComparison = exploreState.showTimeComparison;
      setFromTimeManager(exploreState, timeFilterManager);

      // Delta sorts need a comparison, so turning it off resets them;
      // turning it on resets a percent of total sort, as the comparison toggle always has.
      const sortType = exploreState.dashboardSortType;
      if (
        (showedComparison &&
          !exploreState.showTimeComparison &&
          (sortType === SortType.DELTA_PERCENT ||
            sortType === SortType.DELTA_ABSOLUTE)) ||
        (!showedComparison &&
          exploreState.showTimeComparison &&
          sortType === SortType.PERCENT)
      ) {
        exploreState.dashboardSortType = SortType.VALUE;
        exploreState.sortDirection = SortDirection.DESCENDING;
      }
    });
  },

  setPivotMode(name: string, mode: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      if (mode) {
        exploreState.activePage = DashboardState_ActivePage.PIVOT;
      } else if (exploreState.selectedDimensionName) {
        exploreState.activePage = DashboardState_ActivePage.DIMENSION_TABLE;
      } else if (exploreState.tdd.expandedMeasureName) {
        exploreState.activePage =
          DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL;
      } else {
        exploreState.activePage = DashboardState_ActivePage.DEFAULT;
      }
    });
  },

  setPivotRows(name: string, value: PivotChipData[]) {
    updateMetricsExplorerByName(name, (exploreState) =>
      applyPivotRows(exploreState, value),
    );
  },

  setPivotColumns(name: string, value: PivotChipData[]) {
    updateMetricsExplorerByName(name, (exploreState) =>
      applyPivotColumns(exploreState, value),
    );
  },

  /**
   * Moves a dimension between the rows and the columns,
   * after the dimensions of the zone it joins.
   * One update, so the url records the whole move.
   */
  movePivotDimension(name: string, id: string, toRows: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      const { rows, columns } = exploreState.pivot;
      const chip = (toRows ? columns : rows).find((c) => c.id === id);
      if (!chip || chip.type === PivotChipType.Measure) return;
      const append = (chips: PivotChipData[]) => {
        const { dimension, measure } = splitPivotChips(chips);
        return [...dimension, chip, ...measure];
      };
      if (toRows) {
        applyPivotColumns(
          exploreState,
          columns.filter((c) => c.id !== id),
        );
        applyPivotRows(exploreState, append(exploreState.pivot.rows));
      } else {
        applyPivotRows(
          exploreState,
          rows.filter((c) => c.id !== id),
        );
        applyPivotColumns(exploreState, append(exploreState.pivot.columns));
      }
    });
  },

  addPivotField(name: string, value: PivotChipData, rows: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      // Already placed in either zone: nothing to add. The sidebar hides
      // placed fields, but its list can lag behind the state.
      const isPlaced = [
        ...exploreState.pivot.rows,
        ...exploreState.pivot.columns,
      ].some((chip) => chip.id === value.id);
      if (isPlaced) return;

      exploreState.pivot.rowPage = 1;
      exploreState.pivot.activeCell = null;

      // A field added to the rows goes after the row dimensions or the
      // measures, which stay last. Measures are one axis: adding one to a zone
      // moves them all there.
      if (rows) {
        const placed = placePivotRows(
          [...exploreState.pivot.rows, value],
          exploreState.pivot.columns,
        );
        exploreState.pivot.rows = placed.rows;
        exploreState.pivot.columns = placed.columns;
      } else if (value.type === PivotChipType.Measure) {
        const placed = placePivotColumns(
          [...exploreState.pivot.columns, value],
          exploreState.pivot.rows,
        );
        exploreState.pivot.rows = placed.rows;
        exploreState.pivot.columns = placed.columns;
      } else {
        exploreState.pivot.columns.push(value);
      }
    });
  },

  /**
   * Moves the measures between the columns and the rows. On rows they are the
   * innermost row level, after the row dimensions (see pivot-row-levels.ts).
   * A sort on the first row dimension stays, since it names the same column
   * in both layouts; any other sort is reset, since its keys differ between
   * the layouts. The expanded rows stay, since they only name row dimensions.
   */
  setPivotMeasuresOnRows(name: string, onRows: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      const { dimension: columnDimensions, measure: columnMeasures } =
        splitPivotChips(exploreState.pivot.columns);
      const { dimension: rowDimensions, measure: rowMeasures } =
        splitPivotChips(exploreState.pivot.rows);
      // Already in place: keep the sort.
      if (onRows ? !columnMeasures.length : !rowMeasures.length) return;
      const measures = [...rowMeasures, ...columnMeasures];

      exploreState.pivot = {
        ...exploreState.pivot,
        rows: onRows ? [...rowDimensions, ...measures] : rowDimensions,
        columns: onRows ? columnDimensions : [...columnDimensions, ...measures],
        sorting: exploreState.pivot.sorting.filter((sort) =>
          isSortOnChip(sort.id, rowDimensions[0]),
        ),
        rowPage: 1,
        activeCell: null,
      };
    });
  },

  setPivotExpanded(name: string, expanded: ExpandedState) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = { ...exploreState.pivot, expanded };
    });
  },

  // Opening rows by level starts over: rows toggled by hand and their
  // "Show more" limits are cleared.
  setPivotExpandLevel(name: string, expandLevel: number) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        expandLevel,
        expanded: {},
        nestedRowLimits: {},
        activeCell: null,
      };
    });
  },

  setPivotComparison(name: string, enableComparison: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = { ...exploreState.pivot, enableComparison };
    });
  },

  setPivotSort(name: string, sorting: SortingState) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        sorting,
        rowPage: 1,
        activeCell: null,
      };
    });
  },

  setPivotColumnPage(name: string, pageNumber: number) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        columnPage: pageNumber,
      };
    });
  },

  setPivotRowPage(name: string, pageNumber: number) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        rowPage: pageNumber,
      };
    });
  },

  setPivotActiveCell(name: string, rowId: string, columnId: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot.activeCell = { rowId, columnId };
    });
  },

  removePivotActiveCell(name: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot.activeCell = null;
    });
  },

  createPivot(name: string, rows: PivotChipData[], columns: PivotChipData[]) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.activePage = DashboardState_ActivePage.PIVOT;
      exploreState.pivot = {
        ...exploreState.pivot,
        rows: dedupePivotChips(rows),
        columns: dedupePivotChips(columns),
        expanded: {},
        expandLevel: undefined,
        sorting: [],
        columnPage: 1,
        rowPage: 1,
        activeCell: null,
      };
    });
  },

  setExpandedMeasureName(name: string, measureName: string | undefined) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.tdd.expandedMeasureName = measureName;
      if (measureName) {
        exploreState.activePage =
          DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL;
      } else {
        exploreState.activePage = DashboardState_ActivePage.DEFAULT;
      }

      // If going into TDD view and already having a comparison dimension,
      // then set the pinIndex
      if (exploreState.selectedComparisonDimension) {
        exploreState.tdd.pinIndex = getPinIndexForDimension(
          exploreState,
          exploreState.selectedComparisonDimension,
        );
      }
    });
  },

  setPinIndex(name: string, index: number) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.tdd.pinIndex = index;
    });
  },

  setTDDChartType(name: string, type: TDDChart) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.tdd.chartType = type;
    });
  },

  setSelectedTimeRange(name: string, timeRange: DashboardTimeControls) {
    measureSelection.clear();

    updateMetricsExplorerByName(name, (exploreState) => {
      setSelectedScrubRange(exploreState, undefined);
      exploreState.selectedTimeRange = timeRange;
    });
  },

  setSelectedScrubRange(name: string, scrubRange: ScrubRange | undefined) {
    if (!scrubRange) measureSelection.clear();

    updateMetricsExplorerByName(name, (exploreState) => {
      setSelectedScrubRange(exploreState, scrubRange);
    });
  },

  setMetricDimensionName(name: string, dimensionName: string | null) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.selectedDimensionName = dimensionName ?? undefined;
      if (dimensionName) {
        exploreState.activePage = DashboardState_ActivePage.DIMENSION_TABLE;
      } else {
        exploreState.activePage = DashboardState_ActivePage.DEFAULT;
      }
    });
  },

  setComparisonDimension(name: string, dimensionName: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.selectedComparisonDimension = dimensionName;
      exploreState.tdd.pinIndex = getPinIndexForDimension(
        exploreState,
        dimensionName,
      );
    });
  },

  disableAllComparisons(name: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.selectedComparisonDimension = undefined;
    });
  },

  setSelectedComparisonRange(
    name: string,
    comparisonTimeRange: DashboardTimeControls,
    metricsViewSpec: V1MetricsViewSpec,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      if (comparisonTimeRange) {
        exploreState.showTimeComparison = true;
      }
      exploreState.selectedComparisonTimeRange = comparisonTimeRange;
      correctExploreState(metricsViewSpec, exploreState);
    });
  },

  setTimeZone(name: string, zoneIANA: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      // Reset scrub when timezone changes
      setSelectedScrubRange(exploreState, undefined);

      exploreState.selectedTimezone = zoneIANA;
    });
  },

  setTimeDimension(name: string, column: string) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.selectedTimeDimension = column;
    });
  },

  displayTimeComparison(name: string, showTimeComparison: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.showTimeComparison = showTimeComparison;
    });
  },

  selectTimeRange(
    name: string,
    timeRange: TimeRange,
    timeGrain: V1TimeGrain,
    comparisonTimeRange: DashboardTimeControls | undefined,
    metricsViewSpec: V1MetricsViewSpec,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      if (!timeRange.name) return;

      // Reset scrub when range changes
      setSelectedScrubRange(exploreState, undefined);

      if (timeRange.name === TimeRangePreset.ALL_TIME) {
        exploreState.showTimeComparison = false;
      }

      exploreState.selectedTimeRange = {
        ...timeRange,
        interval: timeGrain,
      };

      exploreState.selectedComparisonTimeRange = comparisonTimeRange;

      correctExploreState(metricsViewSpec, exploreState);
    });
  },

  setTimeGrain(name: string, timeGrain: V1TimeGrain) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.adaptiveTimeGrain = false;
      exploreState.selectedTimeRange = {
        ...(exploreState.selectedTimeRange as DashboardTimeControls),
        interval: timeGrain,
      };
    });
  },

  remove(name: string) {
    update((state) => {
      delete state.entities[name];
      return state;
    });
  },

  /**
   * Switches the pivot between the nested and the flat table, as the toolbar
   * does. Going flat keeps the nested rows in the pivot state, and going back
   * places the flat table's fields that way again (see unflattenPivotChips).
   */
  setPivotFlat(name: string, flat: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      const pivot = exploreState.pivot;
      if ((pivot.tableMode === "flat") === flat) return;
      let rows: PivotChipData[] = [];
      let columns: PivotChipData[];
      let nestLayout: PivotNestLayout | undefined;
      if (flat) {
        nestLayout = {
          rows: pivot.rows.map(({ id, type }) => ({ id, type })),
          measuresOnRows: pivotHasMeasuresOnRows(pivot),
        };
        // A flat table has no measure axis: measures on rows become columns
        columns = flattenPivotChips(pivot.rows, pivot.columns);
      } else {
        ({ rows, columns } = unflattenPivotChips(
          pivot.columns,
          pivot.nestLayout ?? null,
        ));
      }
      exploreState.pivot = {
        ...pivot,
        tableMode: flat ? "flat" : "nest",
        nestLayout,
        rows: dedupePivotChips(rows),
        columns: dedupePivotChips(columns),
        sorting: [],
        expanded: {},
        expandLevel: undefined,
        activeCell: null,
      };
    });
  },

  setPivotRowLimit(name: string, limit: number | undefined) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        rowLimit: limit,
        expanded: {},
        nestedRowLimits: {},
        outermostRowLimit: undefined,
        rowPage: 1,
        activeCell: null,
      };
    });
  },

  // Turning a totals row on can place it in the same update,
  // so the url records both.
  setPivotTotals(
    name: string,
    showTotalsColumn: boolean,
    showTotalsRow: boolean,
    totalsRowPosition?: PivotTotalsRowPosition,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        showTotalsColumn,
        showTotalsRow,
        ...(totalsRowPosition ? { totalsRowPosition } : {}),
        expanded: {},
        activeCell: null,
        rowPage: 1,
      };
    });
  },

  // Presentation-only: the totals row keeps the same data and row id, so no
  // expansion, paging or query state needs to reset.
  setPivotTotalsRowPosition(name: string, position: PivotTotalsRowPosition) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        totalsRowPosition: position,
      };
    });
  },

  // Reversing the time columns moves every column to another position, so
  // the state that points at columns by position resets: the column page,
  // the active cell and a sort on a measure under one column value. Expanded
  // rows are keyed by row values and stay open.
  setPivotTimeColumnOrder(name: string, order: PivotTimeColumnOrder) {
    updateMetricsExplorerByName(name, (exploreState) => {
      if ((exploreState.pivot.timeColumnOrder ?? "asc") === order) return;
      exploreState.pivot = {
        ...exploreState.pivot,
        timeColumnOrder: order,
        sorting: exploreState.pivot.sorting.filter(
          (sort) => !isMinimizedAccessor(sort.id),
        ),
        columnPage: 1,
        rowPage: 1,
        activeCell: null,
      };
    });
  },

  setPivotMeasureFormatting(
    name: string,
    measureName: string,
    fmt: PivotMeasureFormatting | null,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      const measureFormatting = { ...exploreState.pivot.measureFormatting };
      if (fmt) {
        measureFormatting[measureName] = fmt;
      } else {
        delete measureFormatting[measureName];
      }
      exploreState.pivot = {
        ...exploreState.pivot,
        measureFormatting,
      };
    });
  },

  // Ephemeral measure changes confirm themselves with a toast, so every entry
  // point (the dialog, the pivot sidebar and header chips) confirms alike.
  addEphemeralMeasure(name: string, def: EphemeralMeasureDef) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.ephemeralMeasures = [
        ...(exploreState.ephemeralMeasures ?? []),
        def,
      ];
      // The new measure goes first, where the user looks for it: the first
      // shown measure (and so the first big number and chart) of the explore
      // view, and in Pivot also the first measure column.
      exploreState.visibleMeasures = [
        def.name,
        ...exploreState.visibleMeasures,
      ];
      exploreState.allMeasuresVisible = false;
      if (exploreState.activePage === DashboardState_ActivePage.PIVOT) {
        const pivot = exploreState.pivot;
        pivot.rowPage = 1;
        pivot.activeCell = null;
        // The measures are one axis, in the rows or in the columns, and the
        // new one joins them there.
        const onRows = pivotHasMeasuresOnRows(pivot);
        const zone = onRows ? pivot.rows : pivot.columns;
        const firstMeasure = zone.findIndex(
          (chip) => chip.type === PivotChipType.Measure,
        );
        // A nested table's sort on a measure under a column value names the
        // measure by position, which inserting before it shifts.
        if (firstMeasure !== -1 && pivot.tableMode !== "flat") {
          pivot.sorting = pivot.sorting.filter(
            (sort) => !sortsByMeasurePosition(sort.id, onRows),
          );
        }
        zone.splice(firstMeasure === -1 ? zone.length : firstMeasure, 0, {
          id: def.name,
          title: def.displayName,
          type: PivotChipType.Measure,
        });
      }
    });
    notifyEphemeralMeasureChange("created", def.displayName);
  },

  updateEphemeralMeasure(name: string, def: EphemeralMeasureDef) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot.rowPage = 1;
      exploreState.pivot.activeCell = null;
      exploreState.ephemeralMeasures = (
        exploreState.ephemeralMeasures ?? []
      ).map((d) => (d.name === def.name ? def : d));
      // Chip titles are denormalized; keep any placed pivot chip in sync on rename.
      const rename = (chip: PivotChipData) =>
        chip.id === def.name ? { ...chip, title: def.displayName } : chip;
      exploreState.pivot.rows = exploreState.pivot.rows.map(rename);
      exploreState.pivot.columns = exploreState.pivot.columns.map(rename);
    });
    notifyEphemeralMeasureChange("updated", def.displayName);
  },

  // Removes every use of the measure even when its definition is already
  // gone, and confirms the removal of a definition.
  removeEphemeralMeasure(
    name: string,
    measureName: string,
    explore: V1ExploreSpec | undefined,
  ) {
    let removed: EphemeralMeasureDef | undefined;
    updateMetricsExplorerByName(name, (exploreState) => {
      removed = exploreState.ephemeralMeasures?.find(
        (d) => d.name === measureName,
      );
      exploreState.ephemeralMeasures = (
        exploreState.ephemeralMeasures ?? []
      ).filter((d) => d.name !== measureName);

      // Remove all usages across views.
      const pivot = exploreState.pivot;
      pivot.rowPage = 1;
      pivot.activeCell = null;
      const wasOnRows = pivotHasMeasuresOnRows(pivot);
      const chipCount = pivot.rows.length + pivot.columns.length;
      pivot.rows = pivot.rows.filter((chip) => chip.id !== measureName);
      pivot.columns = pivot.columns.filter((chip) => chip.id !== measureName);
      const chipRemoved =
        pivot.rows.length + pivot.columns.length !== chipCount;
      // A sort on a measure under a column value names the measure by
      // position, which removing a measure before it shifts. The row header
      // and totals sorts of measures on rows go when the last measure leaves
      // the rows.
      pivot.sorting = pivot.sorting.filter(
        (s) =>
          s.id !== measureName &&
          !(chipRemoved && sortsByMeasurePosition(s.id, wasOnRows)) &&
          pivotHasSortField(s.id, pivot),
      );
      if (exploreState.pivot.measureFormatting?.[measureName]) {
        const measureFormatting = { ...exploreState.pivot.measureFormatting };
        delete measureFormatting[measureName];
        exploreState.pivot.measureFormatting = measureFormatting;
      }

      exploreState.visibleMeasures = exploreState.visibleMeasures.filter(
        (m) => m !== measureName,
      );
      exploreState.leaderboardMeasureNames = (
        exploreState.leaderboardMeasureNames ?? []
      ).filter((m) => m !== measureName);
      if (exploreState.leaderboardSortByMeasureName === measureName) {
        exploreState.leaderboardSortByMeasureName =
          exploreState.leaderboardMeasureNames[0] ??
          exploreState.visibleMeasures[0] ??
          "";
      }
      if (exploreState.tdd.expandedMeasureName === measureName) {
        exploreState.tdd.expandedMeasureName = undefined;
        if (
          exploreState.activePage ===
          DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL
        ) {
          exploreState.activePage = DashboardState_ActivePage.DEFAULT;
        }
      }

      // The removed measure may have been the only visible or leaderboard
      // measure; restore the spec defaults so views never end up measure-less.
      if (explore) syncMeasures(explore, exploreState);
    });
    if (removed) notifyEphemeralMeasureChange("deleted", removed.displayName);
  },

  setPivotRowLimitForExpandedRow(
    name: string,
    expandIndex: string,
    limit: number,
  ) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        nestedRowLimits: {
          ...exploreState.pivot.nestedRowLimits,
          [expandIndex]: limit,
        },
        activeCell: null,
      };
    });
  },

  setPivotOutermostRowLimit(name: string, limit: number) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.pivot = {
        ...exploreState.pivot,
        outermostRowLimit: limit,
        activeCell: null,
      };
    });
  },

  setDynamicYAxisScale(name: string, value: boolean) {
    updateMetricsExplorerByName(name, (exploreState) => {
      exploreState.dynamicYAxisScale = value;
    });
  },
};

export const metricsExplorerStore: Readable<MetricsExplorerStoreType> &
  typeof metricsViewReducers = {
  subscribe,
  ...metricsViewReducers,
};

export function useExploreState(name: string): Readable<ExploreState> {
  return derived(metricsExplorerStore, ($store) => {
    return $store.entities[name];
  });
}

export function useStableExploreState(exploreNameStore: Readable<string>) {
  return derived(
    [metricsExplorerStore, exploreNameStore],
    ([$store, $exploreName]) => {
      return $store.entities[$exploreName];
    },
  );
}

export function sortTypeForContextColumnType(
  contextColumn: LeaderboardContextColumn,
): SortType {
  const sortType = {
    [LeaderboardContextColumn.DELTA_PERCENT]: SortType.DELTA_PERCENT,
    [LeaderboardContextColumn.DELTA_ABSOLUTE]: SortType.DELTA_ABSOLUTE,
    [LeaderboardContextColumn.PERCENT]: SortType.PERCENT,
    [LeaderboardContextColumn.HIDDEN]: SortType.VALUE,
  }[contextColumn];

  // Note: the above map needs to be EXHAUSTIVE over
  // LeaderboardContextColumn variants. If we ever add a new
  // context column type, we need to add it to the map above.
  // Otherwise, we will throw an error here.
  if (!sortType) {
    throw new Error(`Invalid context column type: ${contextColumn}`);
  }
  return sortType;
}

function setSelectedScrubRange(
  exploreState: ExploreState,
  scrubRange: ScrubRange | undefined,
) {
  if (scrubRange === undefined) {
    exploreState.lastDefinedScrubRange = undefined;
  } else if (!scrubRange.isScrubbing && scrubRange?.start && scrubRange?.end) {
    exploreState.lastDefinedScrubRange = scrubRange;
  }

  exploreState.selectedScrubRange = scrubRange;
}

function setFromTimeManager(
  exploreState: ExploreState,
  timeFilterManager: TimeFilterManager,
) {
  exploreState.selectedTimezone = timeFilterManager.timeZone;
  exploreState.selectedTimeDimension = timeFilterManager.timeDimension;
  if (!timeFilterManager.timeRange) return;

  exploreState.selectedTimeRange = {
    name: timeFilterManager.timeRange,
    start: timeFilterManager.interval?.start?.toJSDate() ?? new Date(),
    end: timeFilterManager.interval?.end?.toJSDate() ?? new Date(),
    interval: timeFilterManager.timeGrain,
  } as any;
  // Without an explicit grain the manager derives it from the time range,
  // so explore has to keep it out of the url as well.
  exploreState.adaptiveTimeGrain = !timeFilterManager.urlTimeGrain;
  exploreState.showTimeComparison = timeFilterManager.showComparison;
  exploreState.selectedComparisonTimeRange = {
    name: timeFilterManager.comparisonTimeRange,
    start:
      timeFilterManager.comparisonInterval?.start?.toJSDate() ?? new Date(),
    end: timeFilterManager.comparisonInterval?.end?.toJSDate() ?? new Date(),
  };

  if (timeFilterManager.scrubInterval) {
    exploreState.selectedScrubRange = {
      start: timeFilterManager.scrubInterval.start.toJSDate(),
      end: timeFilterManager.scrubInterval.end.toJSDate(),
      isScrubbing: timeFilterManager.scrubInterval.isScrubbing,
    };
  } else {
    exploreState.selectedScrubRange = undefined;
  }
  if (timeFilterManager.lastDefinedScrubInterval) {
    exploreState.lastDefinedScrubRange = {
      start: timeFilterManager.lastDefinedScrubInterval.start.toJSDate(),
      end: timeFilterManager.lastDefinedScrubInterval.end.toJSDate(),
      isScrubbing: false,
    };
  } else {
    exploreState.lastDefinedScrubRange = undefined;
  }
}

function getPinIndexForDimension(
  exploreState: ExploreState,
  dimensionName: string,
) {
  const dimensionEntryIndex = getWhereFilterExpressionIndex({
    dashboard: exploreState,
  })(dimensionName);
  if (dimensionEntryIndex === undefined || dimensionEntryIndex === -1)
    return -1;

  const dimExpr = exploreState.whereFilter.cond?.exprs?.[dimensionEntryIndex];
  if (!dimExpr?.cond?.exprs?.length) return -1;

  // 1st entry in the expression is the identifier. hence the -2 here.
  return dimExpr.cond.exprs.length - 2;
}

/**
 * `tdd.pinIndex` is an index into the comparison dimension's selected values,
 * so removing or reordering those values leaves the pin on the wrong row.
 * Everything up to and including the pin stays pinned,
 * and the pin is dropped once none of those values are selected anymore.
 */
export function getUpdatedPinIndex(
  pinIndex: number,
  dimensionName: string | undefined,
  oldWhereFilter: V1Expression | undefined,
  newWhereFilter: V1Expression | undefined,
) {
  if (pinIndex === -1 || !dimensionName) return pinIndex;

  const oldValues = getSelectedValuesInFilter(oldWhereFilter, dimensionName);
  const newValues = getSelectedValuesInFilter(newWhereFilter, dimensionName);
  // A contains filter gets its values from a search query rather than the expression,
  // so there is nothing to remap against. Leave the pin as is.
  if (!oldValues || !newValues) return pinIndex;

  const pinnedValues = new Set(oldValues.slice(0, pinIndex + 1));
  return newValues.findLastIndex((v) => pinnedValues.has(v));
}

export const dimensionSearchText = writable("");
