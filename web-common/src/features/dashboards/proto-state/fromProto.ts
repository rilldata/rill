import { protoBase64, type Timestamp } from "@bufbuild/protobuf";
import { LeaderboardContextColumn } from "@rilldata/web-common/features/dashboards/leaderboard-context-column";
import {
  type PivotChipData,
  PivotChipType,
  type PivotFormatRule,
  type PivotMeasureFormatting,
  type PivotState,
  type PivotTableMode,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { pivotHasSortField } from "@rilldata/web-common/features/dashboards/pivot/pivot-sorting";
import {
  FromProtoOperationMap,
  FromProtoPivotTableModeMap,
  FromProtoPivotTimeColumnOrderMap,
  FromProtoPivotTotalsRowPositionMap,
  FromProtoTimeGrainMap,
} from "@rilldata/web-common/features/dashboards/proto-state/enum-maps";
import { dedupePivotChips } from "@rilldata/web-common/features/dashboards/pivot/pivot-chip-utils";
import { withTimeOrder } from "@rilldata/web-common/features/dashboards/pivot/time-pill-utils";
import { convertFilterToExpression } from "@rilldata/web-common/features/dashboards/proto-state/filter-converter";
import {
  createAndExpression,
  createSubQueryExpression,
  filterIdentifiers,
  getAllIdentifiers,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { validateAndCleanExploreState } from "@rilldata/web-common/features/dashboards/stores/validate-and-clean-explore-state";
import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import { getMapFromArray } from "@rilldata/web-common/lib/arrayUtils";
import {
  BOOLEANS,
  INTEGERS,
  isFloat,
} from "@rilldata/web-common/lib/duckdb-data-types";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import type {
  DashboardTimeControls,
  ScrubRange,
} from "@rilldata/web-common/lib/time/types";
import {
  TimeComparisonOption,
  TimeRangePreset,
} from "@rilldata/web-common/lib/time/types";
import type { Expression } from "@rilldata/web-common/proto/gen/rill/runtime/v1/expression_pb";
import type { TimeGrain } from "@rilldata/web-common/proto/gen/rill/runtime/v1/time_grain_pb";
import {
  DashboardState,
  DashboardState_ActivePage,
  DashboardState_LeaderboardContextColumn,
  DashboardState_PivotTableMode,
  DashboardState_PivotTotalsRowPosition,
  DashboardTimeRange,
  PivotElement,
} from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import type {
  MetricsViewSpecDimension,
  V1ExploreSpec,
  V1Expression,
  V1MetricsViewSpec,
} from "@rilldata/web-common/runtime-client";

// TODO: make a follow up PR to use the one from the proto directly
const LeaderboardContextColumnReverseMap: Record<
  DashboardState_LeaderboardContextColumn,
  LeaderboardContextColumn
> = {
  [DashboardState_LeaderboardContextColumn.UNSPECIFIED]:
    LeaderboardContextColumn.HIDDEN,
  [DashboardState_LeaderboardContextColumn.PERCENT]:
    LeaderboardContextColumn.PERCENT,
  [DashboardState_LeaderboardContextColumn.DELTA_PERCENT]:
    LeaderboardContextColumn.DELTA_PERCENT,
  [DashboardState_LeaderboardContextColumn.DELTA_ABSOLUTE]:
    LeaderboardContextColumn.DELTA_ABSOLUTE,
  [DashboardState_LeaderboardContextColumn.HIDDEN]:
    LeaderboardContextColumn.HIDDEN,
};

const TDDChartTypeReverseMap: Record<string, TDDChart> = {
  default: TDDChart.DEFAULT,
  line: TDDChart.LINE,
  stacked_bar: TDDChart.STACKED_BAR,
  grouped_bar: TDDChart.GROUPED_BAR,
  stacked_area: TDDChart.STACKED_AREA,
};

export function getDashboardStateFromUrl(
  urlState: string,
  metricsView: V1MetricsViewSpec,
  explore: V1ExploreSpec,
): Partial<ExploreState> {
  return getDashboardStateFromProto(
    base64ToProto(urlState),
    metricsView,
    explore,
  );
}

export function getDashboardStateFromProto(
  binary: Uint8Array,
  metricsView: V1MetricsViewSpec,
  explore: V1ExploreSpec,
): Partial<ExploreState> {
  const dashboard = DashboardState.fromBinary(binary);
  const entity: Partial<ExploreState> = {};

  if (dashboard.filters) {
    // backwards compatibility for our older filter format
    entity.whereFilter = convertFilterToExpression(dashboard.filters);
    // older values could be strings for non-string values,
    // so we correct them using metrics view schema
    entity.whereFilter =
      correctFilterValues(entity.whereFilter, metricsView.dimensions ?? []) ??
      createAndExpression([]);
  } else if (dashboard.where) {
    entity.whereFilter = fromExpressionProto(dashboard.where);
  }
  if (dashboard.dimensionsWithInlistFilter) {
    entity.dimensionsWithInlistFilter = dashboard.dimensionsWithInlistFilter;
  }
  // Explore state keeps measure filters collapsed into the where filter as subqueries.
  // Older protos stored them separately in `having`, so merge those back in.
  entity.dimensionThresholdFilters = [];
  if (dashboard.having.length) {
    entity.whereFilter ??= createAndExpression([]);
    const exprs = entity.whereFilter.cond?.exprs;
    dashboard.having.forEach((h) => {
      if (!h.filter) return;
      const expr = fromExpressionProto(h.filter);
      exprs?.push(
        createSubQueryExpression(h.name, getAllIdentifiers(expr), expr),
      );
    });
  }
  if (dashboard.compareTimeRange) {
    entity.selectedComparisonTimeRange = fromTimeRangeProto(
      dashboard.compareTimeRange,
    );
    // backwards compatibility
    entity.selectedComparisonTimeRange.name = correctComparisonTimeRange(
      entity.selectedComparisonTimeRange.name as string,
    ) as TimeComparisonOption;
  }
  if (dashboard.showTimeComparison !== undefined) {
    entity.showTimeComparison = Boolean(dashboard.showTimeComparison);
  }

  if (dashboard.timeRange) {
    entity.selectedTimeRange = fromTimeRangeProto(dashboard.timeRange);
    if (dashboard.timeGrain) {
      entity.selectedTimeRange.interval =
        FromProtoTimeGrainMap[dashboard.timeGrain];
      entity.adaptiveTimeGrain = false;
    } else {
      entity.adaptiveTimeGrain = true;
    }
  }

  if (dashboard.scrubRange) {
    entity.selectedScrubRange = fromTimeRangeProto(
      dashboard.scrubRange,
    ) as ScrubRange;
    entity.lastDefinedScrubRange = fromTimeRangeProto(
      dashboard.scrubRange,
    ) as ScrubRange;
  } else {
    entity.selectedScrubRange = undefined;
    entity.lastDefinedScrubRange = undefined;
  }

  if (dashboard.leaderboardMeasure) {
    entity.leaderboardSortByMeasureName = dashboard.leaderboardMeasure;
  }

  const isActivePageSet =
    dashboard.activePage !== undefined &&
    dashboard.activePage !== DashboardState_ActivePage.UNSPECIFIED;

  if (dashboard.comparisonDimension) {
    entity.selectedComparisonDimension = dashboard.comparisonDimension;
  } else if (isActivePageSet) {
    entity.selectedComparisonDimension = "";
  }
  if (dashboard.expandedMeasure) {
    entity.tdd = {
      pinIndex: dashboard.pinIndex ?? -1,
      chartType: chartTypeMap(dashboard.chartType),
      expandedMeasureName: dashboard.expandedMeasure,
    };
  } else if (isActivePageSet) {
    entity.tdd = {
      pinIndex: -1,
      chartType: chartTypeMap(dashboard.chartType),
      expandedMeasureName: "",
    };
  }

  if (dashboard.selectedTimezone !== undefined) {
    entity.selectedTimezone = dashboard.selectedTimezone;
  }

  if (dashboard.allMeasuresVisible) {
    entity.allMeasuresVisible = true;
    entity.visibleMeasures = [...(explore.measures ?? [])];
  } else if (dashboard.visibleMeasures?.length) {
    entity.allMeasuresVisible = false;
    entity.visibleMeasures = [...dashboard.visibleMeasures];
  }

  if (dashboard.allDimensionsVisible) {
    entity.allDimensionsVisible = true;
    entity.visibleDimensions = [...(explore.dimensions ?? [])];
  } else if (dashboard.visibleDimensions?.length) {
    entity.allDimensionsVisible = false;
    entity.visibleDimensions = [...dashboard.visibleDimensions];
  }

  if (dashboard.leaderboardContextColumn !== undefined) {
    entity.leaderboardContextColumn =
      LeaderboardContextColumnReverseMap[dashboard.leaderboardContextColumn];
  }

  if (dashboard.leaderboardSortDirection) {
    entity.sortDirection = dashboard.leaderboardSortDirection;
  }
  if (dashboard.leaderboardSortType) {
    entity.dashboardSortType = dashboard.leaderboardSortType;
  }
  if (dashboard.leaderboardShowContextForAllMeasures) {
    entity.leaderboardShowContextForAllMeasures =
      dashboard.leaderboardShowContextForAllMeasures;
  }
  if (dashboard.leaderboardMeasures?.length) {
    entity.leaderboardMeasureNames = dashboard.leaderboardMeasures;
  }

  if (dashboard.ephemeralMeasures?.length) {
    entity.ephemeralMeasures = dashboard.ephemeralMeasures.map((def) => ({
      name: def.name,
      displayName: def.displayName,
      expression: def.expression,
      ...(def.formatPreset ? { formatPreset: def.formatPreset } : {}),
    }));
  }

  if (dashboard.activePage === DashboardState_ActivePage.PIVOT) {
    entity.pivot = fromPivotProto(dashboard, metricsView);
  } else if (dashboard.activePage !== DashboardState_ActivePage.UNSPECIFIED) {
    entity.pivot = blankPivotState();
  }

  Object.assign(entity, fromActivePageProto(dashboard));

  // The proto can name measures and dimensions that the metrics view or explore no longer defines,
  // so drop them before they are queried.
  validateAndCleanExploreState(metricsView, explore, entity);

  return entity;
}

export function base64ToProto(message: string) {
  message = message.includes("%") ? decodeURIComponent(message) : message;
  return protoBase64.dec(message);
}

export function fromExpressionProto(
  expression: Expression,
): V1Expression | undefined {
  switch (expression.expression.case) {
    case "ident":
      return {
        ident: expression.expression.value,
      };

    case "val":
      return {
        val:
          expression.expression.value.kind.case === "nullValue"
            ? null
            : expression.expression.value.kind.value,
      };

    case "cond":
      return {
        cond: {
          op: FromProtoOperationMap[expression.expression.value.op],
          exprs: expression.expression.value.exprs
            .map((e) => fromExpressionProto(e))
            .filter((e): e is V1Expression => e !== undefined),
        },
      };

    case "subquery":
      return {
        subquery: {
          dimension: expression.expression.value.dimension,
          measures: expression.expression.value.measures,
          where:
            expression.expression.value.where &&
            fromExpressionProto(expression.expression.value.where),
          having:
            expression.expression.value.having &&
            fromExpressionProto(expression.expression.value.having),
        },
      };
  }
}

function correctFilterValues(
  filter: V1Expression,
  dimensions: MetricsViewSpecDimension[],
) {
  return filterIdentifiers(filter, (e, ident) => {
    const dim = dimensions?.find((d) => d.name === ident);
    // ignore if dimension is not present anymore
    if (!dim) return false;

    if (e.cond?.exprs) {
      e.cond.exprs =
        e.cond.exprs.map((e, i) => {
          if (i === 0) return e; // 1st expr is always the identifier
          return correctFilterValue(e, dim);
        }) ?? [];
    }
    return true;
  });
}

function correctFilterValue(
  valueExpr: V1Expression,
  dimension: MetricsViewSpecDimension,
): V1Expression {
  if (valueExpr.val === null) {
    return valueExpr;
  }
  if (typeof valueExpr.val === "string") {
    // older filters were storing everything as strings
    return {
      val: correctStringFilterValue(valueExpr.val, dimension),
    };
  }
  return valueExpr;
}

function correctStringFilterValue(
  val: string,
  dimension: MetricsViewSpecDimension,
) {
  const code = dimension?.dataType?.code;
  if (!code) return val;

  if (INTEGERS.has(code)) {
    return Number.parseInt(val);
  } else if (isFloat(code)) {
    return Number.parseFloat(val);
  } else if (BOOLEANS.has(code)) {
    return val === "true";
  } else {
    // TODO: other types
    return val;
  }
}

function fromTimeRangeProto(timeRange: DashboardTimeRange) {
  const selectedTimeRange: DashboardTimeControls = {
    name: timeRange.name,
  } as DashboardTimeControls;
  // backwards compatibility
  if (timeRange.name && timeRange.name in TimeRangePreset) {
    selectedTimeRange.name = TimeRangePreset[timeRange.name];
  }

  if (timeRange.timeStart) {
    selectedTimeRange.start = fromTimeProto(timeRange.timeStart);
  }
  if (timeRange.timeEnd) {
    selectedTimeRange.end = fromTimeProto(timeRange.timeEnd);
  }

  return selectedTimeRange;
}

function fromPivotProto(
  dashboard: DashboardState,
  metricsView: V1MetricsViewSpec,
): PivotState {
  const dimensionsMap = getMapFromArray(
    metricsView.dimensions ?? [],
    (d) => d.name,
  );
  const mapDimension: (name: string) => PivotChipData = (name: string) => {
    const dim = dimensionsMap.get(name);
    return {
      id: name,
      title: dim?.displayName || dim?.name || "Unknown",
      type: PivotChipType.Dimension,
    };
  };
  const mapTimeDimension: (grain: TimeGrain) => PivotChipData = (
    grain: TimeGrain,
  ) => ({
    id: FromProtoTimeGrainMap[grain],
    title: TIME_GRAIN[FromProtoTimeGrainMap[grain]].label,
    type: PivotChipType.Time,
  });
  const mapAllDimension: (dimension: PivotElement) => PivotChipData = (
    dimension: PivotElement,
  ) => {
    if (dimension?.element.case === "pivotTimeDimension") {
      const grain = dimension?.element.value;
      return {
        id: FromProtoTimeGrainMap[grain],
        title: TIME_GRAIN[FromProtoTimeGrainMap[grain]].label,
        type: PivotChipType.Time,
      };
    } else if (dimension?.element.case === "pivotMeasure") {
      // A measure in the rows, which puts the measures on rows
      return mapMeasure(dimension.element.value);
    } else {
      return mapDimension(dimension?.element.value as string);
    }
  };

  const ephemeralMeasuresMap = new Map(
    (dashboard.ephemeralMeasures ?? []).map((def) => [def.name, def]),
  );

  const measuresMap = getMapFromArray(
    metricsView.measures ?? [],
    (m) => m.name,
  );
  const mapMeasure: (name: string) => PivotChipData = (name: string) => {
    const mes = measuresMap.get(name);
    return {
      id: name,
      title:
        mes?.displayName ||
        mes?.name ||
        ephemeralMeasuresMap.get(name)?.displayName ||
        "Unknown",
      type: PivotChipType.Measure,
    };
  };

  let rowDimensions: PivotChipData[] = [];
  let colDimensions: PivotChipData[] = [];
  if (
    dashboard.pivotRowAllDimensions?.length ||
    dashboard.pivotColumnAllDimensions?.length
  ) {
    rowDimensions = dashboard.pivotRowAllDimensions.map(mapAllDimension);
    colDimensions = dashboard.pivotColumnAllDimensions.map((dimension) => {
      const chip = mapAllDimension(dimension);
      return chip.type === PivotChipType.Time && dimension.timeOrder
        ? withTimeOrder(
            chip,
            FromProtoPivotTimeColumnOrderMap[dimension.timeOrder],
          )
        : chip;
    });
  } else if (
    // backwards compatibility for old URLs
    dashboard.pivotRowDimensions?.length ||
    dashboard.pivotRowTimeDimensions?.length ||
    dashboard.pivotColumnDimensions?.length ||
    dashboard.pivotColumnTimeDimensions?.length
  ) {
    rowDimensions = [
      ...dashboard.pivotRowTimeDimensions.map(mapTimeDimension),
      ...dashboard.pivotRowDimensions.map(mapDimension),
    ];
    colDimensions = [
      ...dashboard.pivotColumnTimeDimensions.map(mapTimeDimension),
      ...dashboard.pivotColumnDimensions.map(mapDimension),
    ];
  }

  // Legacy: one order for every time pill in the columns, which overrides
  // the order on each pill.
  if (dashboard.pivotTimeColumnOrder) {
    const order =
      FromProtoPivotTimeColumnOrderMap[dashboard.pivotTimeColumnOrder];
    colDimensions = colDimensions.map((chip) =>
      chip.type === PivotChipType.Time ? withTimeOrder(chip, order) : chip,
    );
  }

  // Legacy state can hold a field twice; the pivot header keys chips by field.
  const rows = dedupePivotChips(rowDimensions);
  const columns = dedupePivotChips(
    [...colDimensions, ...dashboard.pivotColumnMeasures.map(mapMeasure)],
    rows.map((chip) => chip.id),
  );
  const tableMode =
    FromProtoPivotTableModeMap[
      dashboard.pivotTableMode || DashboardState_PivotTableMode.NEST
    ];

  return {
    rows,
    columns,
    // Expanded rows are runtime-only, not restored from saved dashboard state.
    expanded: {},
    // The sorted field may have left the pivot since the state was saved.
    sorting: (dashboard.pivotSort ?? []).filter((sort) =>
      pivotHasSortField(sort.id, { rows, columns, tableMode }),
    ),
    columnPage: dashboard.pivotColumnPage ?? 1,
    rowPage: 1,
    enableComparison: dashboard.pivotEnableComparison ?? true,
    activeCell: null,
    showTotalsColumn: dashboard.pivotShowTotalsColumn ?? true,
    showTotalsRow: dashboard.pivotShowTotalsRow ?? true,
    totalsRowPosition:
      FromProtoPivotTotalsRowPositionMap[
        dashboard.pivotTotalsRowPosition ||
          DashboardState_PivotTotalsRowPosition.TOP
      ],
    tableMode,
    rowLimit: dashboard.pivotRowLimit,
    measureFormatting: fromPivotConditionalFormattingProto(
      dashboard.pivotConditionalFormatting,
    ),
  };
}

export function fromPivotConditionalFormattingProto(
  formats: {
    measure: string;
    mode: string;
    scheme: string;
    rules: {
      operator: string;
      value: number;
      value2?: number;
      color: string;
    }[];
  }[],
): Record<string, PivotMeasureFormatting> | undefined {
  if (!formats?.length) return undefined;
  const measureFormatting: Record<string, PivotMeasureFormatting> = {};
  for (const f of formats) {
    if (f.mode === "heatmap" || f.mode === "data_bar") {
      measureFormatting[f.measure] = {
        mode: f.mode,
        scheme: f.scheme,
      };
    } else if (f.mode === "rules" && f.rules.length) {
      measureFormatting[f.measure] = {
        mode: "rules",
        rules: f.rules.map((r) => ({
          operator: r.operator as PivotFormatRule["operator"],
          value: r.value,
          value2: r.value2,
          color: r.color,
        })),
      };
    }
  }
  return Object.keys(measureFormatting).length ? measureFormatting : undefined;
}

function blankPivotState(): PivotState {
  return {
    rows: [],
    columns: [],
    expanded: {},
    sorting: [],
    columnPage: 1,
    rowPage: 1,
    enableComparison: true,
    activeCell: null,
    showTotalsColumn: true,
    showTotalsRow: true,
    totalsRowPosition: "top",
    tableMode: "nest" as PivotTableMode,
  };
}

export function correctComparisonTimeRange(name: string) {
  switch (name) {
    case "CONTIGUOUS":
      return TimeComparisonOption.CONTIGUOUS;
    case "P1D":
      return TimeComparisonOption.DAY;
    case "P1W":
      return TimeComparisonOption.WEEK;
    case "P1M":
      return TimeComparisonOption.MONTH;
    case "P3M":
      return TimeComparisonOption.QUARTER;
    case "P1Y":
      return TimeComparisonOption.YEAR;
  }
  return name;
}

function chartTypeMap(chartType: string | undefined): TDDChart {
  if (!chartType || !TDDChartTypeReverseMap[chartType]) {
    return TDDChart.DEFAULT;
  }
  return TDDChartTypeReverseMap[chartType];
}

function fromTimeProto(timestamp: Timestamp) {
  return new Date(Number(timestamp.seconds));
}

function fromActivePageProto(
  dashboard: DashboardState,
): Partial<Pick<ExploreState, "activePage" | "selectedDimensionName">> {
  switch (dashboard.activePage) {
    case DashboardState_ActivePage.UNSPECIFIED:
      // backwards compatibility
      if (dashboard.selectedDimension) {
        return {
          activePage: DashboardState_ActivePage.DIMENSION_TABLE,
          selectedDimensionName: dashboard.selectedDimension,
        };
      } else if (dashboard.expandedMeasure) {
        return {
          activePage: DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL,
          selectedDimensionName: "",
        };
      }
      // return empty so that nothing is overridden
      // this is used to store partial data in the proto, like filters only, which should not override selected values
      return {};

    case DashboardState_ActivePage.DEFAULT:
    case DashboardState_ActivePage.PIVOT:
    case DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL:
      return {
        activePage: dashboard.activePage,
        selectedDimensionName: "",
      };

    case DashboardState_ActivePage.DIMENSION_TABLE:
      return {
        activePage: dashboard.activePage,
        selectedDimensionName: dashboard.selectedDimension,
      };
  }
}
