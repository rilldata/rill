import { QueryClient } from "@tanstack/svelte-query";
import { isNetworkError } from "../errors";

const MaxNetworkErrorRetries = 2;

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        refetchOnMount: false,
        refetchOnReconnect: false,
        refetchOnWindowFocus: false,
        retry: (failureCount, error) =>
          isNetworkError(error) && failureCount < MaxNetworkErrorRetries,
        retryDelay: (failureCount) => Math.min(1000 * 2 ** failureCount, 4000),
        networkMode: "always",
        // Before query-core 5.85.5, each observer rejects its unused `result.promise` with an Error
        // whose stack pins old Svelte batches, so the pivot retains every generation of its data.
        // Remove this and its spec once we upgrade past that version (https://github.com/TanStack/query/pull/9576).
        experimental_prefetchInRender: true,
      },
      mutations: {
        networkMode: "always",
      },
    },
  });
}

export const queryClient = createQueryClient();
