import { DashboardFetchMocks } from "@rilldata/web-common/features/dashboards/dashboard-fetch-mocks";
import DashboardStateManagerTest from "@rilldata/web-common/features/dashboards/state-managers/loaders/test/DashboardStateManagerTest.svelte";
import {
  type HoistedPageForComponentTests,
  PageMockForComponentTests,
} from "@rilldata/web-common/features/dashboards/state-managers/loaders/test/PageMockForComponentTests.ts";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import {
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_TIME_RANGE_SUMMARY,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import {
  AD_BIDS_ADD_DOUBLED_ADHOC_MEASURE,
  AD_BIDS_APPLY_PUB_DIMENSION_FILTER,
  AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
  AD_BIDS_OPEN_PUB_DIMENSION_TABLE,
  AD_BIDS_PIVOT_TIME_COLUMNS_NEWEST_FIRST,
  AD_BIDS_PIVOT_TOTALS_ROW_AT_BOTTOM,
  AD_BIDS_SET_P7D_TIME_RANGE_FILTER,
  AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER,
  AD_BIDS_SORT_ASC_BY_IMPRESSIONS,
  AD_BIDS_SORT_BY_PERCENT_VALUE,
  AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
  AD_BIDS_SWITCH_TO_STACKED_BAR_IN_TDD,
  AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY,
  AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY,
  applyMutationsToDashboard,
  type TestDashboardMutation,
} from "@rilldata/web-common/features/dashboards/stores/test-data/store-mutations";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import { getCleanMetricsExploreForAssertion } from "@rilldata/web-common/features/dashboards/url-state/test/url-state-test-utils";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  RUNTIME_CONTEXT_KEY,
  RuntimeClient,
} from "@rilldata/web-common/runtime-client/v2";
import { render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoistedPage: HoistedPageForComponentTests = vi.hoisted(() => ({}) as any);

vi.mock("$app/navigation", () => {
  return {
    goto: (url, opts) => hoistedPage.goto(url, opts),
    afterNavigate: (cb) => hoistedPage.afterNavigate(cb),
    onNavigate: () => {},
  };
});
vi.mock("$app/stores", () => {
  return {
    page: hoistedPage,
  };
});

type TestView = {
  view: string;
  additionalParams?: string;
  mutations: TestDashboardMutation[];
  expectedSearch: string;
};
const TestCases: {
  title: string;
  initView: TestView;
  view: TestView;
}[] = [
  {
    title: "Explore <=> tdd",
    initView: {
      view: "explore",
      mutations: [],
      expectedSearch:
        "tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measures=impressions&dims=publisher&sort_type=percent",
    },
    view: {
      view: "tdd",
      additionalParams: "&measure=" + AD_BIDS_IMPRESSIONS_MEASURE,
      mutations: [],
      expectedSearch:
        "view=tdd&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measure=impressions",
    },
  },
  {
    title: "dimension table <=> tdd",
    initView: {
      view: "explore",
      mutations: [AD_BIDS_OPEN_PUB_DIMENSION_TABLE],
      expectedSearch:
        "tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measures=impressions&dims=publisher&expand_dim=publisher&sort_type=percent",
    },
    view: {
      view: "tdd",
      additionalParams: "&measure=" + AD_BIDS_IMPRESSIONS_MEASURE,
      mutations: [],
      expectedSearch:
        "view=tdd&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measure=impressions",
    },
  },

  {
    title: "Explore <=> Pivot",
    initView: {
      view: "explore",
      mutations: [],
      expectedSearch:
        "tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measures=impressions&dims=publisher&sort_type=percent",
    },
    view: {
      view: "pivot",
      mutations: [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
      ],
      expectedSearch:
        "view=pivot&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=time.day&sort_dir=ASC&table_mode=nest",
    },
  },
  {
    // Pivot-only settings that the explore URL never carries.
    title:
      "Explore <=> Pivot with the time column order and totals row position",
    initView: {
      view: "explore",
      mutations: [],
      expectedSearch:
        "tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measures=impressions&dims=publisher&sort_type=percent",
    },
    view: {
      view: "pivot",
      mutations: [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_PIVOT_TIME_COLUMNS_NEWEST_FIRST,
        AD_BIDS_PIVOT_TOTALS_ROW_AT_BOTTOM,
      ],
      expectedSearch:
        "view=pivot&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=&table_mode=nest&totals_row_position=bottom&time_column_order=desc",
    },
  },
  {
    title: "dimension table <=> Pivot",
    initView: {
      view: "explore",
      mutations: [AD_BIDS_OPEN_PUB_DIMENSION_TABLE],
      expectedSearch:
        "tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measures=impressions&dims=publisher&expand_dim=publisher&sort_type=percent",
    },
    view: {
      view: "pivot",
      mutations: [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
      ],
      expectedSearch:
        "view=pivot&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=time.day&sort_dir=ASC&table_mode=nest",
    },
  },
  {
    title: "tdd <=> Pivot",
    initView: {
      view: "tdd",
      additionalParams: "&measure=" + AD_BIDS_IMPRESSIONS_MEASURE,
      mutations: [],
      expectedSearch:
        "view=tdd&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&measure=impressions",
    },
    view: {
      view: "pivot",
      mutations: [
        AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS,
        AD_BIDS_SORT_PIVOT_BY_TIME_DAY_ASC,
      ],
      expectedSearch:
        "view=pivot&tr=P7D&compare_tr=rill-PP&f=publisher+IN+%28%27Google%27%29&rows=publisher%2Ctime.hour&cols=domain%2Ctime.day%2Cimpressions&sort_by=time.day&sort_dir=ASC&table_mode=nest",
    },
  },
];

// The url follows the dashboard's filter managers rather than explore state,
// so the mutations go through them, like the filter bar and time controls do.
let stateManagers: StateManagers;

describe("Explore web view store", () => {
  const mocks = DashboardFetchMocks.useDashboardFetchMocks();
  let pageMock!: PageMockForComponentTests;

  beforeEach(async () => {
    pageMock = new PageMockForComponentTests(hoistedPage);

    mocks.mockMetricsView(
      AD_BIDS_METRICS_NAME,
      AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
    );
    mocks.mockMetricsExplore(
      AD_BIDS_EXPLORE_NAME,
      AD_BIDS_METRICS_3_MEASURES_DIMENSIONS,
      AD_BIDS_EXPLORE_INIT,
    );
    mocks.mockTimeRangeSummary(
      AD_BIDS_METRICS_NAME,
      AD_BIDS_TIME_RANGE_SUMMARY.timeRangeSummary!,
    );
    // Resolved so that the store follows the time filter manager, as it does once a range resolves.
    mocks.mockResolvedRillTimes(AD_BIDS_METRICS_NAME, {
      PT6H: { start: "2022-03-31T18:00:00Z", end: "2022-04-01T00:00:00Z" },
      P7D: { start: "2022-03-25T00:00:00Z", end: "2022-04-01T00:00:00Z" },
      "rill-PP": { start: "2022-03-18T00:00:00Z", end: "2022-03-25T00:00:00Z" },
    });

    localStorage.clear();
    sessionStorage.clear();
    queryClient.clear();
    metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
  });

  for (const { title, initView, view } of TestCases) {
    it(title, async () => {
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      // apply mutations to main view to setup the initial state
      await applyMutationsToDashboard(
        AD_BIDS_EXPLORE_NAME,
        [
          AD_BIDS_APPLY_PUB_DIMENSION_FILTER,
          AD_BIDS_SET_P7D_TIME_RANGE_FILTER,
          AD_BIDS_SET_PREVIOUS_PERIOD_COMPARE_TIME_RANGE_FILTER,
          AD_BIDS_TOGGLE_BID_PRICE_MEASURE_VISIBILITY(AD_BIDS_EXPLORE_INIT),
          AD_BIDS_TOGGLE_BID_DOMAIN_DIMENSION_VISIBILITY(AD_BIDS_EXPLORE_INIT),
          AD_BIDS_SORT_ASC_BY_IMPRESSIONS,
          AD_BIDS_SORT_BY_PERCENT_VALUE,
        ],
        stateManagers.expressionFilterManager,
        stateManagers.timeFilterManager,
      );

      // The store follows the time filter manager, so the state assertions below cover time as well.
      await waitFor(() =>
        expect(getCleanMetricsExploreForAssertion()).toMatchObject({
          selectedTimeRange: { name: "P7D" },
          showTimeComparison: true,
          selectedComparisonTimeRange: { name: "rill-PP" },
        }),
      );

      const initialSearch = `view=${initView.view}${initView.additionalParams ?? ""}`;
      // simulate going to the init view's url
      pageMock.gotoSearch(initialSearch);
      // apply any mutations in the init view
      await applyMutationsToDashboard(
        AD_BIDS_EXPLORE_NAME,
        initView.mutations,
        stateManagers.expressionFilterManager,
        stateManagers.timeFilterManager,
      );

      const initState = getCleanMetricsExploreForAssertion();

      const viewSearch = `view=${view.view}${view.additionalParams ?? ""}`;
      // simulate going to the view's url
      pageMock.gotoSearch(viewSearch);
      // apply any mutations in the view
      await applyMutationsToDashboard(
        AD_BIDS_EXPLORE_NAME,
        view.mutations,
        stateManagers.expressionFilterManager,
        stateManagers.timeFilterManager,
      );
      const stateInView = getCleanMetricsExploreForAssertion();

      // All history changes before this are a combination of visiting the view and mutations.
      const historyCutoff = pageMock.urlSearchHistory.length;

      // go back to init view without any additional params
      pageMock.gotoSearch(initialSearch);
      // new url should be filled with params from initView
      pageMock.assertSearchParams(initView.expectedSearch);
      expect(getCleanMetricsExploreForAssertion()).toEqual(initState);
      // Revisiting the same view doesn't break anything.
      pageMock.gotoSearch(initialSearch);
      pageMock.assertSearchParams(initView.expectedSearch);
      expect(getCleanMetricsExploreForAssertion()).toEqual(initState);

      // go back to view without any additional params
      pageMock.gotoSearch(viewSearch);
      // new url should be filled with params from view
      pageMock.assertSearchParams(view.expectedSearch);
      // assert state is the same as we 1st entered view
      expect(getCleanMetricsExploreForAssertion()).toEqual(stateInView);
      // Revisiting the same view doesn't break anything.
      pageMock.gotoSearch(viewSearch);
      pageMock.assertSearchParams(view.expectedSearch);
      expect(getCleanMetricsExploreForAssertion()).toEqual(stateInView);

      // History after the all mutations are finished should only be of visiting the views.
      // This makes sure that replaceState in init is working as expected.
      expect(pageMock.urlSearchHistory.slice(historyCutoff)).toEqual([
        initView.expectedSearch,
        initView.expectedSearch,
        view.expectedSearch,
        view.expectedSearch,
      ]);
    });
  }

  // Chart type is a shared param between explore and tdd, so a change made in one
  // view should surface on the other view's URL when the user switches back.
  it("chart type set in tdd surfaces on the explore URL", async () => {
    renderDashboardStateManager();
    await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

    const exploreSearch = "view=explore";
    const tddSearch = `view=tdd&measure=${AD_BIDS_IMPRESSIONS_MEASURE}`;

    pageMock.gotoSearch(exploreSearch);
    pageMock.assertSearchParams("");

    pageMock.gotoSearch(tddSearch);
    await applyMutationsToDashboard(
      AD_BIDS_EXPLORE_NAME,
      [AD_BIDS_SWITCH_TO_STACKED_BAR_IN_TDD],
      stateManagers.expressionFilterManager,
      stateManagers.timeFilterManager,
    );
    pageMock.assertSearchParams(
      `view=tdd&measure=${AD_BIDS_IMPRESSIONS_MEASURE}&chart_type=stacked_bar`,
    );

    pageMock.gotoSearch(exploreSearch);
    pageMock.assertSearchParams("chart_type=stacked_bar");
  });

  // The URL only carries the ad-hoc measures the current page shows, so a
  // definition only the explore view shows leaves the URL while on the pivot.
  // The session store keeps every definition, so it is still visible on return.
  it("keeps an ad-hoc measure only the explore view shows across a pivot visit", async () => {
    renderDashboardStateManager();
    await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

    pageMock.gotoSearch("view=explore");
    await applyMutationsToDashboard(
      AD_BIDS_EXPLORE_NAME,
      [AD_BIDS_ADD_DOUBLED_ADHOC_MEASURE],
      stateManagers.expressionFilterManager,
      stateManagers.timeFilterManager,
    );
    // A new measure is shown first.
    const exploreSearch =
      "adhoc_m=doubled:Doubled:impressions*2&measures=doubled,impressions,bid_price";
    pageMock.assertSearchParams(exploreSearch);
    const { visibleMeasures, ephemeralMeasures } =
      getCleanMetricsExploreForAssertion();

    pageMock.gotoSearch("view=pivot");
    await applyMutationsToDashboard(
      AD_BIDS_EXPLORE_NAME,
      [AD_BIDS_OPEN_PIVOT_WITH_ALL_FIELDS],
      stateManagers.expressionFilterManager,
      stateManagers.timeFilterManager,
    );
    // The pivot does not show the measure, so its URL does not carry it.
    pageMock.assertSearchParams(
      "view=pivot&rows=publisher,time.hour&cols=domain,time.day,impressions&sort_by=&table_mode=nest",
    );

    pageMock.gotoSearch("view=explore");
    pageMock.assertSearchParams(exploreSearch);
    const restored = getCleanMetricsExploreForAssertion();
    expect(restored.visibleMeasures).toEqual(visibleMeasures);
    expect(restored.ephemeralMeasures).toEqual(ephemeralMeasures);
  });
});

// This needs to be there each file because of how hoisting works with vitest.
// TODO: find if there is a way to share code.
function renderDashboardStateManager() {
  const renderResults = render(DashboardStateManagerTest, {
    props: {
      exploreName: AD_BIDS_EXPLORE_NAME,
      onStateManagers: (sm: StateManagers) => (stateManagers = sm),
    },
    // TODO: we need to make sure every single query uses an explicit queryClient instead of the global one
    //       only then we can use a fresh client here.
    context: new Map<string | symbol, unknown>([
      ["$$_queryClient", queryClient],
      [
        RUNTIME_CONTEXT_KEY,
        new RuntimeClient({ host: "http://localhost", instanceId: "test" }),
      ],
    ]),
  });

  return { queryClient, renderResults };
}
