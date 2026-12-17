import { getProtoFromDashboardState } from "@rilldata/web-common/features/dashboards/proto-state/toProto";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import {
  AD_BIDS_COUNTRY_DIMENSION,
  AD_BIDS_DIMENSION_TABLE_PRESET,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
  AD_BIDS_METRICS_VIEW,
  AD_BIDS_NAME,
  AD_BIDS_PIVOT_PRESET,
  AD_BIDS_PRESET,
  AD_BIDS_PUBLISHER_DIMENSION,
  AD_BIDS_TIME_RANGE_SUMMARY,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { getInitExploreStateForTest } from "@rilldata/web-common/features/dashboards/stores/test-data/helpers";
import {
  AD_BIDS_APPLY_DOMAIN_CONTAINS_FILTER,
  AD_BIDS_APPLY_IMP_COUNTRY_BETWEEN_MEASURE_FILTER,
  AD_BIDS_APPLY_IMP_COUNTRY_NOT_BETWEEN_MEASURE_FILTER,
  AD_BIDS_APPLY_LARGE_FILTERS,
  AD_BIDS_APPLY_PUBLISHER_INLIST_FILTER,
  AD_BIDS_CLOSE_DIMENSION_TABLE,
  AD_BIDS_CLOSE_TDD,
  AD_BIDS_DISABLE_COMPARE_TIME_RANGE_FILTER,
  AD_BIDS_FLAT_PIVOT_TABLE,
  AD_BIDS_HIDE_PIVOT_TOTALS,
  AD_BIDS_LARGE_FILTER,
  AD_BIDS_MEASURE_NAMES_BID_PRICE_AND_IMPRESSIONS,
  AD_BIDS_OPEN_DOM_DIMENSION_TABLE,
  AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
  AD_BIDS_OPEN_IMP_TDD,
  AD_BIDS_OPEN_MEASURES_ON_ROWS_PIVOT,
  AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
  AD_BIDS_OPEN_PUB_DIMENSION_TABLE,
  AD_BIDS_PIVOT_TIME_COLUMNS_NEWEST_FIRST,
  AD_BIDS_PIVOT_TOTALS_ROW_AT_BOTTOM,
  AD_BIDS_SET_ALL_TIME_RANGE_FILTER,
  AD_BIDS_SET_DOMAIN_COMPARE_DIMENSION,
  AD_BIDS_SET_KATHMANDU_TIMEZONE,
  AD_BIDS_SET_LA_TIMEZONE,
  AD_BIDS_SET_MINUTE_TIME_GRAIN,
  AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
  AD_BIDS_SET_P7D_TIME_RANGE_FILTER,
  AD_BIDS_SET_PIVOT_MEASURES_ON_COLUMNS,
  AD_BIDS_SET_PIVOT_ROW_LIMIT_10,
  AD_BIDS_SET_PIVOT_ROW_LIMIT_50,
  AD_BIDS_SET_PIVOT_ROW_LIMIT_UNLIMITED,
  AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER,
  AD_BIDS_SET_PREVIOUS_WEEK_COMPARE_TIME_RANGE_FILTER,
  AD_BIDS_SET_PREVIOUS_WEEK_RILL_TIME_COMPARE_TIME_RANGE_FILTER,
  AD_BIDS_SET_PUBLISHER_COMPARE_DIMENSION,
  AD_BIDS_SET_TIME_DIMENSION_OFFSET,
  AD_BIDS_SET_TIME_DIMENSION_PRIMARY,
  AD_BIDS_SET_HIGHLIGHTED_TIME_RANGE,
  AD_BIDS_SORT_ASC_BY_BID_PRICE,
  AD_BIDS_SORT_ASC_BY_IMPRESSIONS,
  AD_BIDS_SORT_BY_DELTA_ABS_VALUE,
  AD_BIDS_SORT_BY_PERCENT_VALUE,
  AD_BIDS_SORT_BY_VALUE,
  AD_BIDS_SORT_DESC_BY_BID_PRICE,
  AD_BIDS_SORT_DESC_BY_IMPRESSIONS,
  AD_BIDS_SORT_PIVOT_BY_ACCESSOR_DESC,
  AD_BIDS_SORT_PIVOT_BY_IMPRESSIONS_DESC,
  AD_BIDS_SORT_PIVOT_BY_RILL_TIME_DAY_DESC,
  AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
  AD_BIDS_SWITCH_TO_STACKED_BAR_IN_TDD,
  AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY,
  AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY,
  AD_BIDS_TOGGLE_BID_PUBLISHER_DIMENSION_VISIBILITY,
  AD_BIDS_TOGGLE_IMPRESSIONS_MEASURE_VISIBILITY,
  AD_BIDS_TOGGLE_LEADERBOARD_SHOW_CONTEXT_FOR_ALL_MEASURES,
  AD_BIDS_TOGGLE_PIVOT,
  AD_BIDS_SET_DYNAMIC_Y_AXIS_SCALE,
  AD_BIDS_SET_CHART_TYPE_BAR,
  applyMutationsToDashboard,
  type TestDashboardMutation,
} from "@rilldata/web-common/features/dashboards/stores/test-data/store-mutations";
import { TimeFilterParams } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte";
import { getTimeControlState } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import {
  convertPartialExploreStateToUrlParams,
  getCleanedUrlParamsForGoto,
} from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { getRillDefaultExploreUrlParams } from "@rilldata/web-common/features/dashboards/url-state/get-rill-default-explore-url-params";
import {
  applyURLToExploreState,
  getCleanMetricsExploreForAssertion,
  useTestFilterManager,
} from "@rilldata/web-common/features/dashboards/url-state/test/url-state-test-utils";
import {
  type DashboardTimeControls,
  TimeComparisonOption,
  TimeRangePreset,
} from "@rilldata/web-common/lib/time/types";
import {
  V1ExploreComparisonMode,
  type V1ExplorePreset,
  type V1ExploreSpec,
} from "@rilldata/web-common/runtime-client";
import { copySubsetParams } from "@rilldata/web-common/lib/url-utils";
import { get } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.stubEnv("TZ", "UTC");

// Filters live in the ExpressionFilterManager rather than in explore state, so the tests need the
// specs of the metrics view backing AD_BIDS_EXPLORE to build the filter chips.
const getFilterManager = useTestFilterManager({
  [AD_BIDS_NAME]: AD_BIDS_METRICS_VIEW,
});

/**
 * The filter params as the ExpressionFilterManager writes them.
 * The tests have no TimeFilterManager, so the time params are written from the state.
 */
function getFilterAndTimeParams(
  explore: V1ExploreSpec,
  exploreState: ExploreState,
) {
  const stateParams = convertPartialExploreStateToUrlParams(
    explore,
    AD_BIDS_METRICS_VIEW,
    exploreState,
    getTimeControlState(
      AD_BIDS_METRICS_VIEW,
      explore,
      AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
      exploreState,
    ),
  );
  const params = copySubsetParams(stateParams, TimeFilterParams);
  getFilterManager().applyFilterToParams(params);
  return params;
}

const TestCases: {
  title: string;
  mutations: TestDashboardMutation[];
  preset?: V1ExplorePreset;
  expectedSearch: string;
  // State restored from the legacy protobuf state that differs from the state it was made from.
  // The legacy state is converted to url params, so it is held to the same validation as a url.
  extraExploreState?: Partial<ExploreState>;
  // Mainly tests that close certain views.
  // Closing view would retain some state of the old view in protobuf state
  legacyNotSupported?: boolean;
}[] = [
  {
    title: "Different filter variations",
    mutations: [
      AD_BIDS_APPLY_PUBLISHER_INLIST_FILTER,
      AD_BIDS_APPLY_DOMAIN_CONTAINS_FILTER,
      AD_BIDS_APPLY_IMP_COUNTRY_BETWEEN_MEASURE_FILTER,
    ],
    expectedSearch:
      "f=publisher+IN+LIST+%28%27Facebook%27%2C%27Google%27%29+AND+domain+LIKE+%27%25%25oo%25%25%27+AND+country+having+%28bid_price+GT+10+AND+bid_price+LT+20%29",
  },
  {
    title: "Not-between measure filter",
    mutations: [AD_BIDS_APPLY_IMP_COUNTRY_NOT_BETWEEN_MEASURE_FILTER],
    expectedSearch:
      "f=country+having+%28bid_price+LTE+10+OR+bid_price+GTE+20%29",
  },

  {
    title: "Time range without preset",
    mutations: [
      AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
      AD_BIDS_SET_KATHMANDU_TIMEZONE,
    ],
    expectedSearch: "tr=P4W&tz=Asia%2FKathmandu",
  },
  {
    title: "Time range with preset and state matching preset",
    mutations: [
      AD_BIDS_SET_P7D_TIME_RANGE_FILTER,
      AD_BIDS_SET_KATHMANDU_TIMEZONE,
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PW&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
    extraExploreState: {
      selectedComparisonTimeRange: {
        name: "rill-PP",
      } as DashboardTimeControls,
    },
  },
  {
    title: "Time range with preset and state not matching preset",
    mutations: [AD_BIDS_SET_P4W_TIME_RANGE_FILTER, AD_BIDS_SET_LA_TIMEZONE],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P4W&tz=America%2FLos_Angeles&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
    extraExploreState: {
      selectedComparisonTimeRange: {
        name: "rill-PP",
      } as DashboardTimeControls,
    },
  },
  {
    title: "Time range with preset and ALL_TIME selected",
    mutations: [AD_BIDS_SET_ALL_TIME_RANGE_FILTER],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=inf&tz=Asia%2FKathmandu&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },
  {
    title: "Time range with preset and rill time comparison",
    mutations: [AD_BIDS_SET_PREVIOUS_WEEK_RILL_TIME_COMPARE_TIME_RANGE_FILTER],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=-14D+to+-7D&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },

  {
    title: "Time range comparison without preset",
    mutations: [
      AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
      AD_BIDS_SET_PREVIOUS_WEEK_COMPARE_TIME_RANGE_FILTER,
    ],
    expectedSearch: "tr=P4W&compare_tr=rill-PW",
  },
  {
    title: "Time range comparison with preset and state matching preset",
    mutations: [
      AD_BIDS_SET_P7D_TIME_RANGE_FILTER,
      AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER,
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },
  {
    title: "Time range comparison with preset and state not matching preset",
    mutations: [
      AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
      AD_BIDS_SET_PREVIOUS_WEEK_COMPARE_TIME_RANGE_FILTER,
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P4W&tz=Asia%2FKathmandu&compare_tr=rill-PW&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },
  {
    title: "Time range comparison enable and disable",
    mutations: [
      AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
      AD_BIDS_SET_PREVIOUS_WEEK_COMPARE_TIME_RANGE_FILTER,
      AD_BIDS_DISABLE_COMPARE_TIME_RANGE_FILTER,
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P4W&tz=Asia%2FKathmandu&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
    legacyNotSupported: true,
  },
  {
    title: "Time range comparison with non-standard time range in preset",
    mutations: [AD_BIDS_DISABLE_COMPARE_TIME_RANGE_FILTER],
    preset: {
      timeRange: "P9D",
      comparisonMode: V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_TIME,
    },
    expectedSearch: "tr=P9D",
    legacyNotSupported: true,
  },

  {
    title: "Only time grain different than default",
    mutations: [AD_BIDS_SET_MINUTE_TIME_GRAIN],
    expectedSearch: "grain=minute",
  },

  {
    title: "Dimension comparison without preset",
    mutations: [AD_BIDS_SET_PUBLISHER_COMPARE_DIMENSION],
    expectedSearch: "compare_dim=publisher",
  },
  {
    title: "Dimension comparison with preset and matching preset",
    mutations: [AD_BIDS_SET_PUBLISHER_COMPARE_DIMENSION],
    preset: {
      comparisonDimension: AD_BIDS_PUBLISHER_DIMENSION,
      comparisonMode: V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_DIMENSION,
    },
    expectedSearch: "compare_dim=publisher",
  },
  {
    title: "Dimension comparison with preset and not matching preset",
    mutations: [AD_BIDS_SET_DOMAIN_COMPARE_DIMENSION],
    preset: {
      comparisonDimension: AD_BIDS_PUBLISHER_DIMENSION,
      comparisonMode: V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_DIMENSION,
    },
    expectedSearch: "compare_dim=domain",
  },

  {
    title:
      "Measures/dimensions visibility with no preset and partially visible measures/dimensions in state",
    mutations: [
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
    ],
    expectedSearch:
      "measures=impressions%2Cpublisher_count&dims=publisher%2Ccountry",
    // A list of dimensions in the url does not take time dimensions.
    extraExploreState: {
      visibleDimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_COUNTRY_DIMENSION,
      ],
    },
  },
  {
    title:
      "Measures/dimensions visibility with no preset and all measures/dimensions visible in state",
    mutations: [
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
      // re-toggle to show
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
    ],
    expectedSearch:
      "measures=impressions%2Cpublisher_count%2Cbid_price&dims=publisher%2Ccountry%2Cdomain",
    // A list of dimensions in the url does not take time dimensions.
    extraExploreState: {
      visibleDimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_COUNTRY_DIMENSION,
        AD_BIDS_DOMAIN_DIMENSION,
      ],
    },
  },
  {
    title:
      "Measures/dimensions visibility with preset and partially visible measures/dimensions in state matching preset",
    mutations: [
      // initially hidden due to preset, show them now.
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
      // hide them back.
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },
  {
    title:
      "Measures/dimensions visibility with preset and all measures/dimensions visible in state not matching preset",
    mutations: [
      // initially hidden due to preset, show them now.
      AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions%2Cbid_price&dims=publisher%2Cdomain&sort_type=percent&sort_dir=ASC",
  },
  {
    title: "Show and hide measures/dimensions",
    mutations: [
      AD_BIDS_TOGGLE_IMPRESSIONS_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_IMPRESSIONS_MEASURE_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_PUBLISHER_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
      AD_BIDS_TOGGLE_BID_PUBLISHER_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE),
    ],
    expectedSearch:
      "measures=bid_price%2Cpublisher_count%2Cimpressions&dims=domain%2Ccountry%2Cpublisher&sort_by=bid_price",
    extraExploreState: {
      // The legacy state keeps the leaderboard measure from before the toggle, which the sort is corrected to.
      leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
      // A list of dimensions in the url does not take time dimensions.
      visibleDimensions: [
        AD_BIDS_DOMAIN_DIMENSION,
        AD_BIDS_COUNTRY_DIMENSION,
        AD_BIDS_PUBLISHER_DIMENSION,
      ],
    },
  },

  {
    title:
      "Leaderboard configs with no preset and leaderboard sort measure in state different than default",
    mutations: [AD_BIDS_SORT_BY_DELTA_ABS_VALUE, AD_BIDS_SORT_ASC_BY_BID_PRICE],
    expectedSearch:
      "sort_by=bid_price&sort_type=delta_abs&sort_dir=ASC&leaderboard_measures=bid_price",
  },
  {
    title:
      "Leaderboard configs with no preset and leaderboard sort measure in state same as default",
    mutations: [AD_BIDS_SORT_BY_VALUE, AD_BIDS_SORT_DESC_BY_IMPRESSIONS],
    expectedSearch: "",
  },
  {
    title:
      "Leaderboard configs with preset and leaderboard sort measure in state same as preset",
    mutations: [AD_BIDS_SORT_BY_PERCENT_VALUE, AD_BIDS_SORT_ASC_BY_IMPRESSIONS],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC",
  },
  {
    title:
      "Leaderboard configs with preset and leaderboard sort measure in state different than preset",
    mutations: [
      AD_BIDS_SORT_BY_DELTA_ABS_VALUE,
      AD_BIDS_SORT_DESC_BY_BID_PRICE,
    ],
    preset: AD_BIDS_PRESET,
    expectedSearch:
      "tr=P7D&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_by=bid_price&sort_type=delta_abs&leaderboard_measures=bid_price",
    // The sort measure is hidden, which the url parser drops.
    extraExploreState: {
      leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
      leaderboardMeasureNames: [AD_BIDS_IMPRESSIONS_MEASURE],
    },
  },
  {
    title: "Leaderboard configs with multiple measures",
    mutations: [AD_BIDS_MEASURE_NAMES_BID_PRICE_AND_IMPRESSIONS],
    expectedSearch: "leaderboard_measures=bid_price%2Cimpressions",
  },
  {
    title: "Leaderboard show context toggle persists",
    mutations: [AD_BIDS_TOGGLE_LEADERBOARD_SHOW_CONTEXT_FOR_ALL_MEASURES],
    expectedSearch: "lb_ctx=true",
  },

  {
    title: "Dimension table with no preset and dimension table active in state",
    mutations: [AD_BIDS_OPEN_PUB_DIMENSION_TABLE],
    expectedSearch: "expand_dim=publisher",
  },
  {
    title: "Dimension table with no preset and open and close dimension table",
    mutations: [
      AD_BIDS_OPEN_PUB_DIMENSION_TABLE,
      AD_BIDS_CLOSE_DIMENSION_TABLE,
    ],
    expectedSearch: "",
  },
  {
    title:
      "Dimension table with preset and with dimension table in state same as preset",
    mutations: [AD_BIDS_OPEN_DOM_DIMENSION_TABLE],
    preset: AD_BIDS_DIMENSION_TABLE_PRESET,
    expectedSearch: "expand_dim=domain",
  },
  {
    title:
      "Dimension table with preset and with dimension table in state different than preset",
    mutations: [AD_BIDS_OPEN_PUB_DIMENSION_TABLE],
    preset: AD_BIDS_DIMENSION_TABLE_PRESET,
    expectedSearch: "expand_dim=publisher",
  },
  {
    title:
      "Dimension table with preset and with no dimension table in state different than preset",
    mutations: [AD_BIDS_CLOSE_DIMENSION_TABLE],
    preset: AD_BIDS_DIMENSION_TABLE_PRESET,
    expectedSearch: "",
    legacyNotSupported: true,
  },

  {
    title:
      "Time dimensional details with no preset and has time dimensional details in state",
    mutations: [AD_BIDS_OPEN_IMP_TDD, AD_BIDS_SWITCH_TO_STACKED_BAR_IN_TDD],
    expectedSearch: "view=tdd&measure=impressions&chart_type=stacked_bar",
  },
  {
    title: "Time dimensional details with no preset, open and close TDD",
    mutations: [AD_BIDS_OPEN_IMP_TDD, AD_BIDS_CLOSE_TDD],
    expectedSearch: "",
  },
  {
    title: "Pivot with no preset and has pivot in state",
    mutations: [
      AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
      AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
    ],
    expectedSearch:
      "view=pivot&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=time.day&sort_dir=ASC&table_mode=nest",
  },
  {
    title: "Pivot with no preset, open and close pivot",
    mutations: [
      AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
      AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
      AD_BIDS_TOGGLE_PIVOT,
    ],
    expectedSearch: "",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with measures on rows",
    mutations: [AD_BIDS_OPEN_MEASURES_ON_ROWS_PIVOT],
    expectedSearch:
      "view=pivot&rows=domain%2Cimpressions%2Cbid_price&cols=time.day&sort_by=&table_mode=nest",
  },
  {
    title: "Pivot with measures moved back to the columns",
    mutations: [
      AD_BIDS_OPEN_MEASURES_ON_ROWS_PIVOT,
      AD_BIDS_SET_PIVOT_MEASURES_ON_COLUMNS,
    ],
    expectedSearch:
      "view=pivot&rows=domain&cols=time.day%2Cimpressions%2Cbid_price&sort_by=&table_mode=nest",
  },
  {
    title: "Pivot with no preset, toggle pivot to flat mode",
    mutations: [AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT, AD_BIDS_FLAT_PIVOT_TABLE],
    expectedSearch:
      "view=pivot&cols=domain%2Ctime.day%2Cimpressions&sort_by=&table_mode=flat",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with preset and has pivot in state same as preset",
    mutations: [
      AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
      AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
    ],
    preset: AD_BIDS_PIVOT_PRESET,
    expectedSearch:
      "view=pivot&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=time.day&sort_dir=ASC&table_mode=nest",
  },
  {
    title: "Pivot with preset and pivot in state different as preset",
    mutations: [
      AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
      AD_BIDS_SORT_PIVOT_BY_IMPRESSIONS_DESC,
    ],
    preset: AD_BIDS_PIVOT_PRESET,
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=impressions&sort_dir=DESC&table_mode=nest",
  },
  {
    title: "Pivot with preset and no pivot in state different as preset",
    mutations: [AD_BIDS_TOGGLE_PIVOT],
    preset: AD_BIDS_PIVOT_PRESET,
    expectedSearch: "",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with row limit set to 10",
    mutations: [
      AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
      AD_BIDS_SET_PIVOT_ROW_LIMIT_10,
    ],
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=&table_mode=nest&row_limit=10",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with row limit set to unlimited (All)",
    mutations: [
      AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
      AD_BIDS_SET_PIVOT_ROW_LIMIT_10,
      AD_BIDS_SET_PIVOT_ROW_LIMIT_UNLIMITED,
    ],
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=&table_mode=nest",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with totals hidden",
    mutations: [AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT, AD_BIDS_HIDE_PIVOT_TOTALS],
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=&table_mode=nest&show_totals_column=false&show_totals_row=false",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with totals row at the bottom",
    mutations: [
      AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
      AD_BIDS_PIVOT_TOTALS_ROW_AT_BOTTOM,
    ],
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=&table_mode=nest&totals_row_position=bottom",
    legacyNotSupported: true,
  },
  {
    title: "Pivot with time columns newest first",
    mutations: [
      AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
      AD_BIDS_PIVOT_TIME_COLUMNS_NEWEST_FIRST,
    ],
    expectedSearch:
      "view=pivot&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=&table_mode=nest&time_column_order=desc",
  },
  {
    title: "Pivot with valid row limit in preset",
    mutations: [
      AD_BIDS_OPEN_DOMAIN_BID_PRICE_PIVOT,
      AD_BIDS_SET_PIVOT_ROW_LIMIT_50,
    ],
    preset: {
      ...AD_BIDS_PIVOT_PRESET,
      pivotRowLimit: 50,
    },
    expectedSearch:
      "view=pivot&rows=domain%2Ctime.day&cols=impressions&sort_by=&table_mode=nest&row_limit=50",
    legacyNotSupported: true,
  },

  // Time dimension selection tests
  {
    title: "Time dimension selection - set offset time dimension",
    mutations: [AD_BIDS_SET_TIME_DIMENSION_OFFSET],
    expectedSearch: "td=offset_timestamp",
    legacyNotSupported: true,
  },
  {
    title: "Time dimension selection - set and then reset to primary",
    mutations: [
      AD_BIDS_SET_TIME_DIMENSION_OFFSET,
      AD_BIDS_SET_TIME_DIMENSION_PRIMARY,
    ],
    expectedSearch: "",
    legacyNotSupported: true,
  },

  {
    title: "Highlighted time range",
    mutations: [AD_BIDS_SET_HIGHLIGHTED_TIME_RANGE],
    expectedSearch:
      "highlighted_tr=2022-03-02T00%3A00%3A00.000Z%2C2022-03-03T00%3A00%3A00.000Z",
    legacyNotSupported: true,
  },

  // Chart settings tests
  {
    title: "Dynamic Y-axis scale enabled",
    mutations: [AD_BIDS_SET_DYNAMIC_Y_AXIS_SCALE],
    expectedSearch: "dyn_y=true",
    legacyNotSupported: true,
  },
  {
    title: "Chart type set to bar",
    mutations: [AD_BIDS_SET_CHART_TYPE_BAR],
    expectedSearch: "chart_type=bar",
    legacyNotSupported: true,
  },
  {
    title: "Both chart settings enabled",
    mutations: [AD_BIDS_SET_DYNAMIC_Y_AXIS_SCALE, AD_BIDS_SET_CHART_TYPE_BAR],
    expectedSearch: "dyn_y=true&chart_type=bar",
    legacyNotSupported: true,
  },
];

describe("Human readable URL state variations", () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
  });

  describe("Should update url state and restore default state on empty params", () => {
    for (const { title, mutations, preset, expectedSearch } of TestCases) {
      it(title, async () => {
        const explore: V1ExploreSpec = {
          ...AD_BIDS_EXPLORE,
          ...(preset ? { defaultPreset: preset } : {}),
          timeZones: ["UTC", "Asia/Kathmandu"],
        };
        metricsExplorerStore.init(
          AD_BIDS_EXPLORE_NAME,
          getInitExploreStateForTest(
            AD_BIDS_METRICS_VIEW,
            explore,
            AD_BIDS_TIME_RANGE_SUMMARY,
          ),
        );
        const initState = getCleanMetricsExploreForAssertion();
        const defaultExploreUrlSearch = getRillDefaultExploreUrlParams(
          AD_BIDS_METRICS_VIEW,
          explore,
          AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
        );

        await applyMutationsToDashboard(
          AD_BIDS_EXPLORE_NAME,
          mutations,
          getFilterManager(),
        );

        // load url params with updated metrics state
        const updateUrlParams = getCleanedUrlParamsForGoto(
          explore,
          AD_BIDS_METRICS_VIEW,
          get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
          getTimeControlState(
            AD_BIDS_METRICS_VIEW,
            explore,
            AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
            get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
          ),
          defaultExploreUrlSearch,
        );
        expect(updateUrlParams.toString()).to.eq(expectedSearch);

        // The filter params from the filter manager are cleaned the same way.
        const exploreState =
          get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME];
        const updateUrlParamsFromManager = getCleanedUrlParamsForGoto(
          explore,
          AD_BIDS_METRICS_VIEW,
          exploreState,
          undefined,
          defaultExploreUrlSearch,
          undefined,
          getFilterAndTimeParams(explore, exploreState),
        );
        expect(updateUrlParamsFromManager.toString()).to.eq(expectedSearch);

        // load empty url into metrics
        const defaultUrl = new URL("http://localhost");
        const errors = applyURLToExploreState(
          defaultUrl,
          AD_BIDS_METRICS_VIEW,
          explore,
          getFilterManager(),
        );
        expect(errors.length).toEqual(0);
        const currentState = getCleanMetricsExploreForAssertion();
        // current state should match the initial state
        expect(currentState).toEqual(initState);
      });
    }
  });

  describe("Should set correct state for legacy protobuf state and restore default state on empty params", () => {
    for (const {
      title,
      mutations,
      preset,
      extraExploreState,
      legacyNotSupported,
    } of TestCases) {
      if (legacyNotSupported) continue;
      it(title, async () => {
        const explore: V1ExploreSpec = {
          ...AD_BIDS_EXPLORE,
          ...(preset ? { defaultPreset: preset } : {}),
        };
        metricsExplorerStore.init(
          AD_BIDS_EXPLORE_NAME,
          getInitExploreStateForTest(
            AD_BIDS_METRICS_VIEW,
            explore,
            AD_BIDS_TIME_RANGE_SUMMARY,
          ),
        );
        const initState = getCleanMetricsExploreForAssertion();
        await applyMutationsToDashboard(
          AD_BIDS_EXPLORE_NAME,
          mutations,
          getFilterManager(),
        );
        const curState = getCleanMetricsExploreForAssertion() as ExploreState;

        const url = new URL("http://localhost");
        // load url with legacy protobuf state
        url.searchParams.set(
          "state",
          getProtoFromDashboardState(curState, explore),
        );
        // get back the entity from url params
        applyURLToExploreState(
          url,
          AD_BIDS_METRICS_VIEW,
          explore,
          getFilterManager(),
        );
        const entityFromUrl = getCleanMetricsExploreForAssertion();
        const expectedEntity = {
          ...curState,
          ...(extraExploreState ?? {}),
        };
        // Adaptive grains are not part of the legacy state. They are re-derived from the range,
        // which for all-time only happens once the range is resolved.
        if (
          curState.adaptiveTimeGrain &&
          curState.selectedTimeRange?.name === TimeRangePreset.ALL_TIME
        ) {
          expectedEntity.selectedTimeRange = {
            ...curState.selectedTimeRange,
            interval: undefined,
          };
        }
        expect(entityFromUrl).toEqual(expectedEntity);

        // go back to default url
        applyURLToExploreState(
          new URL("http://localhost"),
          AD_BIDS_METRICS_VIEW,
          explore,
          getFilterManager(),
        );

        // assert that the entity we got back matches the original
        expect(getCleanMetricsExploreForAssertion()).toEqual(initState);
      });
    }
  });

  it("Pinned and required filters without a value are left out of the url", () => {
    metricsExplorerStore.init(
      AD_BIDS_EXPLORE_NAME,
      getInitExploreStateForTest(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY,
      ),
    );
    getFilterManager().yamlConfigProvider.update({
      pinnedFilters: [AD_BIDS_DOMAIN_DIMENSION],
      requiredFilters: [AD_BIDS_PUBLISHER_DIMENSION],
    });
    const exploreState =
      get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME];

    const urlParams = getCleanedUrlParamsForGoto(
      AD_BIDS_EXPLORE,
      AD_BIDS_METRICS_VIEW,
      exploreState,
      undefined,
      getRillDefaultExploreUrlParams(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
      ),
      undefined,
      getFilterAndTimeParams(AD_BIDS_EXPLORE, exploreState),
    );
    expect(urlParams.toString()).toEqual("");
  });

  it("Filters from the filter manager are used over the explore state", () => {
    metricsExplorerStore.init(
      AD_BIDS_EXPLORE_NAME,
      getInitExploreStateForTest(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY,
      ),
    );
    // Applied to the manager only, so `exploreState.whereFilter` stays empty.
    getFilterManager().dimensionFilterAction(
      AD_BIDS_PUBLISHER_DIMENSION,
      (manager) => manager.setInList(["Facebook", "Google"], false),
    );
    const exploreState =
      get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME];
    expect(exploreState.whereFilter.cond?.exprs ?? []).toHaveLength(0);

    const urlParams = getCleanedUrlParamsForGoto(
      AD_BIDS_EXPLORE,
      AD_BIDS_METRICS_VIEW,
      exploreState,
      undefined,
      getRillDefaultExploreUrlParams(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
      ),
      undefined,
      getFilterAndTimeParams(AD_BIDS_EXPLORE, exploreState),
    );
    expect(urlParams.toString()).toEqual(
      "f=publisher+IN+LIST+%28%27Facebook%27%2C%27Google%27%29",
    );
  });

  it("Large state gets compressed", async () => {
    metricsExplorerStore.init(
      AD_BIDS_EXPLORE_NAME,
      getInitExploreStateForTest(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY,
      ),
    );
    const defaultExploreUrlSearch = getRillDefaultExploreUrlParams(
      AD_BIDS_METRICS_VIEW,
      AD_BIDS_EXPLORE,
      AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
    );
    await applyMutationsToDashboard(
      AD_BIDS_EXPLORE_NAME,
      [
        AD_BIDS_APPLY_LARGE_FILTERS,
        AD_BIDS_SET_P4W_TIME_RANGE_FILTER,
        AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER,
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
      ],
      getFilterManager(),
    );

    // load url params with updated metrics state
    const url = new URL("http://localhost");
    url.search = getCleanedUrlParamsForGoto(
      AD_BIDS_EXPLORE,
      AD_BIDS_METRICS_VIEW,
      get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
      getTimeControlState(
        AD_BIDS_METRICS_VIEW,
        AD_BIDS_EXPLORE,
        AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
        get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
      ),
      defaultExploreUrlSearch,
      url,
    ).toString();

    // reset the explore state
    applyURLToExploreState(
      new URL("http://localhost"),
      AD_BIDS_METRICS_VIEW,
      AD_BIDS_EXPLORE,
      getFilterManager(),
    );
    // reapply the compressed url
    applyURLToExploreState(
      url,
      AD_BIDS_METRICS_VIEW,
      AD_BIDS_EXPLORE,
      getFilterManager(),
    );

    const currentState = getCleanMetricsExploreForAssertion();
    expect(currentState.selectedTimeRange?.name).toEqual(
      TimeRangePreset.LAST_4_WEEKS,
    );
    expect(currentState.selectedComparisonTimeRange?.name).toEqual(
      TimeComparisonOption.CONTIGUOUS,
    );
    expect(currentState.whereFilter).toEqual(AD_BIDS_LARGE_FILTER);
  });

  describe("Pivot sort state roundtrip", () => {
    function setupAndRoundtrip() {
      const explore: V1ExploreSpec = {
        ...AD_BIDS_EXPLORE_INIT,
        timeZones: ["UTC", "Asia/Kathmandu"],
      };
      metricsExplorerStore.init(
        AD_BIDS_EXPLORE_NAME,
        getInitExploreStateForTest(
          AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
          explore,
          AD_BIDS_TIME_RANGE_SUMMARY,
        ),
      );
      const defaultExploreUrlSearch = getRillDefaultExploreUrlParams(
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
        explore,
        AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
      );
      return { explore, defaultExploreUrlSearch };
    }

    it("should preserve time dimension sort (rill format) after URL roundtrip", async () => {
      const { explore, defaultExploreUrlSearch } = setupAndRoundtrip();

      await applyMutationsToDashboard(AD_BIDS_EXPLORE_NAME, [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_SORT_PIVOT_BY_RILL_TIME_DAY_DESC,
      ]);

      const stateBeforeRoundtrip = getCleanMetricsExploreForAssertion();
      expect(stateBeforeRoundtrip.pivot?.sorting).toEqual([
        { id: "timestamp_rill_TIME_GRAIN_DAY", desc: true },
      ]);

      // Serialize state to URL params
      const urlParams = getCleanedUrlParamsForGoto(
        explore,
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
        get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
        getTimeControlState(
          AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
          explore,
          AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
          get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
        ),
        defaultExploreUrlSearch,
      );

      // Deserialize URL back to state (simulates page refresh)
      const url = new URL("http://localhost");
      url.search = urlParams.toString();
      applyURLToExploreState(
        url,
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
        explore,
        getFilterManager(),
      );

      const stateAfterRoundtrip = getCleanMetricsExploreForAssertion();
      expect(stateAfterRoundtrip.pivot?.sorting).toEqual(
        stateBeforeRoundtrip.pivot?.sorting,
      );
    });

    it("should preserve minimized accessor sort after URL roundtrip", async () => {
      const { explore, defaultExploreUrlSearch } = setupAndRoundtrip();

      await applyMutationsToDashboard(AD_BIDS_EXPLORE_NAME, [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_SORT_PIVOT_BY_ACCESSOR_DESC,
      ]);

      const stateBeforeRoundtrip = getCleanMetricsExploreForAssertion();
      expect(stateBeforeRoundtrip.pivot?.sorting).toEqual([
        { id: "c0v2m0", desc: true },
      ]);

      // Serialize state to URL params
      const urlParams = getCleanedUrlParamsForGoto(
        explore,
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
        get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
        getTimeControlState(
          AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
          explore,
          AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary,
          get(metricsExplorerStore).entities[AD_BIDS_EXPLORE_NAME],
        ),
        defaultExploreUrlSearch,
      );

      // Deserialize URL back to state (simulates page refresh)
      const url = new URL("http://localhost");
      url.search = urlParams.toString();
      applyURLToExploreState(
        url,
        AD_BIDS_METRICS_3_MEASURES_DIMENSIONS_WITH_TIME,
        explore,
        getFilterManager(),
      );

      const stateAfterRoundtrip = getCleanMetricsExploreForAssertion();
      expect(stateAfterRoundtrip.pivot?.sorting).toEqual(
        stateBeforeRoundtrip.pivot?.sorting,
      );
    });
  });
});
