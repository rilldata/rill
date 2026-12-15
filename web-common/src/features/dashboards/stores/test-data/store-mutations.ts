import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import type { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import {
  MeasureFilterOperation,
  MeasureFilterType,
} from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-options";
import { PivotChipType } from "@rilldata/web-common/features/dashboards/pivot/types";
import { handleDimensionMeasureColumnHeaderClick } from "@rilldata/web-common/features/dashboards/state-managers/actions/dimension-table.ts";
import {
  setPrimaryDimension,
  toggleDimensionVisibility,
} from "@rilldata/web-common/features/dashboards/state-managers/actions/dimensions";
import { toggleMeasureVisibility } from "@rilldata/web-common/features/dashboards/state-managers/actions/measures";
import {
  setSortDescending,
  toggleSort,
} from "@rilldata/web-common/features/dashboards/state-managers/actions/sorting";
import type { DashboardMutables } from "@rilldata/web-common/features/dashboards/state-managers/actions/types";
import {
  metricsExplorerStore,
  updateMetricsExplorerByName,
} from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_COUNTRY_DIMENSION,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_INIT,
  AD_BIDS_PUBLISHER_DIMENSION,
  AD_BIDS_TIMESTAMP_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import {
  RandomDomains,
  RandomPublishers,
} from "@rilldata/web-common/features/dashboards/stores/test-data/random";
import { TDDChart } from "@rilldata/web-common/features/dashboards/time-dimension-details/types";
import {
  type DashboardTimeControls,
  type TimeRange,
  TimeRangePreset,
} from "@rilldata/web-common/lib/time/types";
import { asyncWait } from "@rilldata/web-common/lib/waitUtils.ts";
import { DashboardState_LeaderboardSortType } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import {
  type V1ExploreSpec,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import {
  setLeaderboardMeasureNames,
  setLeaderboardSortByMeasureName,
  toggleLeaderboardShowContextForAllMeasures,
} from "../../state-managers/actions/leaderboard";

/**
 * Mutables handed to a test mutation.
 *
 * `filterManager` is only set when the test passes one to {@link applyMutationsToDashboard},
 * so only reach for it from a filter mutation.
 * `timeFilterManager` is only set by tests that render the dashboard, whose url follows the manager rather than the store.
 * The time mutations those tests use go through it when it is set.
 */
export type TestDashboardMutables = DashboardMutables & {
  filterManager: ExpressionFilterManager;
  timeFilterManager: TimeFilterManager | undefined;
};
export type TestDashboardMutation = (mut: TestDashboardMutables) => void;
export const AD_BIDS_APPLY_PUB_DIMENSION_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (manager) =>
    manager.toggleValue("Google", false),
  );
};
export const AD_BIDS_REMOVE_PUB_DIMENSION_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (manager) =>
    manager.clear(),
  );
};
export const AD_BIDS_APPLY_DOM_DIMENSION_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.dimensionFilterAction(AD_BIDS_DOMAIN_DIMENSION, (manager) =>
    manager.toggleValue("google.com", false),
  );
};
export const AD_BIDS_LARGE_FILTER = createAndExpression([
  createInExpression(AD_BIDS_PUBLISHER_DIMENSION, RandomPublishers),
  createInExpression(AD_BIDS_DOMAIN_DIMENSION, RandomDomains),
]);
export const AD_BIDS_APPLY_LARGE_FILTERS: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.setExprForMetricsView(
    filterManager.metricsViewsProvider.metricsViewNames[0],
    AD_BIDS_LARGE_FILTER,
  );
};
export const AD_BIDS_APPLY_PUBLISHER_INLIST_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.dimensionFilterAction(AD_BIDS_PUBLISHER_DIMENSION, (manager) =>
    manager.setInList(["Facebook", "Google"], false),
  );
};
export const AD_BIDS_APPLY_DOMAIN_CONTAINS_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  // setContainsText wraps the text in `%`, so the extra pair here keeps the `%%oo%%` of the
  // equivalent dashboard action.
  filterManager.dimensionFilterAction(AD_BIDS_DOMAIN_DIMENSION, (manager) =>
    manager.setContainsText("%oo%", false),
  );
};

