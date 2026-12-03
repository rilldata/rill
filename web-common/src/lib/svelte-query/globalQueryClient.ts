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
        // Without this flag, every QueryObserver rejects its `result.promise` with a new Error.
        // V8 keeps the frames of an unread Error stack, receivers included,
        // so each observer pins the Svelte batch it was created in,
        // along with that batch's old state.
        // That state holds older query results, whose own Errors pin older batches,
        // so a page that creates many observers
        // (the pivot does, for every expanded row on every rerun)
        // retains every generation of its data.
        // With the flag, the promise follows the observer result instead:
        // it settles with the result's data (placeholder or `select`ed data included) or error,
        // stays pending while there is neither, and is replaced when either changes.
        // From query-core 5.85.5 the observer creates the Error only when `result.promise` is read,
        // so this flag and its spec can go once `@tanstack/svelte-query` is upgraded past that version.
        experimental_prefetchInRender: true,
      },
      mutations: {
        networkMode: "always",
      },
    },
  });
}

export const queryClient = createQueryClient();
