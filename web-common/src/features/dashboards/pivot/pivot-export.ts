import {
  getDimensionForTimeField,
  getDimensionNameFromAggregationDimension,
} from "@rilldata/web-common/features/dashboards/aggregation-request/dimension-utils.ts";
import { sanitiseExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { convertTimeManagerRangeToV1TimeRange } from "@rilldata/web-common/features/dashboards/time-controls/time-range-mappers";
import { type TimeRangeString } from "@rilldata/web-common/lib/time/types";
import {
  type MetricsViewSpecMeasure,
  type V1MetricsViewAggregationConditionalFormat,
  type V1MetricsViewAggregationRequest,
  type V1MetricsViewAggregationSort,
  type V1Query,
  type V1TimeRange,
} from "@rilldata/web-common/runtime-client";
import { get } from "svelte/store";
import { requestExactNames } from "../exact-measures/exact-measures";
import { exploreExactSurface } from "../exact-measures/explore-surfaces";
import type { StateManagers } from "../state-managers/state-managers";
import { toExportConditionalFormats } from "./pivot-conditional-formatting";
import { PIVOT_ROW_HEADER_KEY } from "./pivot-constants";
import { getPivotConfig } from "./pivot-data-config";
import {
  pivotShowsData,
  prepareMeasuresForRequest,
  splitPivotChips,
} from "./pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  PivotChipType,
  type PivotChipData,
  type PivotState,
} from "./types";

export function getPivotExportQuery(ctx: StateManagers, isScheduled: boolean) {
  const metricsViewName = get(ctx.metricsViewName);
  const validSpecStore = get(ctx.validSpecStore);
  const timeFilterManager = ctx.timeFilterManager;
  const exploreState = get(ctx.dashboardStore);
  const configStore = get(getPivotConfig(ctx));
  const rows = get(ctx.selectors.pivot.rows);
  const columns = get(ctx.selectors.pivot.columns);
  // Read from the dashboard: the pivot config reports a nested table while the time range summary refetches.
  const isFlat = get(ctx.selectors.pivot.isFlat);

  if (!validSpecStore.data?.explore || !timeFilterManager.ready)
    return undefined;

  if (!canExportPivot(rows, columns, isFlat)) return undefined;

  const enableComparison = configStore.enableComparison;
  const comparisonTime = configStore.comparisonTime;
  const pivotState = configStore.pivot;

  const metricsViewSpec = validSpecStore.data?.metricsView ?? {};

  let timeRange: V1TimeRange | undefined;
  if (isScheduled) {
    timeRange = convertTimeManagerRangeToV1TimeRange(timeFilterManager);
  } else {
    timeRange = {
      start: timeFilterManager.timeStart,
      end: timeFilterManager.timeEnd,
    };
  }

  if (!timeRange) return undefined;

  // A one-shot export downloads what is on screen, so it carries the viewer's
  // exact selection. A scheduled report must not: exact values are only
  // fetched after an explicit click, never on a schedule.
  const exactMeasures = isScheduled
    ? undefined
    : [
        ...requestExactNames(
          getPivotMeasureChips(rows, columns).map((m) => m.id),
          get(ctx.selectors.exactMeasures.exactMeasureContext)(
            exploreExactSurface.pivot,
          ),
        ),
      ];

  const query: V1Query = {
    metricsViewAggregationRequest: getPivotAggregationRequest({
      instanceId: ctx.runtimeClient.instanceId,
      metricsViewName,
      timeDimension:
        exploreState.selectedTimeDimension ||
        metricsViewSpec.timeDimension ||
        "",
      exploreState,
      timeRange,
      rows,
      columns,
      enableComparison,
      comparisonTime,
      isFlat,
      pivotState,
      exactMeasures,
      conditionalFormats: getPivotExportConditionalFormats(
        pivotState,
        columns.measure,
        metricsViewSpec.measures ?? [],
      ),
    }),
  };

  return query;
}

/**
 * The measure chips of a pivot: the measures sit in the rows when measures are
 * on rows, in the columns otherwise.
 */
function getPivotMeasureChips(
  rows: PivotChipData[],
  columns: { measure: PivotChipData[] },
): PivotChipData[] {
  const rowMeasures = splitPivotChips(rows).measure;
  return rowMeasures.length ? rowMeasures : columns.measure;
}

// Whether the pivot's fields show data to export, under the same rule as the pivot's empty state.
// An export without such fields fails in the runtime and the browser lands on the raw error,
// and column dimensions without a measure export bare counts.
// A pivot whose filters match no rows stays exportable, so a scheduled report over a rolling range keeps working.
export function canExportPivot(
  rows: PivotChipData[],
  columns: { dimension: PivotChipData[]; measure: PivotChipData[] },
  isFlat: boolean,
): boolean {
  return pivotShowsData({
    rowDimensions: isFlat
      ? columns.dimension.length
      : splitPivotChips(rows).dimension.length,
    columnDimensions: isFlat ? 0 : columns.dimension.length,
    measures: getPivotMeasureChips(rows, columns).length,
  });
}

// The conditional formats of the pivot's measures, which Excel exports keep.
// They are resolved from the active theme when the export is made, so a
// scheduled report keeps the colors of the theme it was created with.
// They color a measure's columns, so a pivot with measures on rows, whose
// measures are rows of the export, passes none.
export function getPivotExportConditionalFormats(
  pivotState: PivotState,
  measureChips: PivotChipData[],
  measureSpecs: MetricsViewSpecMeasure[],
): V1MetricsViewAggregationConditionalFormat[] {
  return measureChips.flatMap(({ id }) => {
    const fmt = pivotState.measureFormatting?.[id];
    if (!fmt) return [];
    const lowerIsBetter =
      measureSpecs.find((m) => m.name === id)?.lowerIsBetter ?? false;
    return toExportConditionalFormats(fmt, lowerIsBetter).map((format) => ({
      measure: id,
      format,
    }));
  });
}

