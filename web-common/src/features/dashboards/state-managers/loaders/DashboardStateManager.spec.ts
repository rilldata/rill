import { type CompoundQueryResult } from "@rilldata/web-common/features/compound-query-result";
import { useDashboardFetchMocksForComponentTests } from "@rilldata/web-common/features/dashboards/filters/test/filter-test-utils";
import {
  type PivotChipData,
  PivotChipType,
} from "@rilldata/web-common/features/dashboards/pivot/types";
import { setExploreStateForWebView } from "@rilldata/web-common/features/dashboards/state-managers/loaders/explore-web-view-store";
import {
  setLegacyMostRecentExploreStateInLocalStorage,
  setMostRecentExploreUrlParamsInLocalStorage,
} from "@rilldata/web-common/features/dashboards/state-managers/loaders/most-recent-explore-state";
import DashboardStateManagerTest from "@rilldata/web-common/features/dashboards/state-managers/loaders/test/DashboardStateManagerTest.svelte";
import {
  type HoistedPageForComponentTests,
  PageMockForComponentTests,
} from "@rilldata/web-common/features/dashboards/state-managers/loaders/test/PageMockForComponentTests.ts";
import type { StateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import {
  createAndExpression,
  createBinaryExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_COUNTRY_DIMENSION,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_INIT,
  AD_BIDS_METRICS_INIT_WITH_TIME,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_PRESET,
  AD_BIDS_PRESET_WITHOUT_TIMESTAMP,
  AD_BIDS_PUBLISHER_COUNT_MEASURE,
  AD_BIDS_PUBLISHER_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { ExploreUrlWebView } from "@rilldata/web-common/features/dashboards/url-state/mappers";
import { getCleanMetricsExploreForAssertion } from "@rilldata/web-common/features/dashboards/url-state/test/url-state-test-utils";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { asyncWait } from "@rilldata/web-common/lib/waitUtils";
import { mockAnimationsForComponentTesting } from "@rilldata/web-common/lib/test/mock-animations";
import {
  type DashboardTimeControls,
  TimeComparisonOption,
} from "@rilldata/web-common/lib/time/types";
import {
  DashboardState_LeaderboardSortDirection,
  DashboardState_LeaderboardSortType,
} from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import {
  V1ExploreComparisonMode,
  type V1ExploreSpec,
  V1Operation,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import {
  RUNTIME_CONTEXT_KEY,
  RuntimeClient,
} from "@rilldata/web-common/runtime-client/v2";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { get, readable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hoistedPage: HoistedPageForComponentTests = vi.hoisted(() => ({}) as any);

vi.stubEnv("TZ", "UTC");

vi.mock("$app/navigation", () => {
  return {
    // Resolves later, like SvelteKit's, so that changes made while navigating are covered.
    goto: (url, opts) => {
      hoistedPage.goto(url, opts);
      return new Promise<void>((resolve) => setTimeout(resolve));
    },
    afterNavigate: (cb) => hoistedPage.afterNavigate(cb),
    onNavigate: () => {},
  };
});
vi.mock("$app/stores", () => {
  return {
    page: hoistedPage,
  };
});

// Contains basic tests for verifying order of selection.
// In-depth tests for storing and retrieving state are separate.
describe("DashboardStateManager", () => {
  mockAnimationsForComponentTesting();
  const mocks = useDashboardFetchMocksForComponentTests();
  let pageMock!: PageMockForComponentTests;

  beforeEach(() => {
    pageMock = new PageMockForComponentTests(hoistedPage);

    mocks.mockMetricsView(AD_BIDS_METRICS_NAME, AD_BIDS_METRICS_INIT_WITH_TIME);
    mocks.mockMetricsExplore(
      AD_BIDS_EXPLORE_NAME,
      AD_BIDS_METRICS_INIT_WITH_TIME,
      {
        ...AD_BIDS_EXPLORE_INIT,
        defaultPreset: {
          ...AD_BIDS_PRESET,
          comparisonMode: V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_NONE,
        },
      },
    );
    mocks.mockTimeRangeSummary(AD_BIDS_METRICS_NAME, {
      min: "2024-01-01",
      max: "2024-03-31",
    });

    localStorage.clear();
    sessionStorage.clear();
    queryClient.clear();
    metricsExplorerStore.remove(AD_BIDS_EXPLORE_NAME);
  });

  describe("Dashboards with timeseries", () => {
    const ExploreStateSubsetForRillDefaultState: Partial<ExploreState> = {
      selectedTimeRange: {
        name: "rill-QTD",
        interval: V1TimeGrain.TIME_GRAIN_WEEK,
      } as DashboardTimeControls,
      showTimeComparison: false,
      selectedComparisonTimeRange: undefined,

      visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE, AD_BIDS_BID_PRICE_MEASURE],
      allMeasuresVisible: true,
      visibleDimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_DOMAIN_DIMENSION,
      ],
      allDimensionsVisible: true,

      leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
      leaderboardMeasureNames: [AD_BIDS_IMPRESSIONS_MEASURE],
      dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
      sortDirection: DashboardState_LeaderboardSortDirection.DESCENDING,
    };
    const ExploreStateSubsetForYAMLState: Partial<ExploreState> = {
      selectedTimeRange: {
        name: "P7D",
        interval: V1TimeGrain.TIME_GRAIN_DAY,
      } as DashboardTimeControls,
      showTimeComparison: false,
      selectedComparisonTimeRange: undefined,

      visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE],
      allMeasuresVisible: false,
      visibleDimensions: [AD_BIDS_PUBLISHER_DIMENSION],
      allDimensionsVisible: false,

      sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
      dashboardSortType: DashboardState_LeaderboardSortType.PERCENT,
    };
    const PageURLForRillDefaultState =
      "tr=P7D&tz=Asia%2FKathmandu&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC";
    const BookmarkSourceQueryResult = bookmarkQueryResult(
      "tr=PT24H&compare_tr=rill-PP",
    );

    it("Should load base dashboard state", async () => {
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,
        ...ExploreStateSubsetForYAMLState,
      });

      pageMock.assertSearchParams(PageURLForRillDefaultState);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([
        PageURLForRillDefaultState,
        "",
      ]);
    });

    it("Should load 'other source' of dashboard state", async () => {
      renderDashboardStateManager(BookmarkSourceQueryResult);
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,
        ...ExploreStateSubsetForYAMLState,

        selectedTimeRange: {
          name: "PT24H",
          interval: V1TimeGrain.TIME_GRAIN_HOUR,
        } as DashboardTimeControls,
        showTimeComparison: true,
        selectedComparisonTimeRange: {
          name: TimeComparisonOption.CONTIGUOUS,
        } as DashboardTimeControls,
      });
      const initUrlSearch =
        "tr=PT24H&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });

    it("Should drop pivot fields repeated in the 'other source' of dashboard state", async () => {
      // The url parser keeps repeated pivot fields,
      // so the final correction has to dedupe what the merge hands it.
      const publisher: PivotChipData = {
        id: AD_BIDS_PUBLISHER_DIMENSION,
        title: AD_BIDS_PUBLISHER_DIMENSION,
        type: PivotChipType.Dimension,
      };
      const domain: PivotChipData = {
        id: AD_BIDS_DOMAIN_DIMENSION,
        title: AD_BIDS_DOMAIN_DIMENSION,
        type: PivotChipType.Dimension,
      };
      const impressions: PivotChipData = {
        id: AD_BIDS_IMPRESSIONS_MEASURE,
        title: AD_BIDS_IMPRESSIONS_MEASURE,
        type: PivotChipType.Measure,
      };
      renderDashboardStateManager(
        bookmarkQueryResult(
          "view=pivot&rows=publisher,publisher&cols=publisher,domain,impressions,impressions",
        ),
      );
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      const { pivot } = getCleanMetricsExploreForAssertion();
      expect(pivot?.rows).toEqual([publisher]);
      expect(pivot?.columns).toEqual([domain, impressions]);
    });

    it("Should load most recent dashboard state", async () => {
      setMostRecentExploreUrlParamsInLocalStorage(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        new URLSearchParams(
          "measures=bid_price&dims=domain&sort_by=bid_price&sort_type=value&sort_dir=ASC&leaderboard_measures=bid_price",
        ),
      );
      renderDashboardStateManager(BookmarkSourceQueryResult);
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
        sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
        dashboardSortType: DashboardState_LeaderboardSortType.VALUE,

        // Remaining settings from yaml defaults
        selectedTimeRange: {
          name: "PT24H",
          interval: V1TimeGrain.TIME_GRAIN_HOUR,
        } as DashboardTimeControls,
        showTimeComparison: true,
        selectedComparisonTimeRange: {
          name: TimeComparisonOption.CONTIGUOUS,
        } as DashboardTimeControls,
      });
      const initUrlSearch =
        "tr=PT24H&tz=Asia%2FKathmandu&compare_tr=rill-PP&measures=bid_price&dims=domain&sort_by=bid_price&sort_dir=ASC&leaderboard_measures=bid_price";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });

    it("Should load most recent dashboard state saved before params were saved", async () => {
      setLegacyMostRecentExploreStateInLocalStorage(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        {
          selectedTimezone: "UTC",
          visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
          allMeasuresVisible: false,
          visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
          allDimensionsVisible: false,

          leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
          leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
          sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
          dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
        },
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,
        selectedTimeRange: ExploreStateSubsetForYAMLState.selectedTimeRange,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
        sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
        dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
      });
      pageMock.assertSearchParams(
        "tr=P7D&measures=bid_price&dims=domain&sort_by=bid_price&sort_dir=ASC&leaderboard_measures=bid_price",
      );
    });

    it("Should load from session dashboard state", async () => {
      setExploreStateForWebView(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        ExploreUrlWebView.Explore,
        "view=explore&tr=P14D&compare_tr=rill-PW&grain=day&measures=bid_price&dims=domain&sort_by=bid_price&sort_type=delta_abs&sort_dir=DESC&leaderboard_measures=bid_price",
      );
      renderDashboardStateManager(BookmarkSourceQueryResult);
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        selectedTimeRange: {
          name: "P14D",
          interval: V1TimeGrain.TIME_GRAIN_DAY,
        } as DashboardTimeControls,
        showTimeComparison: true,
        selectedComparisonTimeRange: {
          name: TimeComparisonOption.WEEK,
        } as DashboardTimeControls,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
        dashboardSortType: DashboardState_LeaderboardSortType.DELTA_ABSOLUTE,
        sortDirection: DashboardState_LeaderboardSortDirection.DESCENDING,
      });
      const initUrlSearch =
        "tr=P14D&tz=Asia%2FKathmandu&compare_tr=rill-PW&grain=day&measures=bid_price&dims=domain&sort_by=bid_price&sort_type=delta_abs&leaderboard_measures=bid_price";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });

    it("Should keep an adaptive grain when restoring from session over a bookmark with a fixed grain", async () => {
      renderDashboardStateManager(bookmarkQueryResult("tr=P14D&grain=day"));
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));
      expect(getCleanMetricsExploreForAssertion().adaptiveTimeGrain).toBe(
        false,
      );

      // A url without a grain switches to adaptive mode.
      pageMock.gotoSearch("tr=P14D");
      await waitFor(() =>
        expect(getCleanMetricsExploreForAssertion().adaptiveTimeGrain).toBe(
          true,
        ),
      );

      // An empty url restores the session entry, which is filled from the bookmark.
      pageMock.gotoSearch("");
      await waitFor(() => pageMock.assertSearchParams("tr=P14D"));
      expect(getCleanMetricsExploreForAssertion().adaptiveTimeGrain).toBe(true);
    });

    it("Should not load local storage or session storage when disabled", async () => {
      setMostRecentExploreUrlParamsInLocalStorage(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        new URLSearchParams(
          "measures=bid_price&dims=domain&sort_by=bid_price&sort_type=value&sort_dir=ASC&leaderboard_measures=bid_price",
        ),
      );
      setExploreStateForWebView(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        ExploreUrlWebView.Explore,
        "view=explore&tr=P14D&compare_tr=rill-PW&grain=day&measures=bid_price&dims=domain&sort_by=bid_price&sort_type=delta_abs&sort_dir=DESC&leaderboard_measures=bid_price",
      );
      renderDashboardStateManager(undefined, true, true);
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,
        ...ExploreStateSubsetForYAMLState,
      });
    });

    it("Should call onLoad once the initial state is in the url", async () => {
      const searchesAtLoad: string[] = [];
      renderDashboardStateManager(undefined, false, false, () =>
        searchesAtLoad.push(get(hoistedPage).url.searchParams.toString()),
      );

      await waitFor(() =>
        expect(searchesAtLoad).toEqual([
          new URLSearchParams(PageURLForRillDefaultState).toString(),
        ]),
      );
    });

    it("Should sync a change made while the url updates for the previous one", async () => {
      pageMock.gotoSearch("tr=P7D");
      let stateManagers!: StateManagers;
      renderDashboardStateManager(
        undefined,
        false,
        false,
        undefined,
        (sm) => (stateManagers = sm),
      );
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      // Let the time range resolve, since that updates the store as well.
      await asyncWait(10);

      const { toggleComparisonDimension } = stateManagers.actions.comparison;
      toggleComparisonDimension(AD_BIDS_PUBLISHER_DIMENSION);
      toggleComparisonDimension(AD_BIDS_DOMAIN_DIMENSION);

      await waitFor(() =>
        pageMock.assertSearchParams("tr=P7D&compare_dim=domain"),
      );
      await asyncWait(10);
      pageMock.assertSearchHistory([
        "tr=P7D",
        "tr=P7D&compare_dim=publisher",
        "tr=P7D&compare_dim=domain",
      ]);
    });

    it("Should load again from a warm query cache", async () => {
      const { renderResults } = renderDashboardStateManager();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      renderResults.unmount();

      // The url already matches, so the dashboard initializes while it mounts.
      const onLoad = vi.fn();
      renderDashboardStateManager(undefined, false, false, onLoad);
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      expect(onLoad).toHaveBeenCalled();
    });

    it("Should keep an empty url from the back button when it changes before init", async () => {
      const releaseListResources = mocks.holdListResources();
      pageMock.gotoSearch("tr=P7D");
      renderDashboardStateManager(bookmarkQueryResult("tr=PT24H"));
      await waitFor(() =>
        expect(mocks.getRequests("GetExplore")).not.toHaveLength(0),
      );
      await asyncWait(10);
      pageMock.popState("");

      releaseListResources();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      pageMock.assertSearchParams("");
      assertExploreStateSubset(ExploreStateSubsetForRillDefaultState);
    });

    it("Should apply the bookmark when the back button opens the dashboard from another page", async () => {
      const releaseListResources = mocks.holdListResources();
      renderDashboardStateManager(bookmarkQueryResult("tr=PT24H"));
      pageMock.popState("", "/explores");

      releaseListResources();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      expect(get(hoistedPage).url.searchParams.get("tr")).toBe("PT24H");
    });

    it("Should call onLoad when the dashboard fails to load", async () => {
      // No time range summary: the dashboard has no data to show.
      mocks.mockTimeRangeSummary(AD_BIDS_METRICS_NAME, {});
      const onLoad = vi.fn();
      renderDashboardStateManager(undefined, false, false, onLoad);

      await waitFor(() => expect(screen.getByText("Failed to load dashboard")));
      expect(onLoad).toHaveBeenCalled();
    });

    describe("with resolved time ranges", () => {
      beforeEach(() => {
        mocks.mockResolvedRillTimes(AD_BIDS_METRICS_NAME, {
          P7D: { start: "2024-03-24T00:00:00Z", end: "2024-03-31T00:00:00Z" },
          "rill-PP": {
            start: "2024-03-17T00:00:00Z",
            end: "2024-03-24T00:00:00Z",
          },
        });
      });
      afterEach(() => {
        mocks.mockResolvedRillTimes(AD_BIDS_METRICS_NAME, {});
      });

      it("Should turn off the time comparison through the time manager when comparing by a dimension", async () => {
        pageMock.gotoSearch("tr=P7D&compare_tr=rill-PP&sort_type=delta_abs");
        let stateManagers!: StateManagers;
        renderDashboardStateManager(
          undefined,
          false,
          false,
          undefined,
          (sm) => (stateManagers = sm),
        );
        await waitFor(() => expect(screen.getByText("Dashboard loaded!")));
        await waitFor(() =>
          expect(getCleanMetricsExploreForAssertion().showTimeComparison).toBe(
            true,
          ),
        );

        stateManagers.actions.comparison.toggleComparisonDimension(
          AD_BIDS_PUBLISHER_DIMENSION,
        );

        // Turning the time comparison off resets the delta sort, in the store and the url.
        await waitFor(() =>
          expect(getCleanMetricsExploreForAssertion()).toMatchObject({
            showTimeComparison: false,
            selectedComparisonDimension: AD_BIDS_PUBLISHER_DIMENSION,
            dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
          }),
        );
        await waitFor(() =>
          pageMock.assertSearchParams("tr=P7D&compare_dim=publisher"),
        );
        // Wait for any further navigation: one action adds one history entry.
        await asyncWait(10);
        pageMock.assertSearchHistory([
          "tr=P7D&compare_tr=rill-PP&sort_type=delta_abs",
          "tr=P7D&compare_dim=publisher",
        ]);
      });
    });
  });

  describe("Dashboards with an explore spec naming fields the metrics view dropped", () => {
    // With staged changes the runtime keeps serving the explore's last valid spec
    // after the metrics view dropped a field, so the explore lists fields that cannot be queried.
    const StaleExploreSpec: V1ExploreSpec = {
      ...AD_BIDS_EXPLORE_INIT,
      measures: [
        AD_BIDS_IMPRESSIONS_MEASURE,
        "stale_measure",
        AD_BIDS_BID_PRICE_MEASURE,
      ],
      dimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        "stale_dimension",
        AD_BIDS_DOMAIN_DIMENSION,
      ],
    };
    const ExploreStateSubsetForRillDefaultState: Partial<ExploreState> = {
      selectedTimeRange: {
        name: "rill-QTD",
        interval: V1TimeGrain.TIME_GRAIN_WEEK,
      } as DashboardTimeControls,
      showTimeComparison: false,
      selectedComparisonTimeRange: undefined,

      visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE, AD_BIDS_BID_PRICE_MEASURE],
      allMeasuresVisible: true,
      visibleDimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_DOMAIN_DIMENSION,
      ],
      allDimensionsVisible: true,

      leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
      leaderboardMeasureNames: [AD_BIDS_IMPRESSIONS_MEASURE],
      dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
      sortDirection: DashboardState_LeaderboardSortDirection.DESCENDING,
    };

    it("Should drop the stale fields from the rill default state", async () => {
      mocks.mockMetricsExplore(
        AD_BIDS_EXPLORE_NAME,
        AD_BIDS_METRICS_INIT_WITH_TIME,
        StaleExploreSpec,
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset(ExploreStateSubsetForRillDefaultState);
      pageMock.assertSearchParams("");
    });

    it("Should drop the stale fields from the yaml defaults", async () => {
      mocks.mockMetricsExplore(
        AD_BIDS_EXPLORE_NAME,
        AD_BIDS_METRICS_INIT_WITH_TIME,
        {
          ...StaleExploreSpec,
          defaultPreset: {
            measures: ["stale_measure", AD_BIDS_BID_PRICE_MEASURE],
            dimensions: ["stale_dimension", AD_BIDS_DOMAIN_DIMENSION],
            exploreSortBy: "stale_measure",
            exploreLeaderboardMeasures: ["stale_measure"],
            comparisonMode:
              V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_NONE,
          },
        },
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
      });
      pageMock.assertSearchParams(
        "measures=bid_price&dims=domain&sort_by=bid_price&leaderboard_measures=bid_price",
      );
    });
  });

  describe("Dashboards with a default filter", () => {
    const DefaultFilter = createAndExpression([
      createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Contoso"]),
    ]);
    const OtherFilter = createAndExpression([
      createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["fabrikam.com"]),
    ]);

    beforeEach(() => {
      mocks.mockMetricsView(AD_BIDS_METRICS_NAME, AD_BIDS_METRICS_INIT);
      mocks.mockMetricsExplore(AD_BIDS_EXPLORE_NAME, AD_BIDS_METRICS_INIT, {
        ...AD_BIDS_EXPLORE_INIT,
        requiredFilters: [AD_BIDS_PUBLISHER_DIMENSION],
        defaultPreset: {
          // What the runtime parses from `defaults.filters: publisher = 'Contoso'`.
          where: createBinaryExpression(
            AD_BIDS_PUBLISHER_DIMENSION,
            V1Operation.OPERATION_EQ,
            "Contoso",
          ),
        },
      });
    });

    it("Should apply the default filter on first load and write it to the url", async () => {
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        DefaultFilter,
      );
      pageMock.assertSearchParams("f=publisher IN ('Contoso')");
    });

    it("Should let a filter in the url win over the default filter", async () => {
      pageMock.gotoSearch("f=domain IN ('fabrikam.com')");
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        OtherFilter,
      );
      pageMock.assertSearchParams("f=domain IN ('fabrikam.com')");
    });

    it("Should let the filter of a bookmark win over the default filter", async () => {
      renderDashboardStateManager(
        bookmarkQueryResult("f=domain IN ('fabrikam.com')"),
      );
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        OtherFilter,
      );
      pageMock.assertSearchParams("f=domain IN ('fabrikam.com')");
    });

    it("Should wait for the metrics view specs before applying the url", async () => {
      const releaseListResources = mocks.holdListResources();
      pageMock.gotoSearch("f=domain IN ('fabrikam.com')");
      renderDashboardStateManager();
      // The params from the url, the yaml and the rill defaults are ready before the specs the filter managers need.
      await waitFor(() =>
        expect(mocks.getRequests("GetExplore")).not.toHaveLength(0),
      );
      await asyncWait(10);
      expect(screen.queryByText("Dashboard loaded!")).toBeNull();

      releaseListResources();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        OtherFilter,
      );
      pageMock.assertSearchParams("f=domain IN ('fabrikam.com')");
    });

    it("Should apply the latest url when it changes before the metrics view specs load", async () => {
      const releaseListResources = mocks.holdListResources();
      pageMock.gotoSearch("f=domain IN ('fabrikam.com')");
      renderDashboardStateManager();
      await waitFor(() =>
        expect(mocks.getRequests("GetExplore")).not.toHaveLength(0),
      );
      await asyncWait(10);
      pageMock.popState("f=domain IN ('second.com')");

      releaseListResources();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      pageMock.assertSearchParams("f=domain IN ('second.com')");
      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        createAndExpression([
          createInExpression(AD_BIDS_DOMAIN_DIMENSION, ["second.com"]),
        ]),
      );
    });

    it("Should show the error instead of the previous visit's state when the specs fail to load", async () => {
      const { renderResults } = renderDashboardStateManager();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
      renderResults.unmount();
      queryClient.clear();

      mocks.mockListResourcesError("Failed to list resources");
      renderDashboardStateManager();
      await waitFor(() =>
        expect(
          screen.getByText("Failed to load dashboard"),
        ).toBeInTheDocument(),
      );
      expect(screen.queryByText("Dashboard loaded!")).toBeNull();
    });

    it("Should show an error while the metrics view is missing from the resources", async () => {
      mocks.unmockResource(AD_BIDS_METRICS_NAME);
      renderDashboardStateManager();
      await waitFor(() =>
        expect(
          screen.getByText("Failed to load dashboard"),
        ).toBeInTheDocument(),
      );
      await fireEvent.click(screen.getByText(/show details/i));
      expect(
        screen.getByText(
          `Metrics view "${AD_BIDS_METRICS_NAME}" is not valid.`,
        ),
      ).toBeInTheDocument();

      // A later response with the metrics view loads the dashboard.
      mocks.mockMetricsView(AD_BIDS_METRICS_NAME, AD_BIDS_METRICS_INIT);
      await queryClient.invalidateQueries();
      await waitFor(() =>
        expect(screen.getByText("Dashboard loaded!")).toBeInTheDocument(),
      );
    });

    it("Should show the error when the metrics view specs fail to load", async () => {
      mocks.mockListResourcesError("Failed to list resources");
      const onLoad = vi.fn();
      renderDashboardStateManager(undefined, false, false, onLoad);

      await waitFor(() => expect(screen.getByText("Failed to load dashboard")));
      expect(onLoad).toHaveBeenCalled();
    });

    it("Should drop a link's exclude on a single-select filter", async () => {
      mocks.mockMetricsExplore(AD_BIDS_EXPLORE_NAME, AD_BIDS_METRICS_INIT, {
        ...AD_BIDS_EXPLORE_INIT,
        singleSelectFilters: [AD_BIDS_PUBLISHER_DIMENSION],
      });
      pageMock.gotoSearch(
        "f=publisher NIN ('Google') AND domain IN ('fabrikam.com')",
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      expect(getCleanMetricsExploreForAssertion().whereFilter).toEqual(
        OtherFilter,
      );
      pageMock.assertSearchParams("f=domain IN ('fabrikam.com')");
    });
  });

  describe("Dashboards without timeseries", () => {
    const ExploreStateSubsetForRillDefaultState: Partial<ExploreState> = {
      selectedTimeRange: undefined,
      showTimeComparison: false,
      selectedComparisonTimeRange: undefined,

      visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE, AD_BIDS_BID_PRICE_MEASURE],
      allMeasuresVisible: true,
      visibleDimensions: [
        AD_BIDS_PUBLISHER_DIMENSION,
        AD_BIDS_DOMAIN_DIMENSION,
      ],
      allDimensionsVisible: true,

      leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
      leaderboardMeasureNames: [AD_BIDS_IMPRESSIONS_MEASURE],
      sortDirection: DashboardState_LeaderboardSortDirection.DESCENDING,
      dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
    };
    const ExploreStateSubsetForYAMLState: Partial<ExploreState> = {
      visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE],
      allMeasuresVisible: false,
      visibleDimensions: [AD_BIDS_PUBLISHER_DIMENSION],
      allDimensionsVisible: false,

      sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
      dashboardSortType: DashboardState_LeaderboardSortType.PERCENT,
    };
    const PageURLForRillDefaultState =
      "measures=impressions&dims=publisher&sort_type=percent&sort_dir=ASC";

    beforeEach(() => {
      mocks.mockMetricsView(AD_BIDS_METRICS_NAME, AD_BIDS_METRICS_INIT);
      mocks.mockMetricsExplore(AD_BIDS_EXPLORE_NAME, AD_BIDS_METRICS_INIT, {
        ...AD_BIDS_EXPLORE_INIT,
        defaultPreset: AD_BIDS_PRESET_WITHOUT_TIMESTAMP,
      });
    });

    it("Should load base dashboard state", async () => {
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,
        ...ExploreStateSubsetForYAMLState,
      });

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([
        PageURLForRillDefaultState,
        "",
      ]);
    });

    it("Should load most recent dashboard state", async () => {
      setMostRecentExploreUrlParamsInLocalStorage(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        new URLSearchParams(
          "measures=bid_price&dims=domain&sort_by=bid_price&sort_type=value&sort_dir=ASC&leaderboard_measures=bid_price",
        ),
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
        sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
        dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
      });
      const initUrlSearch =
        "measures=bid_price&dims=domain&sort_by=bid_price&sort_dir=ASC&leaderboard_measures=bid_price";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });

    it("Should validate most recent dashboard state and correct invalid fields", async () => {
      setMostRecentExploreUrlParamsInLocalStorage(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        new URLSearchParams(
          `measures=${AD_BIDS_PUBLISHER_COUNT_MEASURE}&dims=${AD_BIDS_COUNTRY_DIMENSION}&sort_by=${AD_BIDS_PUBLISHER_COUNT_MEASURE}&sort_type=value&sort_dir=ASC&leaderboard_measures=${AD_BIDS_PUBLISHER_COUNT_MEASURE}`,
        ),
      );
      renderDashboardStateManager();
      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));

      assertExploreStateSubset({
        ...ExploreStateSubsetForRillDefaultState,

        visibleMeasures: [AD_BIDS_IMPRESSIONS_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_PUBLISHER_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_IMPRESSIONS_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_IMPRESSIONS_MEASURE],
        sortDirection: DashboardState_LeaderboardSortDirection.ASCENDING,
        dashboardSortType: DashboardState_LeaderboardSortType.VALUE,
      });
      const initUrlSearch = "measures=impressions&dims=publisher&sort_dir=ASC";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });

    it("Should load from session dashboard state", async () => {
      setExploreStateForWebView(
        AD_BIDS_EXPLORE_NAME,
        undefined,
        ExploreUrlWebView.Explore,
        "view=explore&measures=bid_price&dims=domain&sort_by=bid_price&sort_type=delta_abs&sort_dir=DESC&leaderboard_measures=bid_price",
      );
      renderDashboardStateManager();

      await waitFor(() => expect(screen.getByText("Dashboard loaded!")));
      assertExploreStateSubset({
        selectedComparisonTimeRange: undefined,
        selectedTimeRange: undefined,
        showTimeComparison: false,

        visibleMeasures: [AD_BIDS_BID_PRICE_MEASURE],
        allMeasuresVisible: false,
        visibleDimensions: [AD_BIDS_DOMAIN_DIMENSION],
        allDimensionsVisible: false,

        leaderboardSortByMeasureName: AD_BIDS_BID_PRICE_MEASURE,
        leaderboardMeasureNames: [AD_BIDS_BID_PRICE_MEASURE],
        sortDirection: DashboardState_LeaderboardSortDirection.DESCENDING,
        dashboardSortType: DashboardState_LeaderboardSortType.DELTA_ABSOLUTE,
      });
      const initUrlSearch =
        "measures=bid_price&dims=domain&sort_by=bid_price&sort_type=delta_abs&leaderboard_measures=bid_price";
      pageMock.assertSearchParams(initUrlSearch);

      pageMock.popState("");
      await waitFor(() =>
        assertExploreStateSubset(ExploreStateSubsetForRillDefaultState),
      );
      // only 2 urls should in history
      expect(pageMock.urlSearchHistory).toEqual([initUrlSearch, ""]);
    });
  });
});

