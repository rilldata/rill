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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const TIME_RANGE_ERROR = "failed to resolve the time range";

describe("time series data store", () => {
  const dashboardFetchMocks = DashboardFetchMocks.useDashboardFetchMocks();

  let requestBodies: string[] = [];

  beforeEach(() => {
    // The time filter manager resolves ranges through the global client.
    queryClient.clear();
    requestBodies = [];
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", (url: any, opts: any) => {
      const body = opts?.body;
      if (body) {
        requestBodies.push(
          typeof body === "string"
            ? body
            : new TextDecoder().decode(body as ArrayBufferView),
        );
      }
      return inner(url, opts);
    });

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
      () => requestBodies.some((body) => body.includes("timeGranularity")),
      2000,
      10,
    );
    const timeSeriesBodies = requestBodies
      .filter((body) => body.includes("timeGranularity"))
      .map((body) => JSON.parse(body));
    for (const body of timeSeriesBodies) {
      // The resolved range padded by one day on each side.
      expect(body).toMatchObject({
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