export const AD_BIDS_APPLY_IMP_MEASURE_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.measureFilterAction(AD_BIDS_IMPRESSIONS_MEASURE, (manager) =>
    manager.setMeasureFilter(AD_BIDS_PUBLISHER_DIMENSION, {
      measure: AD_BIDS_IMPRESSIONS_MEASURE,
      type: MeasureFilterType.Value,
      operation: MeasureFilterOperation.GreaterThan,
      value1: "10",
      value2: "",
    }),
  );
};
export const AD_BIDS_APPLY_IMP_COUNTRY_BETWEEN_MEASURE_FILTER: TestDashboardMutation =
  ({ filterManager }) => {
    filterManager.measureFilterAction(AD_BIDS_BID_PRICE_MEASURE, (manager) =>
      manager.setMeasureFilter(AD_BIDS_COUNTRY_DIMENSION, {
        measure: AD_BIDS_BID_PRICE_MEASURE,
        type: MeasureFilterType.Value,
        operation: MeasureFilterOperation.Between,
        value1: "10",
        value2: "20",
      }),
    );
  };
export const AD_BIDS_APPLY_IMP_COUNTRY_NOT_BETWEEN_MEASURE_FILTER: TestDashboardMutation =
  ({ filterManager }) => {
    filterManager.measureFilterAction(AD_BIDS_BID_PRICE_MEASURE, (manager) =>
      manager.setMeasureFilter(AD_BIDS_COUNTRY_DIMENSION, {
        measure: AD_BIDS_BID_PRICE_MEASURE,
        type: MeasureFilterType.Value,
        operation: MeasureFilterOperation.NotBetween,
        value1: "10",
        value2: "20",
      }),
    );
  };
export const AD_BIDS_REMOVE_IMP_MEASURE_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.measureFilterAction(AD_BIDS_IMPRESSIONS_MEASURE, (manager) =>
    manager.clear(),
  );
};
export const AD_BIDS_APPLY_BP_MEASURE_FILTER: TestDashboardMutation = ({
  filterManager,
}) => {
  filterManager.measureFilterAction(AD_BIDS_BID_PRICE_MEASURE, (manager) =>
    manager.setMeasureFilter(AD_BIDS_DOMAIN_DIMENSION, {
      measure: AD_BIDS_BID_PRICE_MEASURE,
      type: MeasureFilterType.Value,
      operation: MeasureFilterOperation.GreaterThan,
      value1: "10",
      value2: "",
    }),
  );
};

export const AD_BIDS_SET_P7D_TIME_RANGE_FILTER: TestDashboardMutation = ({
  timeFilterManager,
}) => {
  if (timeFilterManager) {
    timeFilterManager.onSelectRange(TimeRangePreset.LAST_7_DAYS);
    return;
  }
  metricsExplorerStore.selectTimeRange(
    AD_BIDS_EXPLORE_NAME,
    { name: TimeRangePreset.LAST_7_DAYS } as TimeRange,
    V1TimeGrain.TIME_GRAIN_DAY,
    undefined,
    AD_BIDS_METRICS_INIT,
  );
};
export const AD_BIDS_SET_P4W_TIME_RANGE_FILTER: TestDashboardMutation = ({
  timeFilterManager,
}) => {
  if (timeFilterManager) {
    timeFilterManager.onSelectRange(TimeRangePreset.LAST_4_WEEKS);
    return;
  }
  metricsExplorerStore.selectTimeRange(
    AD_BIDS_EXPLORE_NAME,
    { name: TimeRangePreset.LAST_4_WEEKS } as TimeRange,
    V1TimeGrain.TIME_GRAIN_WEEK,
    undefined,
    AD_BIDS_METRICS_INIT,
  );
};
export const AD_BIDS_SET_ALL_TIME_RANGE_FILTER: TestDashboardMutation = () =>
  metricsExplorerStore.selectTimeRange(
    AD_BIDS_EXPLORE_NAME,
    { name: TimeRangePreset.ALL_TIME } as TimeRange,
    V1TimeGrain.TIME_GRAIN_DAY,
    undefined,
    AD_BIDS_METRICS_INIT,
  );
export const AD_BIDS_SET_KATHMANDU_TIMEZONE: TestDashboardMutation = () =>
  metricsExplorerStore.setTimeZone(AD_BIDS_EXPLORE_NAME, "Asia/Kathmandu");
export const AD_BIDS_SET_LA_TIMEZONE: TestDashboardMutation = () =>
  metricsExplorerStore.setTimeZone(AD_BIDS_EXPLORE_NAME, "America/Los_Angeles");
