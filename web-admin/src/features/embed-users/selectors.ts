import {
  getAdminServiceListEmbedUsersInfiniteQueryOptions,
  getAdminServiceListEmbedUsersQueryKey,
} from "@rilldata/web-admin/client";

const PAGE_SIZE = 50;
const DELETING_POLL_INTERVAL_MS = 2000;

export function getEmbedUsersQueryOptions(
  organization: string,
  project: string,
  searchText: string,
) {
  const path = getAdminServiceListEmbedUsersQueryKey(organization, project)[0];
  return getAdminServiceListEmbedUsersInfiniteQueryOptions(
    organization,
    project,
    {
      pageSize: PAGE_SIZE,
      // Preserve literal, case-insensitive substring matching with SQL ILIKE.
      searchPattern: searchText
        ? `%${searchText.replace(/[\\%_]/g, "\\$&")}%`
        : undefined,
    },
    {
      query: {
        initialPageParam: undefined,
        getNextPageParam: (lastPage) => lastPage.nextPageToken || undefined,
        // Keep the table mounted while a new search loads, but never show another project's users as placeholder data.
        placeholderData: (previousData, previousQuery) =>
          previousQuery?.queryKey[1] === path ? previousData : undefined,
        // Users are deleted in the background, so poll until none of the loaded users is still being deleted.
        refetchInterval: (query) =>
          query.state.data?.pages.some((page) =>
            page.users?.some((user) => user.deleting),
          )
            ? DELETING_POLL_INTERVAL_MS
            : false,
      },
    },
  );
}
