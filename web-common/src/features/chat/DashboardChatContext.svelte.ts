import { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import {
  CanvasDashboardConfigProvider,
  type DashboardConfigProvider,
  ExploreDashboardConfigProvider,
} from "@rilldata/web-common/features/dashboards/providers/DashboardConfigProvider.svelte.ts";
import { isExpressionEmpty } from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import { expandCompressedParams } from "@rilldata/web-common/features/dashboards/url-state/compression.ts";
import { convertURLSearchParamsToExploreState } from "@rilldata/web-common/features/dashboards/url-state/convertURLSearchParamsToExploreState.ts";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params.ts";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
import { copySubsetParams } from "@rilldata/web-common/lib/url-utils.ts";
import type { V1AnalystAgentContext } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";

export type DashboardChatResource = {
  kind: ResourceKind.Explore | ResourceKind.Canvas;
  name: string;
};

// The explore params that hold the visible fields. Ephemeral measures can be among the visible measures.
const VisibleFieldsParams = new Set<string>([
  ExploreStateURLParams.VisibleMeasures,
  ExploreStateURLParams.VisibleDimensions,
  ExploreStateURLParams.EphemeralMeasures,
]);

/**
 * The state of a dashboard that the chat sends to the analyst agent along with each message.
 *
 * Reads the dashboard state from its url through its own filter managers,
 * so it does not depend on the dashboard's components being mounted next to the chat.
 * Builds queries, so construct it during component initialization.
 */
export class DashboardChatContext {
  public readonly analystAgentContext: V1AnalystAgentContext;

  private readonly dashboardConfigProvider: DashboardConfigProvider;
  private readonly expressionFilterManager: ExpressionFilterManager;
  private readonly timeFilterManager: TimeFilterManager;
  private visibleFieldsParams = $state.raw(new URLSearchParams());

  public constructor(
    runtimeClient: RuntimeClient,
    public readonly resource: DashboardChatResource,
  ) {
    const isExplore = resource.kind === ResourceKind.Explore;

    this.dashboardConfigProvider = isExplore
      ? new ExploreDashboardConfigProvider(runtimeClient, resource.name)
      : new CanvasDashboardConfigProvider(runtimeClient, resource.name);
    this.expressionFilterManager = new ExpressionFilterManager(
      this.dashboardConfigProvider.metricsViewsProvider,
      this.dashboardConfigProvider.yamlConfigProvider,
      // Explore urls only carry the singular `f` param; canvas urls have one per metrics view.
      isExplore,
    );
    // Explore resolves time the way its dashboard does. See `createStateManagers`.
    this.timeFilterManager = new TimeFilterManager(
      runtimeClient,
      this.dashboardConfigProvider.metricsViewsProvider,
      this.dashboardConfigProvider.yamlConfigProvider,
      isExplore
        ? {
            allowCustomTimeRange: true,
            skipDefaultTimeRange: false,
            skipTimeGrain: false,
          }
        : {},
    );

    this.analystAgentContext = $derived.by(() => {
      const context: V1AnalystAgentContext = isExplore
        ? { explore: resource.name }
        : { canvas: resource.name };

      const { interval } = this.timeFilterManager;
      if (interval) {
        context.timeStart = interval.start.toUTC().toISO();
        context.timeEnd = interval.end.toUTC().toISO();
      }

      const filters = Object.entries(
        this.expressionFilterManager.exprByMetricsView,
      ).filter(([, expr]) => !isExpressionEmpty(expr));

      if (!isExplore) {
        if (filters.length) {
          context.wherePerMetricsView = Object.fromEntries(filters);
        }
        return context;
      }

      // An explore has a single metrics view.
      if (filters.length) context.where = filters[0][1];

      const { metricsViewsProvider } = this.dashboardConfigProvider;
      const metricsViewSpec =
        metricsViewsProvider.specs[metricsViewsProvider.metricsViewNames[0]];
      if (!metricsViewSpec) return context;
      const { partialExploreState } = convertURLSearchParamsToExploreState(
        this.visibleFieldsParams,
        metricsViewSpec,
        (this.dashboardConfigProvider as ExploreDashboardConfigProvider)
          .exploreSpec,
      );
      // Fields are only sent when some are hidden; a missing param means all are visible.
      if (
        partialExploreState.visibleDimensions?.length &&
        !partialExploreState.allDimensionsVisible
      ) {
        context.dimensions = partialExploreState.visibleDimensions;
      }
      if (
        partialExploreState.visibleMeasures?.length &&
        !partialExploreState.allMeasuresVisible
      ) {
        context.measures = partialExploreState.visibleMeasures;
      }
      return context;
    });
  }

  public setUrlParams(urlParams: URLSearchParams) {
    try {
      this.visibleFieldsParams = copySubsetParams(
        expandCompressedParams(urlParams),
        VisibleFieldsParams,
      );
    } catch {
      // The filter managers skip a url that fails to decompress too.
    }
    this.expressionFilterManager.storeSync.setUrlParams(urlParams);
    this.timeFilterManager.storeSync.setUrlParams(urlParams);
  }

  public cleanup() {
    this.expressionFilterManager.cleanup();
    this.timeFilterManager.cleanup();
    this.dashboardConfigProvider.cleanup?.();
  }
}
