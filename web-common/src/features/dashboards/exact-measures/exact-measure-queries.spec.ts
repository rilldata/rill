import { DashboardFetchMocks } from "@rilldata/web-common/features/dashboards/dashboard-fetch-mocks";
import { exploreExactSurface } from "./explore-surfaces";
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_DEFAULT_TIME_RANGE,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_INIT_WITH_TIME,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_NAME,
  AD_BIDS_PUBLISHER_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import { metricsExplorerStore } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import { initStateManagers } from "@rilldata/web-common/features/dashboards/stores/test-data/helpers";
import { createTimeSeriesDataStore } from "@rilldata/web-common/features/dashboards/time-series/timeseries-data-store";
import { asyncWait, waitUntil } from "@rilldata/web-common/lib/waitUtils";
import type { V1MetricsViewSpec } from "@rilldata/web-common/runtime-client";
import { beforeEach, describe, expect, it, vi } from "vitest";

// The bid price measure gets an exact variant; impressions stays single-precision.
// `bid_price_per_impression` is calculated from both; the explore does not show it.
const BID_PRICE_PER_IMPRESSION_MEASURE = "bid_price_per_impression";
const AD_BIDS_METRICS_WITH_EXACT: V1MetricsViewSpec = {
  ...AD_BIDS_METRICS_INIT_WITH_TIME,
  measures: [
    ...(AD_BIDS_METRICS_INIT_WITH_TIME.measures?.map((measure) =>
      measure.name === AD_BIDS_BID_PRICE_MEASURE
        ? { ...measure, exactExpression: "avg(bid_price)" }
        : measure,
    ) ?? []),
    {
      name: BID_PRICE_PER_IMPRESSION_MEASURE,
      expression: "bid_price / impressions",
      referencedMeasures: [
        AD_BIDS_BID_PRICE_MEASURE,
        AD_BIDS_IMPRESSIONS_MEASURE,
      ],
    },
  ],
};

// Resolving the time range writes it to the explore state, which resets the exact selection.
// Select only after that, as a user would.
async function initResolvedStateManagers() {
  const result = initStateManagers();
  await waitUntil(
    () => !!result.stateManagers.timeFilterManager.interval,
    2000,
    10,
  );
  return result;
}

describe("exact measures in explore queries", () => {
  const dashboardFetchMocks = DashboardFetchMocks.useDashboardFetchMocks();

  let requestBodies: string[] = [];

  beforeEach(() => {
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
      AD_BIDS_METRICS_WITH_EXACT,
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
      AD_BIDS_METRICS_WITH_EXACT,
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
    dashboardFetchMocks.mockMetricsViewAggregation(
      new RegExp(`"name":"${AD_BIDS_PUBLISHER_DIMENSION}"`),
      {
        schema: { fields: [{ name: AD_BIDS_PUBLISHER_DIMENSION }] },
        data: [{ [AD_BIDS_PUBLISHER_DIMENSION]: "Google" }],
      },
    );
  });

  it("flags only the selected measure and resets after a filter change", async () => {
    const { stateManagers, destroy } = await initResolvedStateManagers();

    stateManagers.actions.exactMeasures.toggleExactMeasure(
      exploreExactSurface.measures,
      AD_BIDS_BID_PRICE_MEASURE,
    );

    const unsub = createTimeSeriesDataStore(stateManagers).subscribe(() => {});
    await asyncWait(500);

    const aggregationBodies = requestBodies.filter(
      (body) =>
        body.includes(`"name":"${AD_BIDS_BID_PRICE_MEASURE}"`) &&
        !body.includes("measureNames"),
    );
    expect(aggregationBodies.length).toBeGreaterThan(0);
    for (const body of aggregationBodies) {
      expect(body).toMatch(
        new RegExp(`"name":"${AD_BIDS_BID_PRICE_MEASURE}","exact":true`),
      );
      expect(body).not.toMatch(
        new RegExp(`"name":"${AD_BIDS_IMPRESSIONS_MEASURE}","exact":true`),
      );
      // The totals cover the resolved range, without padding.
      expect(JSON.parse(body).timeRange).toEqual({
        start: "2022-01-01T00:00:00Z",
        end: "2022-03-31T00:00:00Z",
      });
    }

    const timeSeriesBodies = requestBodies.filter((body) =>
      body.includes("measureNames"),
    );
    expect(timeSeriesBodies.length).toBeGreaterThan(0);
    for (const body of timeSeriesBodies) {
      expect(body).toContain(
        `"exactMeasureNames":["${AD_BIDS_BID_PRICE_MEASURE}"]`,
      );
      // The resolved range padded by one week on each side and floored to the week, so the chart can extend past both ends.
      expect(JSON.parse(body)).toMatchObject({
        timeStart: "2021-12-20T00:00:00Z",
        timeEnd: "2022-04-04T00:00:00Z",
        timeGranularity: "TIME_GRAIN_WEEK",
      });
    }

    // A query context change (here: comparing by a dimension) resets the
    // selection: the next queries are approximate.
    requestBodies = [];
    metricsExplorerStore.setComparisonDimension(
      AD_BIDS_EXPLORE_NAME,
      AD_BIDS_PUBLISHER_DIMENSION,
    );
    await asyncWait(500);

    expect(requestBodies.length).toBeGreaterThan(0);
    expect(
      requestBodies.filter((body) => body.includes('"exact":true')),
    ).toEqual([]);
    expect(
      requestBodies.filter((body) => body.includes("exactMeasureNames")),
    ).toEqual([]);

    unsub();
    destroy();
  });

  it("ignores a selection of a derived measure: derived measures have no exact variant", async () => {
    const { stateManagers, destroy } = await initResolvedStateManagers();

    // The derived measure is calculated from bid_price, but selecting it must
    // not make bid_price exact: only measures with their own exact expression
    // have exact behavior.
    stateManagers.actions.exactMeasures.toggleExactMeasure(
      exploreExactSurface.measures,
      BID_PRICE_PER_IMPRESSION_MEASURE,
    );

    const unsub = createTimeSeriesDataStore(stateManagers).subscribe(() => {});
    await asyncWait(500);

    expect(requestBodies.length).toBeGreaterThan(0);
    expect(
      requestBodies.filter((body) => body.includes('"exact":true')),
    ).toEqual([]);
    expect(
      requestBodies.filter((body) => body.includes("exactMeasureNames")),
    ).toEqual([]);

    unsub();
    destroy();
  });

  it("keeps the time series approximate for a selection made in a leaderboard", async () => {
    const { stateManagers, destroy } = await initResolvedStateManagers();

    stateManagers.actions.exactMeasures.toggleExactMeasure(
      exploreExactSurface.leaderboard(AD_BIDS_PUBLISHER_DIMENSION),
      AD_BIDS_BID_PRICE_MEASURE,
    );

    const unsub = createTimeSeriesDataStore(stateManagers).subscribe(() => {});
    await asyncWait(500);

    expect(requestBodies.length).toBeGreaterThan(0);
    expect(
      requestBodies.filter((body) => body.includes('"exact":true')),
    ).toEqual([]);
    expect(
      requestBodies.filter((body) => body.includes("exactMeasureNames")),
    ).toEqual([]);

    unsub();
    destroy();
  });
});