export const AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER: TestDashboardMutation =
  ({ timeFilterManager }) => {
    if (timeFilterManager) {
      timeFilterManager.onSelectComparisonRange("rill-PP");
      return;
    }
    metricsExplorerStore.displayTimeComparison(AD_BIDS_EXPLORE_NAME, true);
    metricsExplorerStore.setSelectedComparisonRange(
      AD_BIDS_EXPLORE_NAME,
      { name: "rill-PP" } as DashboardTimeControls,
      AD_BIDS_METRICS_INIT,
    );
  };
export const AD_BIDS_SET_PREVIOUS_WEEK_COMPARE_TIME_RANGE_FILTER: TestDashboardMutation =
  () => {
    metricsExplorerStore.displayTimeComparison(AD_BIDS_EXPLORE_NAME, true);
    metricsExplorerStore.setSelectedComparisonRange(
      AD_BIDS_EXPLORE_NAME,
      { name: "rill-PW" } as DashboardTimeControls,
      AD_BIDS_METRICS_INIT,
    );
  };
export const AD_BIDS_SET_PREVIOUS_WEEK_RILL_TIME_COMPARE_TIME_RANGE_FILTER: TestDashboardMutation =
  () => {
    metricsExplorerStore.displayTimeComparison(AD_BIDS_EXPLORE_NAME, true);
    metricsExplorerStore.setSelectedComparisonRange(
      AD_BIDS_EXPLORE_NAME,
      { name: "-14D to -7D" } as DashboardTimeControls,
      AD_BIDS_METRICS_INIT,
    );
  };
export const AD_BIDS_DISABLE_COMPARE_TIME_RANGE_FILTER: TestDashboardMutation =
  () => metricsExplorerStore.displayTimeComparison(AD_BIDS_EXPLORE_NAME, false);

export const AD_BIDS_SET_MINUTE_TIME_GRAIN: TestDashboardMutation = () =>
  metricsExplorerStore.setTimeGrain(
    AD_BIDS_EXPLORE_NAME,
    V1TimeGrain.TIME_GRAIN_MINUTE,
  );

export const AD_BIDS_SET_PUBLISHER_COMPARE_DIMENSION: TestDashboardMutation =
  () =>
    metricsExplorerStore.setComparisonDimension(
      AD_BIDS_EXPLORE_NAME,
      AD_BIDS_PUBLISHER_DIMENSION,
    );
export const AD_BIDS_SET_DOMAIN_COMPARE_DIMENSION: TestDashboardMutation = () =>
  metricsExplorerStore.setComparisonDimension(
    AD_BIDS_EXPLORE_NAME,
    AD_BIDS_DOMAIN_DIMENSION,
  );

export const AD_BIDS_TOGGLE_IMPRESSIONS_MEASURE_VISIBILITY: (
  exploreSpec: V1ExploreSpec,
) => TestDashboardMutation = (exploreSpec: V1ExploreSpec) => (mut) => {
  toggleMeasureVisibility(
    mut,
    exploreSpec.measures!,
    AD_BIDS_IMPRESSIONS_MEASURE,
  );
};
export const AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY: (
  exploreSpec: V1ExploreSpec,
) => TestDashboardMutation = (exploreSpec: V1ExploreSpec) => (mut) => {
  toggleMeasureVisibility(
    mut,
    exploreSpec.measures!,
    AD_BIDS_BID_PRICE_MEASURE,
  );
};
export const AD_BIDS_TOGGLE_BID_PUBLISHER_DIMENSION_VISIBILITY: (
  exploreSpec: V1ExploreSpec,
) => TestDashboardMutation = (exploreSpec: V1ExploreSpec) => (mut) => {
  toggleDimensionVisibility(
    mut,
    exploreSpec.dimensions!,
    AD_BIDS_PUBLISHER_DIMENSION,
  );
};
export const AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY: (
  exploreSpec: V1ExploreSpec,
) => TestDashboardMutation = (exploreSpec: V1ExploreSpec) => (mut) => {
  toggleDimensionVisibility(
    mut,
    exploreSpec.dimensions!,
    AD_BIDS_DOMAIN_DIMENSION,
  );
};

