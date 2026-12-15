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
  import { DashboardStateSync } from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateSync";
  import { useExploreState } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
  import DashboardLoading from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardLoading.svelte";
  import { isUrlTooLong } from "@rilldata/web-common/features/dashboards/url-state/url-length-limits";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import {
    extractErrorMessage,
    extractErrorStatusCode,
  } from "@rilldata/web-common/lib/errors";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { onDestroy } from "svelte";
  import { toStore } from "svelte/store";
  import { clearExploreSessionStore } from "@rilldata/web-common/features/dashboards/state-managers/loaders/explore-web-view-store.ts";
  import { getStateManagers } from "@rilldata/web-common/features/dashboards/state-managers/state-managers.ts";

  export let exploreName: string;
  export let storageNamespacePrefix: string | undefined = undefined;
  export let bookmarkUrlParams:
    | CompoundQueryResult<URLSearchParams | null>
    | undefined = undefined;
  export let disableMostRecentDashboardState: boolean = false;
  export let disableInitSessionDashboardState: boolean = false;
  // Called when the dashboard has loaded, or has failed to load; can be called more than once.
  // Once loaded, url changes are applied to the dashboard.
  export let onLoad: () => void = () => {};

  const client = useRuntimeClient();

  const StateManagers = getStateManagers();
  const {
    expressionFilterManager,
    timeFilterManager,
    dashboardConfigProvider,
  } = StateManagers;
  // The filter managers need the specs before the dashboard can init. See DashboardStateSync.
  const specsError = toStore(
    () => dashboardConfigProvider.metricsViewsProvider.specsError,
  );

  $: exploreStore = useExploreState(exploreName);

  $: dataLoader = new DashboardStateDataLoader(
    client,
    exploreName,
    storageNamespacePrefix,
    bookmarkUrlParams,
    disableMostRecentDashboardState,
    disableInitSessionDashboardState,
  );

  let stateSync: DashboardStateSync | undefined;
  $: if (dataLoader) {
    stateSync?.teardown();
    stateSync = new DashboardStateSync(
      exploreName,
      storageNamespacePrefix,
      dataLoader,
      expressionFilterManager,
      timeFilterManager,
      handleInitialized,
    );
  }

  let initExploreUrlParams:
    | CompoundQueryResult<URLSearchParams | undefined>
    | undefined;
  $: if (dataLoader) ({ initExploreUrlParams } = dataLoader);

  let error: Error | null;
  let isLoading: boolean;
  $: if (initExploreUrlParams) {
    ({ isLoading, error } = $initExploreUrlParams as {
      isLoading: boolean;
      error: Error | null;
    });
  }
  // A failure to load the specs only matters until the dashboard has loaded.
  $: loadError = error ?? ($exploreStore ? null : $specsError);
  $: if (loadError) onLoad();

  $: showUrlWarning = isUrlTooLong($page.url);
  $: if (showUrlWarning) {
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

  afterNavigate(({ from, to, type }) => {
    if (!from?.url || !to?.url || !stateSync) return;

    void stateSync.handleURLChange(to.url.searchParams, type);
  });

  onNavigate(({ from, to }) => {
    const changedDashboard =
      !from ||
      !to ||
      from.params?.dashboard !== to.params?.dashboard ||
      from.params?.name !== to.params?.name;
    // Clear out any dashboard banners
    // Note: we still have this on top of the above reactive statement to handle cases where navigation is to a non-dashboard route.
    if (changedDashboard) {
      eventBus.emit("remove-banner", ExploreUrlLimitWarningBannerID);
      if (disableInitSessionDashboardState) {
        clearExploreSessionStore(exploreName, storageNamespacePrefix);
      }
    }
  });

  onDestroy(() => {
    stateSync?.teardown();
  });

  // Wraps onLoad so the reactive statement creating the sync does not depend on it.
  function handleInitialized() {
    onLoad();
  }
</script>

{#if isLoading}
  <DashboardLoading {isLoading} />
{:else if loadError}
  <ErrorPage
    statusCode={extractErrorStatusCode(loadError)}
    header="Failed to load dashboard"
    detail={extractErrorMessage(loadError)}
  />
{:else if $exploreStore}
  <slot />
{:else}
  <!-- Waiting for the filter managers to get the specs. -->
  <DashboardLoading isLoading />
{/if}
