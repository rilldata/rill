import { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
import { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
import {
  createQueryServiceResolveCanvas,
  createRuntimeServiceGetExplore,
  type V1ExploreSpec,
  type V1Resource,
} from "@rilldata/web-common/runtime-client";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
import { getResolveCanvasRequest } from "@rilldata/web-common/features/canvas/selector";
import { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { normalizeWeekday } from "@rilldata/web-common/features/dashboards/time-controls/new-time-controls.ts";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient.ts";
import { Settings } from "luxon";

/**
 * Metrics view name and other yaml config provider based on dashboard type.
 */
export class DashboardConfigProvider {
  public readonly metricsViewsProvider: MetricsViewsProvider;
  public readonly yamlConfigProvider: YAMLConfigProvider;
  public defaultUrlParams: URLSearchParams = $state(new URLSearchParams());

  public cleanup: (() => void) | undefined = undefined;

  public constructor(runtimeClient: RuntimeClient) {
    this.metricsViewsProvider = new MetricsViewsProvider(runtimeClient, []);
    this.yamlConfigProvider = new YAMLConfigProvider();
  }
}

export class ExploreDashboardConfigProvider extends DashboardConfigProvider {
  public exploreSpec = $state.raw<V1ExploreSpec>({});

  public constructor(runtimeClient: RuntimeClient, exploreName: string) {
    super(runtimeClient);

    // Pass the query client explicitly, so the provider can be built outside component initialization.
    const getExploreQuery = createRuntimeServiceGetExplore(
      runtimeClient,
      { name: exploreName },
      undefined,
      queryClient,
    );
    const getExploreUnsub = getExploreQuery.subscribe((getExploreResp) => {
      const metricsViewSpec =
        getExploreResp.data?.metricsView?.metricsView?.state?.validSpec ?? {};
      const exploreSpec =
        getExploreResp.data?.explore?.explore?.state?.validSpec ?? {};
      this.exploreSpec = exploreSpec;

      // Prefer the resource's own name over the explore's reference to it. Resource names are
      // case-insensitive in the runtime, so the two can differ in casing, and the rest of the
      // explore identifies the metrics view by the resource name.
      const metricsViewName =
        getExploreResp.data?.metricsView?.meta?.name?.name ??
        exploreSpec.metricsView;
      // Set before the names, which can load the specs right away:
      // the filters parse the url once the specs are loaded, and drop the fields the explore does not expose.
      this.yamlConfigProvider.update({
        defaultFilters: metricsViewName
          ? { [metricsViewName]: exploreSpec.defaultPreset?.where }
          : {},
        pinnedFilters: exploreSpec.pinnedFilters ?? [],
        requiredFilters: exploreSpec.requiredFilters ?? [],
        singleSelectFilters: exploreSpec.singleSelectFilters ?? [],

        // The runtime resolves the selectors into these lists.
        // An undefined list means no restriction, so default to an empty one to keep an explore that exposes no fields from exposing all of them.
        restrictedDimensions: exploreSpec.dimensions ?? [],
        primaryTimeDimension: metricsViewSpec.timeDimension,
        restrictedMeasures: exploreSpec.measures ?? [],

        defaultTimeRange: exploreSpec.defaultPreset?.timeRange,
        timeRanges: exploreSpec.timeRanges,
        allowCustomTimeRange: exploreSpec.allowCustomTimeRange,
        defaultTimeZone: exploreSpec.defaultPreset?.timezone,
        timeZones: exploreSpec.timeZones,
        lockTimeZone: exploreSpec.lockTimeZone,
      });

      this.metricsViewsProvider.setMetricsViewNames(
        metricsViewName ? [metricsViewName] : [],
      );
    });

    this.cleanup = () => {
      getExploreUnsub();
      this.metricsViewsProvider.cleanup();
      this.yamlConfigProvider.cleanup?.();
    };
  }
}

export class CanvasDashboardConfigProvider extends DashboardConfigProvider {
  public constructor(
    runtimeClient: RuntimeClient,
    canvasName: string,
    allowUnvalidatedSpec = false,
  ) {
    super(runtimeClient);

    // The editor saves the default, pinned and required filters back to the YAML,
    // so it must read them from the full canvas, including content hidden from the current user.
    const resolveCanvasQuery = createQueryServiceResolveCanvas(
      runtimeClient,
      getResolveCanvasRequest(canvasName, allowUnvalidatedSpec),
      undefined,
      queryClient,
    );
    // The lowercased names of the metrics views that only Markdown components reference.
    // Their week settings aren't checked against the rest of the canvas,
    // so they only set the week start when no other metrics view has a time dimension.
    let markdownOnlyMetricsViews = new Set<string>();

    // TODO: figure out a better way of handling this property
    //       when it's not consistent across all metrics views.
    const specsLoadedUnsub = this.metricsViewsProvider.on(
      "specs-loaded",
      () => {
        const timeSeriesSpecs = this.metricsViewsProvider.metricsViewNames
          .map((name) => [name, this.metricsViewsProvider.specs[name]] as const)
          .filter(([, spec]) => spec?.timeDimension);
        const firstSpecWithTimeSeries = (timeSeriesSpecs.find(
          ([name]) => !markdownOnlyMetricsViews.has(name.toLowerCase()),
        ) ?? timeSeriesSpecs[0])?.[1];
        if (!firstSpecWithTimeSeries) return;

        Settings.defaultWeekSettings = {
          firstDay: normalizeWeekday(firstSpecWithTimeSeries.firstDayOfWeek),
          weekend: [6, 7],
          minimalDays: 4,
        };
      },
    );

    const resolveCanvasUnsub = resolveCanvasQuery.subscribe(
      (resolveCanvasResp) => {
        const canvasSpec =
          resolveCanvasResp.data?.canvas?.canvas?.state?.validSpec ?? {};

        // Set before the names, which can load the specs right away.
        markdownOnlyMetricsViews = getMarkdownOnlyMetricsViews(
          resolveCanvasResp.data?.resolvedComponents,
        );

        this.metricsViewsProvider.setMetricsViewNames(
          Object.keys(resolveCanvasResp.data?.referencedMetricsViews ?? {}),
        );

        const defaultFilters = Object.fromEntries(
          Object.entries(canvasSpec.defaultPreset?.filterExpr ?? {}).map(
            ([mv, sqlFilter]) => [mv, sqlFilter.expression],
          ),
        );
        this.yamlConfigProvider.update({
          defaultFilters,
          pinnedFilters: canvasSpec.pinnedFilters,
          requiredFilters: canvasSpec.requiredFilters,
          singleSelectFilters: canvasSpec.singleSelectFilters ?? [],

          // Without `defaults.time_range`, a canvas opens on the first `time_ranges` entry.
          defaultTimeRange:
            canvasSpec.defaultPreset?.timeRange ??
            canvasSpec.timeRanges?.[0]?.range,
          timeRanges: canvasSpec.timeRanges,
          allowCustomTimeRange: canvasSpec.allowCustomTimeRange,
          timeZones: canvasSpec.timeZones,
        });
      },
    );

    this.cleanup = () => {
      specsLoadedUnsub();
      resolveCanvasUnsub();
      this.metricsViewsProvider.cleanup();
      this.yamlConfigProvider.cleanup?.();
    };
  }
}

/**
 * Returns the lowercased names of the metrics views that only Markdown components reference.
 * Other components reference the metrics views they name in `metrics_view` or bind to a param.
 * Custom charts that query with `metrics_sql` reference none, so their metrics views are never in the result.
 */
export function getMarkdownOnlyMetricsViews(
  components: Record<string, V1Resource> | undefined,
): Set<string> {
  const markdown = new Set<string>();
  const others = new Set<string>();
  for (const res of Object.values(components ?? {})) {
    const spec = res.component?.state?.validSpec ?? res.component?.spec;
    for (const ref of res.meta?.refs ?? []) {
      if (ref.kind !== ResourceKind.MetricsView || !ref.name) continue;
      (spec?.renderer === "markdown" ? markdown : others).add(
        ref.name.toLowerCase(),
      );
    }
  }
  return new Set([...markdown].filter((name) => !others.has(name)));
}
