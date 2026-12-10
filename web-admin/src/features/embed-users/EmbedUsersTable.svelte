<script lang="ts">
  import type {
    RpcStatus,
    V1EmbedUser,
    V1ListEmbedUsersResponse,
  } from "@rilldata/web-admin/client";
  import EmbedUserActionsCell from "@rilldata/web-admin/features/embed-users/EmbedUserActionsCell.svelte";
  import EmbedUserCell from "@rilldata/web-admin/features/embed-users/EmbedUserCell.svelte";
  import EmbedUserResourcesCell from "@rilldata/web-admin/features/embed-users/EmbedUserResourcesCell.svelte";
  import InfiniteScrollTable from "@rilldata/web-common/components/table/InfiniteScrollTable.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { timeAgo } from "@rilldata/web-common/lib/time/relative-time";
  import type {
    InfiniteData,
    InfiniteQueryObserverResult,
  } from "@tanstack/svelte-query";
  import { renderComponent, type ColumnDef } from "tanstack-table-8-svelte-5";

  let {
    organization,
    project,
    usersQuery,
    isSearchPending,
    scrollToTopTrigger,
    onDelete,
    onRetryDelete,
  }: {
    organization: string;
    project: string;
    usersQuery: InfiniteQueryObserverResult<
      InfiniteData<V1ListEmbedUsersResponse, unknown>,
      RpcStatus
    >;
    isSearchPending: boolean;
    scrollToTopTrigger: unknown;
    onDelete: (user: V1EmbedUser) => void;
    onRetryDelete: (user: V1EmbedUser) => void;
  } = $props();

  let users = $derived(
    usersQuery.data?.pages.flatMap((page) => page.users ?? []) ?? [],
  );

  // Background refetches after mutations or refocus must not show the footer spinner,
  // since they refetch every loaded page and would also pause infinite scrolling.
  let isLoading = $derived(
    isSearchPending ||
      usersQuery.isPending ||
      usersQuery.isPlaceholderData ||
      usersQuery.isFetchingNextPage,
  );

  let columns: ColumnDef<V1EmbedUser, any>[] = $derived([
    {
      accessorKey: "externalUserId",
      header: m.embed_users_table_header_user(),
      enableSorting: false,
      cell: ({ row }) =>
        renderComponent(EmbedUserCell, {
          externalUserId: row.original.externalUserId ?? "",
          email: row.original.email,
          attributes: row.original.attributes,
          deleting: !!row.original.deleting,
        }),
      meta: { widthPercent: 50 },
    },
    {
      accessorKey: "resources",
      header: m.embed_users_table_header_resources(),
      enableSorting: false,
      cell: ({ row }) =>
        renderComponent(EmbedUserResourcesCell, {
          organization,
          project,
          user: row.original,
        }),
      meta: { widthPercent: 25, marginLeft: "8px" },
    },
    {
      accessorKey: "lastSeenOn",
      header: m.embed_users_table_header_last_seen(),
      enableSorting: false,
      cell: ({ row }) =>
        row.original.lastSeenOn
          ? timeAgo(new Date(row.original.lastSeenOn))
          : "",
      meta: { widthPercent: 20, marginLeft: "8px" },
    },
    {
      accessorKey: "actions",
      header: "",
      enableSorting: false,
      cell: ({ row }) =>
        renderComponent(EmbedUserActionsCell, {
          externalUserId: row.original.externalUserId ?? "",
          deleting: !!row.original.deleting,
          onDelete: () => onDelete(row.original),
          onRetryDelete: () => onRetryDelete(row.original),
        }),
      meta: { widthPercent: 5 },
    },
  ]);

  function handleLoadMore() {
    if (
      usersQuery.hasNextPage &&
      !usersQuery.isFetching &&
      !usersQuery.isPlaceholderData &&
      !usersQuery.isError
    ) {
      void usersQuery.fetchNextPage();
    }
  }
</script>

<InfiniteScrollTable
  data={users}
  {columns}
  hasNextPage={usersQuery.hasNextPage && !usersQuery.isError}
  isFetchingNextPage={isLoading}
  onLoadMore={handleLoadMore}
  maxHeight={users.length > 12 ? "calc(100dvh - 300px)" : "auto"}
  emptyStateMessage={m.embed_users_table_empty()}
  {scrollToTopTrigger}
/>
