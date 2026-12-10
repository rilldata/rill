import { DashboardChatContext } from "@rilldata/web-common/features/chat/DashboardChatContext.svelte.ts";
import {
  AD_BIDS_BID_PRICE_MEASURE,
  AD_BIDS_DOMAIN_DIMENSION,
  AD_BIDS_EXPLORE_INIT,
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_IMPRESSIONS_MEASURE,
  AD_BIDS_METRICS_INIT_WITH_TIME,
  AD_BIDS_METRICS_NAME,
  AD_BIDS_PUBLISHER_DIMENSION,
} from "@rilldata/web-common/features/dashboards/stores/test-data/data";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  DEFAULT_TIME_RANGE,
  RESOLVED_RILL_TIMES,
  TIME_RANGE_SUMMARY,
} from "@rilldata/web-common/features/dashboards/time-controls/test/rill-time-mocks";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params.ts";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
import {
  renderInRuntimeContext,
  useMetricsViewMocks,
} from "@rilldata/web-common/features/metrics-views/providers/test/metrics-views-test-utils.svelte.ts";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { waitFor } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

const CANVAS_NAME = "AdBids_canvas";
const OTHER_METRICS_NAME = "AdBids_other_metrics";
const PUBLISHER_FILTER = `${AD_BIDS_PUBLISHER_DIMENSION} IN ('Google')`;
const PUBLISHER_EXPR = createAndExpression([
  createInExpression(AD_BIDS_PUBLISHER_DIMENSION, ["Google"]),
]);
const RESOLVED_DEFAULT_TIME_RANGE = RESOLVED_RILL_TIMES[DEFAULT_TIME_RANGE];

const mocks = useMetricsViewMocks({
  [AD_BIDS_METRICS_NAME]: AD_BIDS_METRICS_INIT_WITH_TIME,
  [OTHER_METRICS_NAME]: AD_BIDS_METRICS_INIT_WITH_TIME,
});
mocks.mockMetricsExplore(
  AD_BIDS_EXPLORE_NAME,
  AD_BIDS_METRICS_INIT_WITH_TIME,
  AD_BIDS_EXPLORE_INIT,
);
mocks.mockCanvas(
  CANVAS_NAME,
  {},
  {
    [AD_BIDS_METRICS_NAME]: AD_BIDS_METRICS_INIT_WITH_TIME,
    [OTHER_METRICS_NAME]: AD_BIDS_METRICS_INIT_WITH_TIME,
  },
);

describe("DashboardChatContext", () => {
  let destroy: (() => void) | undefined;

  beforeEach(() => {
    for (const name of [AD_BIDS_METRICS_NAME, OTHER_METRICS_NAME]) {
      mocks.mockTimeRangeSummary(name, TIME_RANGE_SUMMARY);
      mocks.mockResolvedRillTimes(name, RESOLVED_RILL_TIMES);
    }
    queryClient.clear();
  });

  afterEach(() => {
    destroy?.();
    destroy = undefined;
  });

  function createContext(
    kind: ResourceKind.Explore | ResourceKind.Canvas,
    name: string,
    urlParams: URLSearchParams,
  ) {
    const rendered = renderInRuntimeContext(
      ({ runtimeClient }) =>
        new DashboardChatContext(runtimeClient, { kind, name }),
    );
    destroy = () => {
      rendered.value.cleanup();
      rendered.destroy();
    };
    rendered.value.setUrlParams(urlParams);
    return rendered.value;
  }

  it("sends an explore's time range, filter and hidden fields", async () => {
    const context = createContext(
      ResourceKind.Explore,
      AD_BIDS_EXPLORE_NAME,
      new URLSearchParams({
        [ExploreStateURLParams.TimeRange]: DEFAULT_TIME_RANGE,
        [ExploreStateURLParams.Filters]: PUBLISHER_FILTER,
        [ExploreStateURLParams.VisibleDimensions]: AD_BIDS_DOMAIN_DIMENSION,
        [ExploreStateURLParams.VisibleMeasures]: "*",
      }),
    );

    await waitFor(() =>
      expect(context.analystAgentContext.timeStart).toBeDefined(),
    );
    expect(context.analystAgentContext).toEqual({
      explore: AD_BIDS_EXPLORE_NAME,
      timeStart: RESOLVED_DEFAULT_TIME_RANGE.start,
      timeEnd: RESOLVED_DEFAULT_TIME_RANGE.end,
      where: PUBLISHER_EXPR,
      // Every measure is visible, so the measures are left out.
      dimensions: [AD_BIDS_DOMAIN_DIMENSION],
    });
  });

  it("sends a canvas's filters per metrics view", async () => {
    const context = createContext(
      ResourceKind.Canvas,
      CANVAS_NAME,
      new URLSearchParams({
        [ExploreStateURLParams.TimeRange]: DEFAULT_TIME_RANGE,
        [`${ExploreStateURLParams.Filters}.${AD_BIDS_METRICS_NAME}`]:
          PUBLISHER_FILTER,
      }),
    );

    await waitFor(() => {
      expect(context.analystAgentContext.timeStart).toBeDefined();
      expect(context.analystAgentContext.wherePerMetricsView).toBeDefined();
    });
    expect(context.analystAgentContext).toEqual({
      canvas: CANVAS_NAME,
      timeStart: RESOLVED_DEFAULT_TIME_RANGE.start,
      timeEnd: RESOLVED_DEFAULT_TIME_RANGE.end,
      // A dimension filter applies to every metrics view with that dimension.
      wherePerMetricsView: {
        [AD_BIDS_METRICS_NAME]: PUBLISHER_EXPR,
        [OTHER_METRICS_NAME]: PUBLISHER_EXPR,
      },
    });
  });

  it("leaves out an explore's fields when the url names all of them", async () => {
    const context = createContext(
      ResourceKind.Explore,
      AD_BIDS_EXPLORE_NAME,
      new URLSearchParams({
        [ExploreStateURLParams.TimeRange]: DEFAULT_TIME_RANGE,
        [ExploreStateURLParams.VisibleMeasures]: [
          AD_BIDS_IMPRESSIONS_MEASURE,
          AD_BIDS_BID_PRICE_MEASURE,
        ].join(","),
      }),
    );

    await waitFor(() =>
      expect(context.analystAgentContext.timeStart).toBeDefined(),
    );
    expect(context.analystAgentContext).toEqual({
      explore: AD_BIDS_EXPLORE_NAME,
      timeStart: RESOLVED_DEFAULT_TIME_RANGE.start,
      timeEnd: RESOLVED_DEFAULT_TIME_RANGE.end,
    });
  });
});
