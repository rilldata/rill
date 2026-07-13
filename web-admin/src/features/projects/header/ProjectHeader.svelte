<script lang="ts">
  import { page } from "$app/stores";
  import CanvasBookmarks from "web-admin/src/features/bookmarks/CanvasBookmarks.svelte";
  import ExploreBookmarks from "web-admin/src/features/bookmarks/ExploreBookmarks.svelte";
  import { extractBranchFromPath } from "web-admin/src/features/branches/branch-utils";
  import ShareDashboardPopover from "web-admin/src/features/dashboards/share/ShareDashboardPopover.svelte";
  import EditActions from "web-admin/src/features/edit-session/EditActions.svelte";
  import EditButton from "web-admin/src/features/edit-session/EditButton.svelte";
  import ShareProjectPopover from "web-admin/src/features/projects/user-management/ShareProjectPopover.svelte";
  import Breadcrumbs from "web-common/src/components/navigation/breadcrumbs/Breadcrumbs.svelte";
  import type {
    BreadcrumbItemDropdownProps,
    PathOption,
  } from "web-common/src/components/navigation/breadcrumbs/types";
  import { ResourceKind } from "web-common/src/features/entity-management/resource-selectors";
  import { useCanvas } from "web-common/src/features/canvas/selector";
  import ChatToggle from "web-common/src/features/chat/layouts/sidebar/ChatToggle.svelte";
  import {
    dashboardChatActions,
    dashboardChatOpen,
    developerChatActions,
    developerChatOpen,
  } from "web-common/src/features/chat/layouts/sidebar/sidebar-store";
  import GlobalDimensionSearch from "web-common/src/features/dashboards/dimension-search/GlobalDimensionSearch.svelte";
  import StateManagersProvider from "web-common/src/features/dashboards/state-managers/StateManagersProvider.svelte";
  import { useExplore } from "web-common/src/features/explores/selectors";
  import { featureFlags } from "web-common/src/features/feature-flags";
  import Header from "web-common/src/layout/header/Header.svelte";
  import HeaderLogo from "web-common/src/layout/header/HeaderLogo.svelte";
  import { useRuntimeClient } from "web-common/src/runtime-client/v2";
  import type { V1ProjectPermissions } from "../../../client";
  import { createAdminServiceGetCurrentUser } from "../../../client";
  import ViewAsUserChip from "../../view-as-user/ViewAsUserChip.svelte";
  import { viewAsUserStore } from "../../view-as-user/viewAsUserStore";
  import CreateAlert from "../../alerts/CreateAlert.svelte";
  import { useAlerts } from "../../alerts/selectors";
  import { useDashboards } from "../../dashboards/listing/selectors";
  import AvatarButton from "../../authentication/AvatarButton.svelte";
  import SignIn from "../../authentication/SignIn.svelte";
  import LastRefreshedDate from "../../dashboards/listing/LastRefreshedDate.svelte";
  import {
    useBreadcrumbOrgPaths,
    useBreadcrumbProjectPaths,
  } from "../../navigation/breadcrumb-selectors";
  import {
    isCanvasDashboardPage,
    isEditDashboardPreviewPage,
    isMetricsExplorerPage,
    isPersonalFilePage,
    isProjectPage,
    isPublicURLPage,
  } from "../../navigation/nav-utils";
  import PageTitle from "../../public-urls/PageTitle.svelte";
  import { useReports } from "../../scheduled-reports/selectors";
  import SharePersonalFile from "web-admin/src/features/personal-files/SharePersonalFile.svelte";
  import VisualizationsBreadcrumbDropdown from "./VisualizationsBreadcrumbDropdown.svelte";
  import { resourceKey } from "@rilldata/web-common/features/resources/overview-utils.ts";
  import { migrateLegacyDashboardStores } from "../../dashboards/listing/dashboard-favourites.ts";
  import EditSessionViewAs from "@rilldata/web-admin/features/edit-session/EditSessionViewAs.svelte";

  export let organization: string;
  export let project: string;
  export let projectPermissions: V1ProjectPermissions;
  export let manageOrgAdmins: boolean;
  export let manageOrgMembers: boolean;
  export let readOrgMembers: boolean;
  export let readProjects: boolean;
  export let primaryBranch: string | undefined = undefined;
  export let planDisplayName: string | undefined;
  export let organizationLogoUrl: string | undefined;
  export let editContext: boolean = false;
  export let editSessionDeploymentId: string | undefined = undefined;
  export let editSessionJwt: string | undefined = undefined;

  const user = createAdminServiceGetCurrentUser();
  const runtimeClient = useRuntimeClient();
  const {
    alerts: alertsFlag,
    cloudEditing,
    developerChat,
    dimensionSearch,
    dashboardChat,
    stickyDashboardState,
  } = featureFlags;

  $: ({
    params: { dashboard, alert, report, name },
  } = $page);

  $: onAlertPage = !!alert;
  $: onReportPage = !!report;
  $: onProjectPage = isProjectPage($page);
  $: onMetricsExplorerPage = isMetricsExplorerPage($page);
  $: onCanvasDashboardPage = isCanvasDashboardPage($page);
  $: onPersonalFilePage = isPersonalFilePage($page);
  $: onPublicURLPage = isPublicURLPage($page);

  $: onEditDashboardPreview = isEditDashboardPreviewPage($page);

  $: activeBranch = extractBranchFromPath($page.url.pathname);

  $: loggedIn = !!$user.data?.user;
  $: rillLogoHref = !loggedIn ? "https://www.rilldata.com" : "/";

  $: orgPathsQuery = useBreadcrumbOrgPaths(
    loggedIn,
    organization,
    planDisplayName,
  );
  $: projectPathsQuery = useBreadcrumbProjectPaths(organization, readProjects);
  $: visualizationsQuery = useDashboards(runtimeClient);
  $: alertsQuery = useAlerts(runtimeClient, onAlertPage);
  $: reportsQuery = useReports(runtimeClient, onReportPage);

  $: visualizations = $visualizationsQuery.data ?? [];

  // The header is mounted on every project page, so migrate the per-project
  // favourites and recently-used stores here rather than in each consumer.
  $: if ($visualizationsQuery.isSuccess)
    migrateLegacyDashboardStores(organization, project, visualizations);
  $: alerts = $alertsQuery.data?.resources ?? [];
  $: reports = $reportsQuery.data?.resources ?? [];

  $: visualizationPaths = {
    options: [...visualizations]
      .sort((a, b) => {
        const aIsCanvas = !!a?.canvas;
        const bIsCanvas = !!b?.canvas;
        if (aIsCanvas !== bIsCanvas) return aIsCanvas ? -1 : 1;
        const aName = a.meta.name.name;
        const bName = b.meta.name.name;
        return aName.localeCompare(bName);
      })
      .reduce((map, resource) => {
        const name = resource.meta?.name?.name ?? "";
        const isMetricsExplorer = !!resource?.explore;
        const resourceKind = isMetricsExplorer
          ? ResourceKind.Explore
          : ResourceKind.Canvas;
        // Keyed by kind as well as name: an explore and a canvas may share a name.
        return map.set(resourceKey(resourceKind, name), {
          label:
            (isMetricsExplorer
              ? resource?.explore?.spec?.displayName
              : resource?.canvas?.spec?.displayName) || name,
          section: isMetricsExplorer ? "explore" : "canvas",
          resourceKind,
          param: name.toLowerCase(),
        });
      }, new Map<string, PathOption>()),
    currentId: dashboard
      ? resourceKey(
          onCanvasDashboardPage ? ResourceKind.Canvas : ResourceKind.Explore,
          dashboard,
        )
      : undefined,
    carryOverSearchParams: $stickyDashboardState,
    content: visualizationsDropdown,
  };

  $: alertPaths = {
    options: alerts.reduce((map, alert) => {
      const name = alert.meta.name.name;
      return map.set(name.toLowerCase(), {
        label: alert.alert.spec.displayName || name,
        section: "-/alerts",
      });
    }, new Map<string, PathOption>()),
  };

  $: reportPaths = {
    options: reports.reduce((map, report) => {
      const name = report.meta.name.name;
      return map.set(name.toLowerCase(), {
        label: report.report.spec.displayName || name,
        section: "-/reports",
      });
    }, new Map<string, PathOption>()),
  };

  $: pathParts = [
    { options: $orgPathsQuery.data ?? new Map() },
    { options: $projectPathsQuery.data ?? new Map() },
    visualizationPaths,
    report ? reportPaths : alert ? alertPaths : null,
  ];

  $: exploreQuery = useExplore(runtimeClient, dashboard, {
    enabled:
      !!runtimeClient.instanceId && !!dashboard && !!onMetricsExplorerPage,
  });
  $: exploreSpec = $exploreQuery.data?.explore?.explore?.state?.validSpec;
  $: isDashboardValid = !!exploreSpec;
  $: hasUserAccess = $user.isSuccess && $user.data.user && !onPublicURLPage;

  $: canvasQuery = useCanvas(runtimeClient, dashboard, {
    enabled:
      !!runtimeClient.instanceId &&
      !!dashboard &&
      !!onCanvasDashboardPage &&
      !!onPublicURLPage,
  });

  // Public URL pages without a dashboard (e.g. a shared AI conversation) render no title.
  $: publicURLDashboardTitle =
    (onCanvasDashboardPage
      ? $canvasQuery.data?.canvas?.displayName || dashboard
      : $exploreQuery.data?.explore?.explore?.state?.validSpec?.displayName ||
        dashboard) ?? "";

  $: currentPath = [organization, project, dashboard, report || alert];
