<script lang="ts">
  import { useExplore } from "@rilldata/web-common/features/explores/selectors.ts";
  import {
    useDashboardPolicyCheck,
    useRillYamlPolicyCheck,
  } from "@rilldata/web-common/features/dashboards/granular-access-policies/useSecurityPolicyCheck.ts";
  import {
    RuntimeClient,
    useRuntimeClient,
    type JwtRefresher,
  } from "@rilldata/web-common/runtime-client/v2";
  import { getQueryServiceResolveCanvasQueryKey } from "@rilldata/web-common/runtime-client/v2/gen/query-service";
  import {
    getRuntimeServiceGetExploreQueryKey,
    getRuntimeServiceGetFileQueryKey,
  } from "@rilldata/web-common/runtime-client/v2/gen/runtime-service";
  import { useMockUsers } from "@rilldata/web-common/features/dashboards/granular-access-policies/useMockUsers.ts";
  import type { QueryKey } from "@tanstack/svelte-query";
  import {
    getResolveCanvasRequest,
    useCanvas,
  } from "@rilldata/web-common/features/canvas/selector.ts";
  import ViewAsButton from "@rilldata/web-common/features/dashboards/granular-access-policies/ViewAsButton.svelte";
  import { page } from "$app/state";
  import { createUpdateEditSessionDevJWT } from "@rilldata/web-admin/features/edit-session/updateEditSessionDevJWT.ts";
  import { selectedMockUserStore } from "@rilldata/web-common/features/dashboards/granular-access-policies/stores.ts";
  import { beforeNavigate } from "$app/navigation";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import { get } from "svelte/store";
  import { onDestroy, untrack } from "svelte";

  let {
    deploymentId,
    editSessionJwt,
    editSessionRefreshJwt,
  }: {
    deploymentId: string;
    editSessionJwt: string;
    editSessionRefreshJwt: JwtRefresher | undefined;
  } = $props();

  const runtimeClient = useRuntimeClient();

  // View As swaps the runtime client's JWT for the mock user's, who cannot read files and may not have access to the dashboard.
  // The checks below would then hide View As or empty its menu while it is active, so they run as the user.
  const userRuntimeClient = new RuntimeClient({
    host: runtimeClient.host,
    instanceId: runtimeClient.instanceId,
    jwt: untrack(() => editSessionJwt),
    authContext: "user",
  });
  $effect(() => {
    userRuntimeClient.updateJwt(editSessionJwt, "user");
    userRuntimeClient.setJwtRefresher(editSessionRefreshJwt);
  });
  onDestroy(() => userRuntimeClient.dispose());

  // Keeps the user's responses apart from the mock user's in the cache,
  // while invalidations, which match on the key prefix, still refetch them
  function asUserQueryKey(queryKey: QueryKey): QueryKey {
    return [...queryKey, "user"];
  }
  function userFileQueryKey(path: string): QueryKey {
    return asUserQueryKey(
      getRuntimeServiceGetFileQueryKey(runtimeClient.instanceId, { path }),
    );
  }

  let onExplorePreview = $derived(
    !!page.route.id?.startsWith(
      "/[organization]/[project]/-/edit/(viz)/explore",
    ),
  );
  let onCanvasPreview = $derived(
    !!page.route.id?.startsWith(
      "/[organization]/[project]/-/edit/(viz)/canvas",
    ),
  );
  let dashboardName = $derived(page.params.name ?? "");

  // If explore, check explore yaml or its metrics view has security rules
  let exploreQuery = $derived(
    useExplore(userRuntimeClient, dashboardName, {
      enabled: onExplorePreview,
      queryKey: asUserQueryKey(
        getRuntimeServiceGetExploreQueryKey(runtimeClient.instanceId, {
          name: dashboardName,
        }),
      ),
    }),
  );
  let exploreFilePath = $derived(
    $exploreQuery.data?.explore?.meta?.filePaths?.[0] ?? "",
  );
  let metricsViewFilePath = $derived(
    $exploreQuery.data?.metricsView?.meta?.filePaths?.[0] ?? "",
  );
  let explorePolicyCheck = $derived(
    useDashboardPolicyCheck(
      userRuntimeClient,
      exploreFilePath,
      userFileQueryKey(exploreFilePath),
    ),
  );
  let metricsPolicyCheck = $derived(
    useDashboardPolicyCheck(
      userRuntimeClient,
      metricsViewFilePath,
      userFileQueryKey(metricsViewFilePath),
    ),
  );

  // Else if canvas, check canvas yaml or its metrics views have security rules
  let canvasQuery = $derived(
    useCanvas(userRuntimeClient, dashboardName, {
      enabled: onCanvasPreview,
      queryKey: asUserQueryKey(
        getQueryServiceResolveCanvasQueryKey(
          runtimeClient.instanceId,
          getResolveCanvasRequest(dashboardName, false),
        ),
      ),
    }),
  );
  let canvasFilePath = $derived($canvasQuery.data?.filePath ?? "");
  let canvasPolicyCheck = $derived(
    useDashboardPolicyCheck(
      userRuntimeClient,
      canvasFilePath,
      userFileQueryKey(canvasFilePath),
    ),
  );
  // Check if any metrics view referenced by this canvas has security rules
  let referencedMetricsViewsHavePolicy = $derived(
    Object.values($canvasQuery.data?.metricsViews ?? {}).some(
      (mv) => (mv?.state?.validSpec?.securityRules?.length ?? 0) > 0,
    ),
  );

  // Check rill yaml for direct policy
  let rillYamlPolicyCheck = $derived(
    useRillYamlPolicyCheck(userRuntimeClient, userFileQueryKey("/rill.yaml")),
  );
  let mockUsersQuery = $derived(
    useMockUsers(userRuntimeClient, userFileQueryKey("/rill.yaml")),
  );

  let hasSecurityPolicy = $derived(
    $explorePolicyCheck.data ||
      $metricsPolicyCheck.data ||
      $canvasPolicyCheck.data ||
      $rillYamlPolicyCheck.data ||
      referencedMetricsViewsHavePolicy,
  );
  // Keeps the "Viewing as" chip while a mock user is selected,
  // so removing the last policy does not take away the control that clears View As
  let showViewAs = $derived(
    (onExplorePreview || onCanvasPreview) &&
      (hasSecurityPolicy || !!$selectedMockUserStore),
  );

  let devJWTUpdater = $derived(
    createUpdateEditSessionDevJWT(deploymentId, editSessionJwt),
  );

  // Reset mocked user when navigated to a different dashboard
  beforeNavigate(({ to, from }) => {
    if (!from?.params) return;

    if (
      from.params.name !== to?.params?.name &&
      get(selectedMockUserStore) !== null
    ) {
      devJWTUpdater(queryClient, runtimeClient, null).catch(console.error);
    }
  });
</script>

{#if showViewAs}
  <ViewAsButton {devJWTUpdater} {mockUsersQuery} />
{/if}