export const AD_BIDS_SORT_DESC_BY_IMPRESSIONS: TestDashboardMutation = (
  mut,
) => {
  setLeaderboardSortByMeasureName(mut, AD_BIDS_IMPRESSIONS_MEASURE);
  setSortDescending(mut);
};
export const AD_BIDS_SORT_ASC_BY_IMPRESSIONS: TestDashboardMutation = (mut) => {
  setLeaderboardSortByMeasureName(mut, AD_BIDS_IMPRESSIONS_MEASURE);
  setSortDescending(mut);
  toggleSort(mut, mut.dashboard.dashboardSortType);
};
export const AD_BIDS_SORT_BY_PERCENT_CHANGE_IMPRESSIONS: TestDashboardMutation =
  (mut) => {
    handleDimensionMeasureColumnHeaderClick(
      mut,
      AD_BIDS_IMPRESSIONS_MEASURE + "_delta_perc",
    );
  };
export const AD_BIDS_SORT_ASC_BY_BID_PRICE: TestDashboardMutation = (mut) => {
  setLeaderboardSortByMeasureName(mut, AD_BIDS_BID_PRICE_MEASURE);
  setSortDescending(mut);
  toggleSort(mut, mut.dashboard.dashboardSortType);
};
export const AD_BIDS_SORT_DESC_BY_BID_PRICE: TestDashboardMutation = (mut) => {
  setLeaderboardSortByMeasureName(mut, AD_BIDS_BID_PRICE_MEASURE);
  setSortDescending(mut);
};

export const AD_BIDS_MEASURE_NAMES_BID_PRICE_AND_IMPRESSIONS: TestDashboardMutation =
  (mut) => {
    setLeaderboardMeasureNames(mut, [
      AD_BIDS_BID_PRICE_MEASURE,
      AD_BIDS_IMPRESSIONS_MEASURE,
    ]);
  };

export const AD_BIDS_TOGGLE_LEADERBOARD_SHOW_CONTEXT_FOR_ALL_MEASURES: TestDashboardMutation =
  (mut) => {
    toggleLeaderboardShowContextForAllMeasures(mut);
  };

export const AD_BIDS_SORT_BY_VALUE: TestDashboardMutation = (mut) => {
  toggleSort(mut, DashboardState_LeaderboardSortType.VALUE);
};
export const AD_BIDS_SORT_BY_PERCENT_VALUE: TestDashboardMutation = (mut) => {
  toggleSort(mut, DashboardState_LeaderboardSortType.PERCENT);
};
export const AD_BIDS_SORT_BY_DELTA_ABS_VALUE: TestDashboardMutation = (mut) => {
  toggleSort(mut, DashboardState_LeaderboardSortType.DELTA_ABSOLUTE);
};

export const AD_BIDS_OPEN_PUB_DIMENSION_TABLE: TestDashboardMutation = (mut) =>
  setPrimaryDimension(mut, AD_BIDS_PUBLISHER_DIMENSION);
export const AD_BIDS_OPEN_DOM_DIMENSION_TABLE: TestDashboardMutation = (mut) =>
  setPrimaryDimension(mut, AD_BIDS_DOMAIN_DIMENSION);
export const AD_BIDS_CLOSE_DIMENSION_TABLE: TestDashboardMutation = (mut) =>
  setPrimaryDimension(mut, "");

export const AD_BIDS_OPEN_IMP_TDD: TestDashboardMutation = () =>
  metricsExplorerStore.setExpandedMeasureName(
    AD_BIDS_EXPLORE_NAME,
    AD_BIDS_IMPRESSIONS_MEASURE,
  );
export const AD_BIDS_SWITCH_TO_STACKED_BAR_IN_TDD: TestDashboardMutation = () =>
  metricsExplorerStore.setTDDChartType(
    AD_BIDS_EXPLORE_NAME,
    TDDChart.STACKED_BAR,
  );

export const AD_BIDS_OPEN_BP_TDD: TestDashboardMutation = () =>
  metricsExplorerStore.setExpandedMeasureName(
    AD_BIDS_EXPLORE_NAME,
    AD_BIDS_BID_PRICE_MEASURE,
  );
export const AD_BIDS_CLOSE_TDD: TestDashboardMutation = () =>
  metricsExplorerStore.setExpandedMeasureName(AD_BIDS_EXPLORE_NAME, "");

export const AD_BIDS_DOUBLED_ADHOC_MEASURE: EphemeralMeasureDef = {
  name: "doubled",
  displayName: "Doubled",
  expression: "impressions*2",
};
export const AD_BIDS_ADD_DOUBLED_ADHOC_MEASURE: TestDashboardMutation = () =>
  metricsExplorerStore.addEphemeralMeasure(
    AD_BIDS_EXPLORE_NAME,
    AD_BIDS_DOUBLED_ADHOC_MEASURE,
  );