</script>

{#snippet visualizationsDropdown(props: BreadcrumbItemDropdownProps)}
  <VisualizationsBreadcrumbDropdown {...props} />
{/snippet}

<Header borderBottom={!onProjectPage}>
  <HeaderLogo href={rillLogoHref} logoUrl={organizationLogoUrl} />
  {#if onPublicURLPage}
    <PageTitle title={publicURLDashboardTitle} />
  {:else if organization}
    <Breadcrumbs {pathParts} {currentPath}>
      <svelte:fragment slot="after-project">
        {#if editContext && activeBranch}
          <li class="flex items-center mr-2">
            <span
              class="inline-block truncate max-w-[200px] px-2 py-0 rounded-2xl border bg-primary-50 border-primary-200 text-primary-800"
              title={activeBranch}
            >
              {activeBranch}
            </span>
          </li>
        {/if}
      </svelte:fragment>
    </Breadcrumbs>
  {/if}

  <!-- max-w-full bounds the cluster so its flex-wrap can engage on narrow
       viewports (a bare shrink-0 leaves the width unbounded and the row
       never wraps); from sm up it keeps to one row as before. grow works
       around WebKit sizing a wrapping flex item below its single-line
       max-content (the row wrapped despite free space); with justify-end
       the extra width is invisible. -->
  <div
    class="flex flex-wrap justify-end gap-y-1 gap-x-2 items-center ml-auto grow max-w-full sm:shrink-0"
  >
    {#if editContext}
      {#if editSessionDeploymentId && editSessionJwt}
        <EditSessionViewAs
          deploymentId={editSessionDeploymentId}
          {editSessionJwt}
        />
      {/if}
      {#if $developerChat && !onEditDashboardPreview}
        <ChatToggle open={developerChatOpen} actions={developerChatActions} />
      {/if}
      {#if $dashboardChat && onEditDashboardPreview}
        <ChatToggle open={dashboardChatOpen} actions={dashboardChatActions} />
      {/if}
      <EditActions {organization} {project} {primaryBranch} />
    {:else}
      {#if $viewAsUserStore}
        <ViewAsUserChip />
      {/if}
      {#if $cloudEditing && onProjectPage && projectPermissions.manageDev}
        <EditButton {organization} {project} {activeBranch} {primaryBranch} />
      {/if}
      {#if onProjectPage && projectPermissions.manageProjectMembers && !onPersonalFilePage}
        <ShareProjectPopover
          {organization}
          {project}
          manageProject={!!projectPermissions.manageProject}
          manageProjectAdmins={projectPermissions.manageProjectAdmins}
          {manageOrgAdmins}
          {manageOrgMembers}
          {readOrgMembers}
        />
      {/if}
    {/if}

    {#if onMetricsExplorerPage && isDashboardValid}
      {#if exploreSpec}
        {#key dashboard}
          <StateManagersProvider
            metricsViewName={exploreSpec.metricsView}
            exploreName={dashboard}
            let:ready
          >
            <LastRefreshedDate {dashboard} />
            {#if $cloudEditing && (onMetricsExplorerPage || onCanvasDashboardPage) && projectPermissions.manageDev}
              <EditButton
                {organization}
                {project}
                {activeBranch}
                {primaryBranch}
              />
            {/if}
            {#if $dimensionSearch && ready}
              <GlobalDimensionSearch />
            {/if}
            {#if $dashboardChat && !onPublicURLPage && !editContext}
              <ChatToggle
                open={dashboardChatOpen}
                actions={dashboardChatActions}
              />
            {/if}
            {#if hasUserAccess}
              <ExploreBookmarks
                {organization}
                {project}
                exploreName={dashboard}
              />
              {#if $alertsFlag}
                <CreateAlert />
              {/if}
              <ShareDashboardPopover
                createMagicAuthTokens={projectPermissions.createMagicAuthTokens}
              />
            {/if}
          </StateManagersProvider>
        {/key}
      {/if}
    {/if}

    {#if onCanvasDashboardPage}
      {#if $cloudEditing && projectPermissions.manageDev}
        <EditButton {organization} {project} {activeBranch} {primaryBranch} />
      {/if}
      {#if $dashboardChat && !onPublicURLPage && !editContext}
        <ChatToggle open={dashboardChatOpen} actions={dashboardChatActions} />
      {/if}
      {#if hasUserAccess}
        <CanvasBookmarks {organization} {project} canvasName={dashboard} />
        <ShareDashboardPopover
          createMagicAuthTokens={projectPermissions.createMagicAuthTokens}
          canvasName={dashboard}
          instanceId={runtimeClient.instanceId}
        />
      {/if}
    {/if}

    {#if onPersonalFilePage}
      <SharePersonalFile {organization} {project} {name} />
    {/if}

    {#if $user.isSuccess}
      {#if $user.data?.user}
        <AvatarButton {projectPermissions} />
      {:else}
        <SignIn />
      {/if}
    {/if}
  </div>
</Header>
