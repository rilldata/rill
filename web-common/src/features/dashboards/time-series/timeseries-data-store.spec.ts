import { DashboardFetchMocks } from "@rilldata/web-common/features/dashboards/dashboard-fetch-mocks";
import {
  AD_BIDS_DEFAULT_TIME_RANGE,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_METRICS_INIT_WITH_TIME,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_NAME,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { initStateManagers } from "@rilldata/web-common/features/dashboards/stores/test-data/helpers";
import {
  createTimeSeriesDataStore,
  type TimeSeriesDataState,
} from "@rilldata/web-common/features/dashboards/time-series/timeseries-data-store";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { waitUntil } from "@rilldata/web-common/lib/waitUtils";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

const TIME_RANGE_ERROR = "failed to resolve the time range";

describe("time series data store", () => {
  const dashboardFetchMocks = DashboardFetchMocks.useDashboardFetchMocks();

  beforeEach(() => {
    // The time filter manager resolves ranges through the global client.
    queryClient.clear();

    dashboardFetchMocks.mockMetricsExplore(
      AD_BIDS_EXPLORE_NAME,
      AD_BIDS_METRICS_INIT_WITH_TIME,
      AD_BIDS_EXPLORE_INIT,
    );
    dashboardFetchMocks.mockTimeRangeSummary(AD_BIDS_NAME, {
      min: "2022-01-01",
      max: "2022-03-31",
    });
    // The time filter manager loads the explore's metrics view from ListResources
    // and resolves the explore's time range against it.
    dashboardFetchMocks.mockMetricsView(
      AD_BIDS_METRICS_NAME,
      AD_BIDS_METRICS_INIT_WITH_TIME,
    );
    dashboardFetchMocks.mockTimeRangeSummary(AD_BIDS_METRICS_NAME, {
      min: "2022-01-01",
      max: "2022-03-31",
    });
    dashboardFetchMocks.mockResolvedRillTimes(AD_BIDS_METRICS_NAME, {
      [AD_BIDS_DEFAULT_TIME_RANGE.name]: {
        start: "2022-01-01T00:00:00Z",
        end: "2022-03-31T00:00:00Z",
      },
    });
  });

  afterEach(() => {
    dashboardFetchMocks.mockResolvedRillTimesError(AD_BIDS_METRICS_NAME);
  });

  it("queries the time series at the grain from the url", async () => {
    // Differs from the grain picked for the resolved quarter without one.
    const { stateManagers, destroy } = initStateManagers(
      AD_BIDS_NAME,
      V1TimeGrain.TIME_GRAIN_DAY,
    );
    const unsub = createTimeSeriesDataStore(stateManagers).subscribe(() => {});

    await waitUntil(
      () => dashboardFetchMocks.getRequests("MetricsViewTimeSeries").length > 0,
      2000,
      10,
    );
    const requests = dashboardFetchMocks.getRequests("MetricsViewTimeSeries");
    expect(requests.length).toBeGreaterThan(0);
    for (const request of requests) {
      // The resolved range padded by one day on each side.
      expect(request).toMatchObject({
        timeStart: "2021-12-31T00:00:00Z",
        timeEnd: "2022-04-01T00:00:00Z",
        timeGranularity: V1TimeGrain.TIME_GRAIN_DAY,
      });
    }

    unsub();
    destroy();
  });

  it("reports an error when only the time range request fails", async () => {
    dashboardFetchMocks.mockResolvedRillTimesError(
      AD_BIDS_METRICS_NAME,
      TIME_RANGE_ERROR,
    );
    const { stateManagers, destroy } = initStateManagers();
    let state: TimeSeriesDataState | undefined;
    const unsub = createTimeSeriesDataStore(stateManagers).subscribe(
      (s) => (state = s),
    );

    await waitUntil(() => !!state?.isError, 2000, 10);
    expect(state).toMatchObject({
      isFetching: false,
      isError: true,
      error: { timeRange: expect.stringContaining(TIME_RANGE_ERROR) },
    });

    unsub();
    destroy();
  });
});