export const AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS: TestDashboardMutation = () =>
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: AD_BIDS_PUBLISHER_DIMENSION,
        title: AD_BIDS_PUBLISHER_DIMENSION,
        type: PivotChipType.Dimension,
      },
      {
        id: V1TimeGrain.TIME_GRAIN_HOUR,
        title: "hour",
        type: PivotChipType.Time,
      },
    ],
    [
      {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      },
      {
        id: V1TimeGrain.TIME_GRAIN_DAY,
        title: "day",
        type: PivotChipType.Time,
      },

      {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
  );
export const AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT: TestDashboardMutation = () =>
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      },
      {
        id: V1TimeGrain.TIME_GRAIN_DAY,
        title: "day",
        type: PivotChipType.Time,
      },
    ],
    [
      {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
  );
export const AD_BIDS_TOGGLE_PIVOT: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotMode(AD_BIDS_EXPLORE_NAME, false);
export const AD_BIDS_SORT_PIVOT_BY_DOMAIN_DESC: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
    { id: AD_BIDS_DOMAIN_DIMENSION, desc: true },
  ]);
export const AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
    {
      id: `${AD_BIDS_TIMESTAMP_DIMENSION}_rill_${V1TimeGrain.TIME_GRAIN_DAY}`,
      desc: false,
    },
  ]);
export const AD_BIDS_SORT_PIVOT_BY_IMPRESSIONS_DESC: TestDashboardMutation =
  () =>
    metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
      { id: AD_BIDS_IMPRESSIONS_MEASURE, desc: true },
    ]);
// Matches actual TanStack Table sort id format: {timeDimension}_rill_{grain}
export const AD_BIDS_SORT_PIVOT_BY_RILL_TIME_DAY_DESC: TestDashboardMutation =
  () =>
    metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
      {
        id: `${AD_BIDS_TIMESTAMP_DIMENSION}_rill_${V1TimeGrain.TIME_GRAIN_DAY}`,
        desc: true,
      },
    ]);
// Minimized accessor format used for column-specific measure sorts
export const AD_BIDS_SORT_PIVOT_BY_ACCESSOR_DESC: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotSort(AD_BIDS_EXPLORE_NAME, [
    { id: "c0v2m0", desc: true },
  ]);

export const AD_BIDS_SET_PIVOT_ROW_LIMIT_10: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotRowLimit(AD_BIDS_EXPLORE_NAME, 10);

export const AD_BIDS_SET_PIVOT_ROW_LIMIT_50: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotRowLimit(AD_BIDS_EXPLORE_NAME, 50);

export const AD_BIDS_SET_PIVOT_ROW_LIMIT_UNLIMITED: TestDashboardMutation =
  () => metricsExplorerStore.setPivotRowLimit(AD_BIDS_EXPLORE_NAME, undefined);

export const AD_BIDS_HIDE_PIVOT_TOTALS: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotTotals(AD_BIDS_EXPLORE_NAME, false, false);

export const AD_BIDS_PIVOT_TOTALS_ROW_AT_BOTTOM: TestDashboardMutation = () =>
  metricsExplorerStore.setPivotTotalsRowPosition(
    AD_BIDS_EXPLORE_NAME,
    "bottom",
  );

export const AD_BIDS_PIVOT_TIME_COLUMNS_NEWEST_FIRST: TestDashboardMutation =
  () =>
    metricsExplorerStore.setPivotTimeColumnOrder(AD_BIDS_EXPLORE_NAME, "desc");

// Flattens a pivot with the day as its row, as the toolbar does, which gives
// the columns domain, day, impressions
export const AD_BIDS_FLAT_PIVOT_TABLE: TestDashboardMutation = () => {
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: V1TimeGrain.TIME_GRAIN_DAY,
        title: "day",
        type: PivotChipType.Time,
      },
    ],
    [
      {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      },
      {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
  );
  metricsExplorerStore.setPivotFlat(AD_BIDS_EXPLORE_NAME, true);
};

