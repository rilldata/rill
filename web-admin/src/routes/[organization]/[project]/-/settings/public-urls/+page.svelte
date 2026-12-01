<script lang="ts">
  import { page } from "$app/stores";
  import {
    createAdminServiceGetOrganization,
    createAdminServiceListMagicAuthTokensInfinite,
    createAdminServiceRevokeMagicAuthToken,
    getAdminServiceListMagicAuthTokensQueryKey,
  } from "@rilldata/web-admin/client";
  import { useDashboards } from "@rilldata/web-admin/features/dashboards/listing/selectors";
  import PublicURLsResourceTable from "@rilldata/web-admin/features/public-urls/PublicURLsResourceTable.svelte";
  import Callout from "@rilldata/web-common/components/callout/Callout.svelte";
  import RadixLarge from "@rilldata/web-common/components/typography/RadixLarge.svelte";
  import DelayedSpinner from "@rilldata/web-common/features/entity-management/DelayedSpinner.svelte";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useQueryClient } from "@tanstack/svelte-query";

  const runtimeClient = useRuntimeClient();
  $: organization = $page.params.organization;
  $: project = $page.params.project;

  const PAGE_SIZE = 50;

  $: orgQuery = createAdminServiceGetOrganization(organization);
  $: publicURLsDisabled = !!$orgQuery.data?.organization?.disablePublicUrls;

  $: magicAuthTokensInfiniteQuery =
    createAdminServiceListMagicAuthTokensInfinite(
      organization,
      project,
      { pageSize: PAGE_SIZE },
      {
        query: {
          getNextPageParam: (lastPage) => {
            if (lastPage.nextPageToken !== "") {
              return lastPage.nextPageToken;
            }
            return undefined;
          },
        },
      },
    );

  // Auto-fetch all remaining pages
  $: if (
    $magicAuthTokensInfiniteQuery.hasNextPage &&
    !$magicAuthTokensInfiniteQuery.isFetchingNextPage
  ) {
    void $magicAuthTokensInfiniteQuery.fetchNextPage();
  }

  $: allRows =
    $magicAuthTokensInfiniteQuery.data?.pages.flatMap(
      (page) => page.tokens ?? [],
    ) ?? [];

  $: dashboards = useDashboards(runtimeClient);

  $: allRowsWithDashboardTitle = allRows.map((token) => {
    const dashboard = $dashboards.data?.find(
      (d) => d.meta?.name?.name === token.resources?.[0]?.name,
    );

    return {
      ...token,
      dashboardTitle:
        dashboard?.explore?.spec?.displayName ||
        dashboard?.canvas?.spec?.displayName ||
        dashboard?.meta?.name?.name ||
        "",
    };
  });

  // function useValidDashboardTitle(dashboard: V1Resource) {
  //   return (
  //     dashboard?.explore?.spec?.displayName ||
  //     dashboard?.canvas?.spec?.displayName ||
  //     dashboard?.meta.name.name
  //   );
  // }

  // REVISIT when server-side sorting is implemented
  $: sortedAllRowsWithDashboardTitle = allRowsWithDashboardTitle.sort(
    (a, b) =>
      new Date(b.createdOn ?? 0).getTime() -
      new Date(a.createdOn ?? 0).getTime(),
  );

  const queryClient = useQueryClient();
  const revokeMagicAuthToken = createAdminServiceRevokeMagicAuthToken();

  async function handleDelete(deletedTokenId: string) {
    try {
      await $revokeMagicAuthToken.mutateAsync({ tokenId: deletedTokenId });

      await queryClient.invalidateQueries({
        queryKey: getAdminServiceListMagicAuthTokensQueryKey(
          organization,
          project,
        ),
      });

      eventBus.emit("notification", {
        message: m.public_url_deleted_notification(),
      });
    } catch {
      eventBus.emit("notification", {
        message: m.public_url_delete_error_notification(),
        type: "error",
      });
    }
  }
</script>

<div class="flex flex-col items-center gap-y-4 w-full">
  {#if $magicAuthTokensInfiniteQuery.isLoading}
    <div class="m-auto mt-20">
      <DelayedSpinner
        isLoading={$magicAuthTokensInfiniteQuery.isLoading}
        size="24px"
      />
    </div>
  {:else if $magicAuthTokensInfiniteQuery.isError}
    <p class="text-red-500">{m.public_url_error_loading()}</p>
  {:else}
    <div class="flex flex-col gap-3 w-full overflow-hidden">
      <div class="flex flex-col">
        <RadixLarge>{m.public_url_page_title()}</RadixLarge>
        <p class="text-sm text-fg-tertiary font-medium">
          {m.public_url_page_description()}
          <a
            href="https://docs.rilldata.com/guide/dashboards/public-urls"
            target="_blank"
            class="text-primary-600 hover:text-primary-700 active:text-primary-800"
          >
            {m.public_url_learn_more()}
          </a>
        </p>
      </div>
      {#if publicURLsDisabled}
        <Callout level="info">
          <span class="text-sm">{m.public_url_disabled_for_org()}</span>
        </Callout>
      {/if}
      <PublicURLsResourceTable
        data={sortedAllRowsWithDashboardTitle}
        onDelete={handleDelete}
        {publicURLsDisabled}
      />
    </div>
  {/if}
</div>
