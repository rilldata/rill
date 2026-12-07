import type { MarkdownCanvasComponent } from "@rilldata/web-common/features/canvas/components/markdown";
import { getResolveTemplatedStringQueryOptions } from "@rilldata/web-common/features/canvas/components/markdown/util";
import type { V1Expression } from "@rilldata/web-common/runtime-client";
import { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { DateTime, Interval } from "luxon";
import { get, writable } from "svelte/store";
import { describe, expect, it } from "vitest";

describe("getResolveTemplatedStringQueryOptions", () => {
  it("Should release the parent spec once unsubscribed, however often the filters changed", () => {
    const exprByMetricsView = writable<Record<string, V1Expression>>({});

    // Counts the live subscriptions to the parent canvas spec.
    let parentSpecSubscribers = 0;
    const parentSpec = writable({ data: { metricsViews: {} } });
    const parentSpecStore = {
      subscribe: (run: (value: unknown) => void) => {
        parentSpecSubscribers++;
        const unsubscribe = parentSpec.subscribe(run);
        return () => {
          parentSpecSubscribers--;
          unsubscribe();
        };
      },
    };

    const component = {
      specStore: writable({ content: "{{ metrics_sql 'select 1' }}" }),
      parent: {
        specStore: parentSpecStore,
        expressionFilterManager: {
          exprByMetricsViewStore: exprByMetricsView,
        },
        timeFilterManager: {
          getTimeControlStore: () =>
            writable({ hasTimeSeries: false, interval: undefined }),
        },
      },
    } as unknown as MarkdownCanvasComponent;

    const optionsStore = getResolveTemplatedStringQueryOptions(
      component,
      new RuntimeClient({ host: "http://localhost", instanceId: "test" }),
    );

    const unsubscribe = optionsStore.subscribe(() => {});
    // Every filter change re-runs the outer derived, which builds a new inner one.
    exprByMetricsView.set({ mv: { ident: "a" } });
    exprByMetricsView.set({ mv: { ident: "b" } });
    expect(parentSpecSubscribers).toBe(1);

    unsubscribe();
    expect(parentSpecSubscribers).toBe(0);
  });

  // A Markdown component on a canvas whose time controls are the given store.
  function markdownOnCanvas(
    metricsViews: Record<string, object>,
    timeControls: ReturnType<typeof writable>,
  ) {
    const component = {
      specStore: writable({
        content: '{{ metrics_sql "SELECT total FROM mv" }}',
      }),
      parent: {
        specStore: writable({ data: { metricsViews } }),
        expressionFilterManager: {
          exprByMetricsViewStore: writable({}),
        },
        timeFilterManager: {
          getTimeControlStore: () => timeControls,
        },
      },
    } as unknown as MarkdownCanvasComponent;
    return getResolveTemplatedStringQueryOptions(
      component,
      new RuntimeClient({ host: "http://localhost", instanceId: "test" }),
    );
  }

  it("Should resolve on a canvas without metrics views, whose time controls never resolve", () => {
    const optionsStore = markdownOnCanvas(
      {},
      writable({ hasTimeSeries: undefined, interval: undefined }),
    );
    expect(get(optionsStore).enabled).toBe(true);
  });

  it("Should wait for the time range on a canvas with metrics views", () => {
    const timeControls = writable<{
      hasTimeSeries: boolean | undefined;
      interval: Interval | undefined;
      timeZone?: string;
    }>({ hasTimeSeries: undefined, interval: undefined });
    const optionsStore = markdownOnCanvas({ mv: {} }, timeControls);
    expect(get(optionsStore).enabled).toBe(false);

    timeControls.set({
      hasTimeSeries: true,
      interval: Interval.fromDateTimes(
        DateTime.fromISO("2026-10-01T00:00:00Z"),
        DateTime.fromISO("2026-11-01T00:00:00Z"),
      ),
      timeZone: "UTC",
    });
    const options = get(optionsStore);
    expect(options.enabled).toBe(true);
    expect(JSON.stringify(options.queryKey)).toContain(
      "2026-10-01T00:00:00.000Z",
    );
  });
});