// This needs to be there each file because of how hoisting works with vitest.
// TODO: find if there is a way to share code.
function renderDashboardStateManager(
  bookmarkUrlParams:
    | CompoundQueryResult<URLSearchParams | null>
    | undefined = undefined,
  disableMostRecentDashboardState: boolean = false,
  disableInitSessionDashboardState: boolean = false,
  onLoad: () => void = () => {},
  onStateManagers: (stateManagers: StateManagers) => void = () => {},
) {
  const renderResults = render(DashboardStateManagerTest, {
    props: {
      exploreName: AD_BIDS_EXPLORE_NAME,
      bookmarkUrlParams,
      disableMostRecentDashboardState,
      disableInitSessionDashboardState,
      onLoad,
      onStateManagers,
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

function bookmarkQueryResult(
  urlSearch: string,
): CompoundQueryResult<URLSearchParams | null> {
  return readable({
    data: new URLSearchParams(urlSearch),
    error: null,
    isFetching: false,
    isLoading: false,
  });
}

function assertExploreStateSubset(exploreStateSubset: Partial<ExploreState>) {
  const curExploreState = getCleanMetricsExploreForAssertion();
  const curExploreStateSubset: Partial<ExploreState> = {
    selectedTimeRange: curExploreState.selectedTimeRange,
    showTimeComparison: curExploreState.showTimeComparison,
    selectedComparisonTimeRange: curExploreState.selectedComparisonTimeRange,

    visibleMeasures: curExploreState.visibleMeasures,
    allMeasuresVisible: curExploreState.allMeasuresVisible,

    visibleDimensions: curExploreState.visibleDimensions,
    allDimensionsVisible: curExploreState.allDimensionsVisible,

    leaderboardSortByMeasureName: curExploreState.leaderboardSortByMeasureName,
    leaderboardMeasureNames: curExploreState.leaderboardMeasureNames,
    dashboardSortType: curExploreState.dashboardSortType,
    sortDirection: curExploreState.sortDirection,
  };
  expect(curExploreStateSubset).toEqual(exploreStateSubset);
}
