<script lang="ts">
  import { page } from "$app/state";
  import ResourceError from "@rilldata/web-common/features/resources/ResourceError.svelte";
  import ListTable from "@rilldata/web-admin/components/list-table/ListTable.svelte";
  import ResourceListEmptyState from "@rilldata/web-admin/features/resources/ResourceListEmptyState.svelte";
  import ExploreIcon from "@rilldata/web-common/components/icons/ExploreIcon.svelte";
  import DelayedSpinner from "@rilldata/web-common/features/entity-management/DelayedSpinner.svelte";
  import type { V1Resource } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { renderComponent } from "tanstack-table-8-svelte-5";
  import DashboardsTableCompositeCell from "./DashboardsTableCompositeCell.svelte";
  import { useDashboards, useIsInitialBuild } from "./selectors";
  import { UrlParamsState } from "web-common/src/lib/store-utils/url-params-state.svelte.ts";
  import { getAllTagsForResources } from "@rilldata/web-common/features/resources/resource-tag-utils.ts";
  import ResizableSidebar from "@rilldata/web-common/layout/ResizableSidebar.svelte";
  import DashboardsTagSidebar from "@rilldata/web-admin/features/dashboards/listing/DashboardsTagSidebar.svelte";
  import { filterResources } from "@rilldata/web-common/features/resources/resource-filter-utils.ts";
  import {
    DashboardTableSortOptions,
    getDashboardFavouritesStore,
    RecentlyUsedDashboards,
  } from "./dashboard-favourites.ts";
  import { DebouncedRuneStore } from "@rilldata/web-common/lib/store-utils/types.svelte.ts";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { escapeHtml } from "@rilldata/web-common/lib/i18n";
  import { TableToolbar } from "@rilldata/web-common/components/table-toolbar";
  import { dedupe } from "@rilldata/web-common/lib/arrayUtils.ts";
  import { resourceTableGetRowId } from "@rilldata/web-common/features/resources/overview-utils.ts";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store.ts";

  type DashboardRow = V1Resource & { lastUsed: number };

  let {
    isEmbedded = false,
    isPreview = false,
    previewLimit = undefined,
  }: {
    isEmbedded?: boolean;
    isPreview?: boolean;
    previewLimit?: number;
  } = $props();

  const selectedTagsState = UrlParamsState.createStringArrayParam("tags");

  const searchTextStore = new DebouncedRuneStore(
    UrlParamsState.createStringParam("q"),
    500,
  );

  const sortStore = UrlParamsState.createStringParam(
    "sort",
    DashboardTableSortOptions[0].value,
  );
  let sortingOption = $derived(
    DashboardTableSortOptions.find(
      (option) => option.value === sortStore.value,
    ) ?? DashboardTableSortOptions[0],
  );

  const runtimeClient = useRuntimeClient();
  let { organization, project } = $derived(page.params);

  const dashboards = useDashboards(runtimeClient);
  let {
    data: dashboardsData,
    isLoading,
    isError,
    isSuccess,
    error,
  } = $derived($dashboards);

  let initialBuild = useIsInitialBuild(runtimeClient);
  let isBuilding = $derived($initialBuild.data === true);

  // An embed can limit the dashboards it lists to tags, and then hides the tag filter.
  // svelte-ignore state_referenced_locally
  const embedDashboardTags = isEmbedded
    ? (EmbedStore.getInstance()?.dashboardTags ?? [])
    : [];
  const hasEmbedDashboardTags = embedDashboardTags.length > 0;

  let allDashboards = $derived(
    filterResources(dashboardsData ?? [], [], "", [], embedDashboardTags),
  );
  let availableTags = $derived(getAllTagsForResources(allDashboards));
  let showTagFilter = $derived(
    !hasEmbedDashboardTags && availableTags.length > 0,
  );

  // The embed's tags replace the tags selected in the URL, such as from state a host app applies,
  // since viewers can't clear those without the tag filter.
  let filteredDashboards = $derived(
    filterResources(
      allDashboards,
      [],
      searchTextStore.value,
      [],
      hasEmbedDashboardTags ? [] : selectedTagsState.value,
    ),
  );

  let dashboardFavourites = $derived(
    getDashboardFavouritesStore(organization, project),
  );
  let recentlyUsedDashboards = $derived(
    new RecentlyUsedDashboards(organization, project),
  );

  // Favourites are keyed the same way as table rows, so pinning is a lookup.
  // Favourites without a matching row (deleted, filtered out, or not yet
  // migrated from a legacy name-only key) are simply not pinned.
  let filteredDashboardRowIds = $derived(
    new Set(filteredDashboards.map(resourceTableGetRowId)),
  );
  let pinnedDashboardRowIds = $derived(
    dedupe(
      dashboardFavourites.value.filter((f) => filteredDashboardRowIds.has(f)),
    ),
  );

  let hasMoreDashboards = $derived(
    isPreview && filteredDashboards.length > previewLimit,
  );

  let displayData = $derived(
    filteredDashboards.map(
      (r, i): DashboardRow => ({
        ...r,
        lastUsed:
          recentlyUsedDashboards.recentlyUsed.value[
            resourceTableGetRowId(r, i)
          ] ?? 0,
      }),
    ),
  );

  const columns = [
    {
      id: "composite",
      cell: ({ row }) => {
        const resource = row.original as V1Resource;
        const name = resource.meta.name.name;
        const isMetricsExplorer = !!resource?.explore;
        const title = isMetricsExplorer
          ? resource.explore.spec.displayName
          : resource.canvas.spec.displayName;
        const description = isMetricsExplorer
          ? resource.explore.spec.description
          : "";
        const refreshedOn = isMetricsExplorer
          ? resource.explore?.state?.dataRefreshedOn
          : resource.canvas?.state?.dataRefreshedOn;
        const tags = resource.meta?.tags ?? [];

        return renderComponent(DashboardsTableCompositeCell, {
          name,
          title,
          lastRefreshed: refreshedOn,
          description,
          error: resource.meta.reconcileError,
          isMetricsExplorer,
          isEmbedded,
          organization,
          project,
          tags,
          dashboardFavourites,
          recentlyUsedDashboards,
        });
      },
    },
    {
      id: "title",
      accessorFn: (row: V1Resource) => {
        const isMetricsExplorer = !!row?.explore;
        return isMetricsExplorer
          ? row.explore.spec.displayName
          : row.canvas.spec.displayName;
      },
    },
    {
      id: "name",
      accessorFn: (row: V1Resource) => row.meta.name.name,
    },
    {
      id: "lastRefreshed",
      accessorFn: (row: V1Resource) => {
        const isMetricsExplorer = !!row?.explore;
        return isMetricsExplorer
          ? row.explore?.state?.dataRefreshedOn
          : row.canvas?.state?.dataRefreshedOn;
      },
    },
    {
      id: "description",
      accessorFn: (row: V1Resource) => {
        const isMetricsExplorer = !!row?.explore;
        return isMetricsExplorer ? row.explore.spec.description : "";
      },
    },
    {
      id: "lastUsed",
      accessorFn: (row: DashboardRow) => row.lastUsed,
    },
  ];

  const columnVisibility = {
    title: false,
    name: false,
    lastRefreshed: false,
    description: false,
    lastUsed: false,
  };