export function getPivotAggregationRequest({
  instanceId,
  metricsViewName,
  timeDimension,
  exploreState,
  timeRange,
  rows,
  columns,
  enableComparison,
  comparisonTime,
  isFlat,
  pivotState,
  exactMeasures,
  conditionalFormats,
}: {
  instanceId: string;
  metricsViewName: string;
  timeDimension: string;
  exploreState: ExploreState;
  timeRange: V1TimeRange;
  rows: PivotChipData[];
  columns: { dimension: PivotChipData[]; measure: PivotChipData[] };
  enableComparison: boolean;
  comparisonTime: TimeRangeString | undefined;
  isFlat: boolean;
  pivotState: PivotState;
  // Measures to request with `exact: true`; see `requestExactNames`.
  exactMeasures?: string[];
  // Colors for the measures' cells in Excel exports.
  conditionalFormats?: V1MetricsViewAggregationConditionalFormat[];
}): undefined | V1MetricsViewAggregationRequest {
  // The measures sit in the columns, or in the rows when measures are on rows.
  // With measures on rows the runtime transposes the export like the table:
  // one row per measure and row dimension values, one column per column value.
  const { dimension: rowDimensions, measure: rowMeasures } =
    splitPivotChips(rows);
  const measuresOnRows = !isFlat && rowMeasures.length > 0;
  const measures = getPivotMeasureChips(rows, columns).flatMap((m) => {
    const measureName = m.id;
    const group = [{ name: measureName }];

    if (enableComparison) {
      group.push(
        { name: `${measureName}${COMPARISON_DELTA}` },
        { name: `${measureName}${COMPARISON_PERCENT}` },
      );
    }

    return group;
  });

  const allDimensions = [...rowDimensions, ...columns.dimension].map((d) =>
    d.type === PivotChipType.Time
      ? getDimensionForTimeField(
          timeDimension,
          exploreState.selectedTimezone,
          d,
          !isFlat,
        )
      : {
          name: d.id,
        },
  );

  // `pivotOn` is an internal request key, not a display label: each entry must
  // match the alias the backend assigns to the corresponding dimension (built
  // from the same `d.title` in `allDimensions` above). It is never shown to the
  // user, so it must NOT be localized — doing so would diverge from the alias
  // and break the aggregation ("pivot field not found in dimensions").
  const pivotOn = isFlat
    ? undefined
    : columns.dimension.map((d) =>
        d.type === PivotChipType.Time ? `Time ${d.title}` : d.id,
      );

  const rowAggregationDimensions = rowDimensions.map((d) =>
    d.type === PivotChipType.Time
      ? getDimensionForTimeField(
          timeDimension,
          exploreState.selectedTimezone,
          d,
          true,
        )
      : {
          name: d.id,
        },
  );

  let sort: V1MetricsViewAggregationSort[] = [];

  if (isFlat) {
    // A flat table's sort id is a measure name or a dimension's request
    // alias or name. A sort on a field the request does not carry (its
    // chip was removed, or its comparison column is off) falls back to the
    // default sort, since the runtime rejects names it cannot resolve.
    const requestFields = new Set([
      ...measures.map((m) => m.name),
      ...allDimensions.map((d) => d.alias ?? d.name),
    ]);
    const sortConfig = pivotState.sorting[0];
    if (sortConfig && requestFields.has(sortConfig.id)) {
      sort = [
        {
          name: sortConfig.id,
          desc: sortConfig.desc,
        },
      ];
    } else {
      // Without a measure, sort by the first dimension's request alias:
      // a time column is selected as `<time>_rill_<grain>`, not by its name.
      sort = [
        {
          desc: measures?.[0] ? true : false,
          name:
            measures?.[0]?.name ||
            allDimensions?.[0]?.alias ||
            allDimensions?.[0]?.name,
        },
      ];
    }
  } else {
    // Sort by the dimensions in the pivot's rows. A time dimension's sort
    // names its column, `<time>_rill_<grain>`, as a header click stores it.
    // With measures on rows the merged row header's sort belongs to the first
    // row dimension, as in the table (see getSortForAccessor).
    sort = rowAggregationDimensions.map((d, i) => {
      const sortIds = [d.name, getDimensionNameFromAggregationDimension(d)];
      if (measuresOnRows && i === 0) sortIds.push(PIVOT_ROW_HEADER_KEY);
      return {
        name: d.alias ? d.alias : d.name,
        desc:
          pivotState.sorting.find((s) => sortIds.includes(s.id))?.desc ?? false,
      };
    });
  }

  return {
    instanceId,
    metricsView: metricsViewName,
    timeRange,
    comparisonTimeRange: comparisonTime,
    measures: prepareMeasuresForRequest(
      measures,
      exploreState.ephemeralMeasures,
      exactMeasures,
    ),
    dimensions: allDimensions,
    where: sanitiseExpression(exploreState.whereFilter, undefined),
    pivotOn,
    pivotMeasuresOnRows: measuresOnRows || undefined,
    sort,
    offset: "0",
    ...(conditionalFormats?.length && { conditionalFormats }),
  };
}
