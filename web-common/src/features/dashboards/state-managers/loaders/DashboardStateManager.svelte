<script lang="ts">
  import { afterNavigate, onNavigate } from "$app/navigation";
  import { page } from "$app/stores";
  import {
    ExploreUrlLimitWarningBannerID,
    ExploreUrlLimitWarningBannerPriority,
  } from "@rilldata/web-common/components/banner/constants";
  import ErrorPage from "@rilldata/web-common/components/ErrorPage.svelte";
  import type { CompoundQueryResult } from "@rilldata/web-common/features/compound-query-result";
  import { DashboardStateDataLoader } from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateDataLoader";
  import { DashboardStateSync } from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateSync.svelte.ts";
  import { useExploreState } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
  import DashboardLoading from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardLoading.svelte";
  import { isUrlTooLong } from "@rilldata/web-common/features/dashboards/url-state/url-length-limits";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import {
    extractErrorMessage,
    extractErrorStatusCode,
  } from "@rilldata/web-common/lib/errors";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { type Snippet, untrack } from "svelte";
  import { clearExploreSessionStore } from "@rilldata/web-common/features/dashboards/state-managers/loaders/explore-web-view-store.ts";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers.ts";

  let {
    exploreName,
    storageNamespacePrefix = undefined,
    bookmarkUrlParams = undefined,
    disableMostRecentDashboardState = false,
    disableInitSessionDashboardState = false,
    onLoad = () => {},
    children,
  }: {
    exploreName: string;
    storageNamespacePrefix?: string;
    bookmarkUrlParams?: CompoundQueryResult<URLSearchParams | null>;
    disableMostRecentDashboardState?: boolean;
    disableInitSessionDashboardState?: boolean;
    // Called when the dashboard has loaded, or has failed to load; can be called more than once.
    // Once loaded, url changes are applied to the dashboard.
    onLoad?: () => void;
    children?: Snippet;
  } = $props();

  const client = useRuntimeClient();

  const StateManagers = getStateManagers();
  const {
    expressionFilterManager,
    timeFilterManager,
    dashboardConfigProvider,
  } = StateManagers;

  let exploreStore = $derived(useExploreState(exploreName));

  let dataLoader = $derived(
    new DashboardStateDataLoader(
      client,
      exploreName,
      storageNamespacePrefix,
      bookmarkUrlParams,
      disableMostRecentDashboardState,
      disableInitSessionDashboardState,
    ),
  );

  let stateSync = $state.raw<DashboardStateSync | undefined>();
  // Not a `$derived`: creating the sync can initialize the dashboard, which updates the filter managers.
  // Runs before the children render, since they get the sync from the context.
  $effect.pre(() => {
    const args = [
      exploreName,
      storageNamespacePrefix,
      dataLoader,
      expressionFilterManager,
      timeFilterManager,
    ] as const;
    const newStateSync = untrack(() => new DashboardStateSync(...args));
    stateSync = newStateSync;
    return () => newStateSync.teardown();
  });

  // The explore store outlives this component and can hold the state of a previous visit,
  // so the dashboard is only shown once the state for this visit is applied.
  let initialized = $derived(stateSync?.initialized ?? false);

  let initReady = $derived(dataLoader.initReady);
  let isLoading = $derived($initReady.isLoading);
  // The filter managers need the specs before the dashboard can init, see DashboardStateSync.
  // A failure to load them only matters until the dashboard has loaded.
  let loadError = $derived(
    $initReady.error ??
      (initialized
        ? null
        : dashboardConfigProvider.metricsViewsProvider.specsError),
  );
  $effect(() => {
    if (initialized || loadError) untrack(() => onLoad());
  });

  let showUrlWarning = $derived(isUrlTooLong($page.url));
  $effect(() => {
    if (showUrlWarning) {
      eventBus.emit("add-banner", {
        id: ExploreUrlLimitWarningBannerID,
        priority: ExploreUrlLimitWarningBannerPriority,
        message: {
          type: "warning",
          message:
            "URL is too long. Some features like export will not work. Please remove some filters.",
          iconType: "alert",
        },
      });
    } else {
      eventBus.emit("remove-banner", ExploreUrlLimitWarningBannerID);
    }
  });

  afterNavigate(({ from, to, type }) => {
    if (!from?.url || !to?.url || !stateSync) return;
    // Opening the dashboard is a fresh visit for init, even through the back button.
    if (!stateSync.initialized && from.url.pathname !== to.url.pathname) return;

    void stateSync.handleURLChange(to.url.searchParams, type);
  });

  onNavigate(({ from, to }) => {
    const changedDashboard =
      !from ||
      !to ||
      from.params?.dashboard !== to.params?.dashboard ||
      from.params?.name !== to.params?.name;
    // Clear out any dashboard banners
    // Note: we still have this on top of the above effect to handle cases where navigation is to a non-dashboard route.
    if (changedDashboard) {
      eventBus.emit("remove-banner", ExploreUrlLimitWarningBannerID);
      if (disableInitSessionDashboardState) {
        clearExploreSessionStore(exploreName, storageNamespacePrefix);
      }
    }
  });
</script>

{#if isLoading}
  <DashboardLoading {isLoading} />
{:else if loadError}
  <ErrorPage
    statusCode={extractErrorStatusCode(loadError)}
    header="Failed to load dashboard"
    detail={extractErrorMessage(loadError)}
  />
{:else if initialized && $exploreStore}
  {@render children?.()}
{:else}
  <!-- Waiting for the filter managers to get the specs. -->
  <DashboardLoading isLoading />
{/if}
