import { getDimensionForTimeField } from "@rilldata/web-common/features/dashboards/aggregation-request/dimension-utils.ts";
import { sanitiseExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { useTimeControlStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { mapSelectedTimeRangeToV1TimeRange } from "@rilldata/web-common/features/dashboards/time-controls/time-range-mappers";
import { type TimeRangeString } from "@rilldata/web-common/lib/time/types";
import {
  type V1MetricsViewAggregationRequest,
  type V1MetricsViewAggregationSort,
  type V1Query,
  type V1TimeRange,
} from "@rilldata/web-common/runtime-client";
import { get } from "svelte/store";
import { requestExactNames } from "../exact-measures/exact-measures";
import { exploreExactSurface } from "../exact-measures/explore-surfaces";
import type { StateManagers } from "../state-managers/state-managers";
import { getPivotConfig } from "./pivot-data-config";
import { prepareMeasuresForRequest, splitPivotChips } from "./pivot-utils";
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
  const timeControlState = get(useTimeControlStore(ctx));
  const exploreState = get(ctx.dashboardStore);
  const configStore = get(getPivotConfig(ctx));
  const rows = get(ctx.selectors.pivot.rows);
  const columns = get(ctx.selectors.pivot.columns);

  if (!validSpecStore.data?.explore || !timeControlState.ready)
    return undefined;

  const enableComparison = configStore.enableComparison;
  const isFlat = configStore.isFlat;
  const comparisonTime = configStore.comparisonTime;
  const pivotState = configStore.pivot;

  const metricsViewSpec = validSpecStore.data?.metricsView ?? {};
  const exploreSpec = validSpecStore.data?.explore ?? {};

  let timeRange: V1TimeRange | undefined;
  if (isScheduled) {
    timeRange = mapSelectedTimeRangeToV1TimeRange(
      timeControlState.selectedTimeRange,
      exploreState.selectedTimezone,
      exploreSpec,
    );
  } else {
    timeRange = {
      start: timeControlState.timeStart,
      end: timeControlState.timeEnd,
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
    if (pivotState.sorting.length > 0) {
      sort = [
        {
          name: pivotState.sorting[0].id,
          desc: pivotState.sorting[0].desc,
        },
      ];
    } else {
      sort = [
        {
          desc: measures?.[0] ? true : false,
          name: measures?.[0]?.name || allDimensions?.[0]?.name,
        },
      ];
    }
  } else {
    // Sort by the dimensions in the pivot's rows
    sort = rowAggregationDimensions.map((d) => {
      return {
        name: d.alias ? d.alias : d.name,
        desc: pivotState.sorting.find((s) => s.id === d.name)?.desc ?? false,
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
  };
}
