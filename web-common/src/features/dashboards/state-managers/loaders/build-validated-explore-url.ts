import { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import { ExploreDashboardConfigProvider } from "@rilldata/web-common/features/dashboards/providers/DashboardConfigProvider.svelte.ts";
import { getRillDefaultExploreState } from "@rilldata/web-common/features/dashboards/stores/get-rill-default-explore-state";
import { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import {
  cleanEmbedUrlParams,
  cleanUrlParams,
} from "@rilldata/web-common/features/dashboards/url-state/clean-url-params";
import { convertURLSearchParamsToFullExploreState } from "@rilldata/web-common/features/dashboards/url-state/convert-url-params-to-full-explore-state";
import {
  convertPartialExploreStateToUrlParams,
  maybeCompressUrlParams,
} from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { normalizeExploreUrlParams } from "@rilldata/web-common/features/dashboards/url-state/merge-explore-url-params";
import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  getRuntimeServiceGetExploreQueryOptions,
  getRuntimeServiceListResourcesQueryOptions,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";

export type ValidatedExploreUrl = {
  // The cleaned and canonicalized url params for the given state.
  // Invalid params are dropped, so this is always safe to apply even when `errors` is non-empty.
  url: URLSearchParams;
  errors: Error[];
};

/**
 * Converts a set of url params into the canonical explore url, collecting any validation errors.
 *
 * The returned url matches what the dashboard would end up on, so that applying it does not change it again.
 * The filter and time params go through an `ExpressionFilterManager` and a `TimeFilterManager`, like the live dashboard,
 * including the corrections made once the time range resolves.
 * The rest of the params are validated against the explore and metrics view specs,
 * back-filled with rill opinionated defaults, and converted back to url params with defaults removed.
 *
 * Unlike DashboardStateSync.handleURLChange it does not mutate the explore store, touch session storage or navigate.
 * It also intentionally skips the session storage, most recent and bookmark sources so that the
 * resulting url is determined solely by the provided params (plus rill defaults), not the viewer's
 * local state.
 *
 * Errors are returned rather than thrown; the caller decides whether to apply the url regardless.
 */
export async function buildValidatedExploreUrl(
  client: RuntimeClient,
  exploreName: string,
  searchParams: URLSearchParams,
  currentUrl: URL,
): Promise<ValidatedExploreUrl> {
  const exploreResp = await queryClient.fetchQuery(
    getRuntimeServiceGetExploreQueryOptions(client, { name: exploreName }),
  );
  const metricsViewSpec =
    exploreResp.metricsView?.metricsView?.state?.validSpec ?? {};
  const exploreSpec = exploreResp.explore?.explore?.state?.validSpec ?? {};
  if (!exploreSpec.metricsView) {
    return {
      url: new URLSearchParams(),
      errors: [new Error(`Explore "${exploreName}" is not valid.`)],
    };
  }

  // The managers wait for the metrics view spec from ListResources.
  // Fetched here so that a failed request rejects and a missing spec returns an error, instead of waiting forever.
  const resourcesResp = await queryClient.fetchQuery(
    getRuntimeServiceListResourcesQueryOptions(client, {}),
  );
  const metricsViewName = (
    exploreResp.metricsView?.meta?.name?.name ?? exploreSpec.metricsView
  ).toLowerCase();
  const hasValidMetricsView = resourcesResp.resources?.some(
    (resource) =>
      resource.meta?.name?.kind === ResourceKind.MetricsView &&
      resource.meta.name.name?.toLowerCase() === metricsViewName &&
      !!resource.metricsView?.state?.validSpec,
  );
  if (!hasValidMetricsView) {
    return {
      url: new URLSearchParams(),
      errors: [
        new Error(`Metrics view "${exploreSpec.metricsView}" is not valid.`),
      ],
    };
  }

  let urlParams: URLSearchParams;
  try {
    urlParams = normalizeExploreUrlParams(cleanEmbedUrlParams(searchParams));
  } catch (e) {
    // A compressed state that does not decompress.
    return {
      url: new URLSearchParams(),
      errors: [new Error("Selected state is invalid: " + (e as Error).message)],
    };
  }
  const filterAndTime = await resolveFilterAndTimeParams(
    client,
    exploreName,
    urlParams,
  );

  // The managers own the filter and time params, so the parser reads their output rather than the given params.
  // This keeps their errors from being reported twice,
  // and the rest of the state follows their corrections, e.g. a delta sort needs the comparison.
  const parserParams = new URLSearchParams(urlParams);
  filterAndTime.paramKeys.forEach((key) => parserParams.delete(key));
  filterAndTime.params.forEach((value, key) => parserParams.set(key, value));

  // Rill opinionated defaults back-fill fields not present in the url,
  // so that they resolve to a complete, valid state.
  const rillDefaultExploreState = getRillDefaultExploreState(
    metricsViewSpec,
    exploreSpec,
    filterAndTime.timeRangeSummary,
  );
  const { exploreState, errors } = convertURLSearchParamsToFullExploreState(
    parserParams,
    metricsViewSpec,
    exploreSpec,
    rillDefaultExploreState,
  );

  const stateParams = convertPartialExploreStateToUrlParams(
    exploreSpec,
    metricsViewSpec,
    exploreState,
    undefined,
    filterAndTime.params,
  );
  const defaultParams = convertPartialExploreStateToUrlParams(
    exploreSpec,
    metricsViewSpec,
    rillDefaultExploreState,
    undefined,
    filterAndTime.defaultParams,
  );
  const url = maybeCompressUrlParams(
    cleanUrlParams(stateParams, defaultParams),
    currentUrl,
  );

  return { url, errors: [...filterAndTime.errors, ...errors] };
}

/**
 * Runs the filter and time params through new managers for the explore, the way the live dashboard applies them.
 * Returns the params the managers write back once the time range has resolved, the params for no url params,
 * and the errors for the params they dropped or corrected.
 *
 * TODO: share the providers with the live dashboard instead of building new ones.
 */
async function resolveFilterAndTimeParams(
  client: RuntimeClient,
  exploreName: string,
  urlParams: URLSearchParams,
) {
  const dashboardConfigProvider = new ExploreDashboardConfigProvider(
    client,
    exploreName,
  );
  const { metricsViewsProvider, yamlConfigProvider } = dashboardConfigProvider;
  // Configured the same way as the live explore dashboard, see `createStateManagers`.
  const expressionFilterManager = new ExpressionFilterManager(
    metricsViewsProvider,
    yamlConfigProvider,
    true,
  );
  const timeFilterManager = new TimeFilterManager(
    client,
    metricsViewsProvider,
    yamlConfigProvider,
    {
      allowCustomTimeRange: true,
      skipDefaultTimeRange: false,
      skipTimeGrain: false,
    },
  );

  try {
    // The managers queue params until the specs and time range summaries load.
    if (!metricsViewsProvider.ready) {
      await new Promise<void>((resolve) => {
        const unsub = metricsViewsProvider.on("time-specs-loaded", () => {
          unsub();
          resolve();
        });
      });
    }

    const errors = [
      ...expressionFilterManager.storeSync.setUrlParams(urlParams),
      ...timeFilterManager.storeSync.setUrlParams(urlParams),
      ...(await timeFilterManager.resolveIntervals()),
    ];
    // Time params first, in the order `convertPartialExploreStateToUrlParams` writes them.
    const params = new URLSearchParams();
    timeFilterManager.applyFilterToParams(params);
    expressionFilterManager.applyFilterToParams(params);

    expressionFilterManager.storeSync.setUrlParams(new URLSearchParams());
    timeFilterManager.storeSync.setUrlParams(new URLSearchParams());
    const defaultParams = new URLSearchParams();
    timeFilterManager.applyFilterToParams(defaultParams);
    expressionFilterManager.applyFilterToParams(defaultParams);

    return {
      params,
      defaultParams,
      paramKeys: new Set([
        ...expressionFilterManager.paramKeys,
        ...timeFilterManager.paramKeys,
      ]),
      timeRangeSummary: metricsViewsProvider.timeRangeSummary,
      errors,
    };
  } finally {
    expressionFilterManager.cleanup();
    timeFilterManager.cleanup();
    dashboardConfigProvider.cleanup?.();
  }
}