// Measures in the rows put the measures on rows: one row per measure, with the
// row dimensions nested below them.
export const AD_BIDS_OPEN_MEASURES_ON_ROWS_PIVOT: TestDashboardMutation = () =>
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      },
      {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
      {
        id: AD_BIDS_BID_PRICE_MEASURE,
        title: AD_BIDS_BID_PRICE_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
    [
      {
        id: V1TimeGrain.TIME_GRAIN_DAY,
        title: "day",
        type: PivotChipType.Time,
      },
    ],
  );
export const AD_BIDS_SET_PIVOT_MEASURES_ON_COLUMNS: TestDashboardMutation =
  () =>
    metricsExplorerStore.setPivotMeasuresOnRows(AD_BIDS_EXPLORE_NAME, false);

export const AD_BIDS_OPEN_PUB_IMP_PIVOT: TestDashboardMutation = () =>
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: V1TimeGrain.TIME_GRAIN_HOUR,
        title: "hour",
        type: PivotChipType.Time,
      },
      {
        id: AD_BIDS_PUBLISHER_DIMENSION,
        title: AD_BIDS_PUBLISHER_DIMENSION,
        type: PivotChipType.Dimension,
      },
    ],
    [
      {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
  );
export const AD_BIDS_OPEN_DOM_BP_PIVOT: TestDashboardMutation = () =>
  metricsExplorerStore.createPivot(
    AD_BIDS_EXPLORE_NAME,
    [
      {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      },
    ],
    [
      {
        id: AD_BIDS_BID_PRICE_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      },
    ],
  );

// Pivot actions are still using the old method. So they are not easily reusable.
export const AD_BIDS_SET_TIME_PIVOT_FILTER = (field: string) => {
  return (({ dashboard }) =>
    (dashboard.pivot.sorting = [
      { desc: true, id: field },
    ])) as TestDashboardMutation;
};

// Time dimension mutations
export const AD_BIDS_SET_TIME_DIMENSION_OFFSET: TestDashboardMutation = (
  mut,
) => {
  mut.dashboard.selectedTimeDimension = "offset_timestamp";
};
export const AD_BIDS_SET_TIME_DIMENSION_PRIMARY: TestDashboardMutation = (
  mut,
) => {
  mut.dashboard.selectedTimeDimension = undefined;
};

export const AD_BIDS_SET_HIGHLIGHTED_TIME_RANGE: TestDashboardMutation = () =>
  metricsExplorerStore.setSelectedScrubRange(AD_BIDS_EXPLORE_NAME, {
    start: new Date("2022-03-02T00:00:00.000Z"),
    end: new Date("2022-03-03T00:00:00.000Z"),
    isScrubbing: false,
  });

export async function applyMutationsToDashboard(
  name: string,
  mutations: TestDashboardMutation[],
  filterManager?: ExpressionFilterManager,
  timeFilterManager?: TimeFilterManager,
) {
  for (const mutation of mutations) {
    updateMetricsExplorerByName(name, (dashboard) => {
      const dashboardMutables = {
        dashboard,
        filterManager,
        timeFilterManager,
      } as TestDashboardMutables;
      mutation(dashboardMutables);
    });
    if (filterManager) {
      // Explore state does not own the filters anymore, so mirror them back into it the way
      // DashboardStateSync does for the app.
      updateMetricsExplorerByName(name, (dashboard) => {
        const mvName = filterManager.metricsViewsProvider.metricsViewNames[0];
        dashboard.whereFilter =
          filterManager.topLevelJoiner.expr[mvName] ?? createAndExpression([]);
        dashboard.dimensionThresholdFilters = [];
        dashboard.dimensionsWithInlistFilter = filterManager.inList;
        dashboard.dimensionFilterExcludeMode = new Map();
      });
    }
    // DashboardStateSync.gotoNewState that listens to changes to the dashboard store is an async function.
    // So go through the mutations individually and wait for 1ms for that to finish.
    // Without this the lock in gotoNewState will stop the very quick successive changes to dashboard.
    await asyncWait(1);
  }
}

export const AD_BIDS_SET_DYNAMIC_Y_AXIS_SCALE: TestDashboardMutation = () =>
  metricsExplorerStore.setDynamicYAxisScale(AD_BIDS_EXPLORE_NAME, true);

export const AD_BIDS_SET_CHART_TYPE_BAR: TestDashboardMutation = () =>
  metricsExplorerStore.setTDDChartType(
    AD_BIDS_EXPLORE_NAME,
    TDDChart.GROUPED_BAR,
  );
