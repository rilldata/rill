import { QueryClient } from "@tanstack/svelte-query";
import { describe, expect, it } from "vitest";
import { invalidationForMetricsViewData } from "./invalidation";
import {
  getQueryServiceMetricsViewAggregationQueryKey,
  getQueryServiceMetricsViewTotalsQueryKey,
  getQueryServiceResolveComponentQueryKey,
} from "./v2/gen/query-service";

describe("metrics view invalidation", () => {
  it.each([
    getQueryServiceMetricsViewAggregationQueryKey("instance", {
      metricsView: "metrics",
    }),
    getQueryServiceMetricsViewTotalsQueryKey("instance", {
      metricsViewName: "metrics",
    }),
  ])("matches the metrics view on native query keys: %j", (...queryKey) => {
    const client = new QueryClient();
    client.setQueryData(queryKey, {});
    const query = client.getQueryCache().find({ queryKey })!;
    expect(invalidationForMetricsViewData(query, "metrics")).toBe(true);
    expect(invalidationForMetricsViewData(query, "other")).toBe(false);
    client.clear();
  });

  it("does not match component queries", () => {
    const client = new QueryClient();
    const queryKey = getQueryServiceResolveComponentQueryKey("instance", {
      component: "metrics",
    });
    client.setQueryData(queryKey, {});
    const query = client.getQueryCache().find({ queryKey })!;
    expect(invalidationForMetricsViewData(query, "metrics")).toBe(false);
    client.clear();
  });
});
