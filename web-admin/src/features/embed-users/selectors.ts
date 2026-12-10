import {
  getAdminServiceListEmbedUsersInfiniteQueryOptions,
  getAdminServiceListEmbedUsersQueryKey,
} from "@rilldata/web-admin/client";

const PAGE_SIZE = 50;
const DELETING_POLL_MIN_INTERVAL_MS = 2000;
const DELETING_POLL_MAX_INTERVAL_MS = 30000;

export function getEmbedUsersQueryOptions(
  organization: string,
  project: string,
  searchText: string,
) {
  const path = getAdminServiceListEmbedUsersQueryKey(organization, project)[0];
  // The data update count when the current streak of polling started.
  let pollStartCount: number | undefined;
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
        // Each poll refetches every loaded page, and a stuck deletion lasts until it's retried, so back off exponentially.
        refetchInterval: (query) => {
          const deleting = query.state.data?.pages.some((page) =>
            page.users?.some((user) => user.deleting),
          );
          if (!deleting) {
            pollStartCount = undefined;
            return false;
          }
          pollStartCount ??= query.state.dataUpdateCount;
          return Math.min(
            DELETING_POLL_MIN_INTERVAL_MS *
              2 ** (query.state.dataUpdateCount - pollStartCount),
            DELETING_POLL_MAX_INTERVAL_MS,
          );
        },
      },
    },
  );
}