</script>

{#if isLoading || isBuilding}
  <div class="m-auto mt-20">
    <DelayedSpinner isLoading={true} size="24px" />
  </div>
{:else if isError}
  <ResourceError kind="dashboard" {error} />
{:else if isSuccess}
  <div class="flex flex-col w-full gap-y-3">
    {#if !isPreview}
      <TableToolbar
        {searchTextStore}
        {sortStore}
        sortOptions={DashboardTableSortOptions}
      />
    {/if}

    <div class="flex flex-row flex-1 w-full gap-x-2 overflow-hidden">
      {#if showTagFilter && !isPreview}
        <ResizableSidebar
          id="dashboards-tag-sidebar"
          minWidth={200}
          maxWidth={500}
          defaultWidth={200}
          additionalClass="overflow-hidden border rounded-lg"
          side="right"
        >
          <DashboardsTagSidebar
            resources={allDashboards}
            searchText={searchTextStore.value}
          />
        </ResizableSidebar>
      {/if}

      <div class="flex flex-col flex-grow min-w-0">
        <ListTable
          kind="dashboard"
          data={displayData}
          {columns}
          {columnVisibility}
          sorting={[sortingOption.sort]}
          toolbar={false}
          pinnedRows={pinnedDashboardRowIds}
          maxRows={previewLimit}
          getRowId={resourceTableGetRowId}
          minWidth={400}
        >
          <svelte:fragment slot="empty">
            <!-- An embed's viewers can't see the tags it lists dashboards for, or create dashboards. -->
            {#if hasEmbedDashboardTags}
              <ResourceListEmptyState
                icon={ExploreIcon}
                message={m.dashboard_list_empty()}
              />
            {:else}
              <ResourceListEmptyState
                icon={ExploreIcon}
                message={m.dashboard_list_empty()}
              >
                <span slot="action">
                  {@html m.dashboard_list_create_to_start({
                    link: `<a href="https://docs.rilldata.com/developers/build/dashboards" target="_blank" rel="noopener noreferrer">${escapeHtml(m.dashboard_list_create())}</a>`,
                  })}
                </span>
              </ResourceListEmptyState>
            {/if}
          </svelte:fragment>
        </ListTable>

        {#if hasMoreDashboards}
          <div class="pl-4 py-1">
            <a
              href={`/${organization}/${project}/-/dashboards`}
              class="text-sm font-medium text-primary-600 hover:text-primary-700 transition-colors inline-block"
            >
              {m.dashboard_list_see_all()} →
            </a>
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
