import { createQuery, type QueryObserverResult } from "@tanstack/svelte-query";
import { get } from "svelte/store";
import { describe, expect, it } from "vitest";
import { createQueryClient } from "./globalQueryClient";

function createTestQuery<T>(queryFn: () => Promise<T>) {
  const query = createQuery(
    { queryKey: ["test"], queryFn },
    createQueryClient(),
  );
  // Subscribing mounts the query observer, as a component does.
  // `settled` resolves with the first result the store reports with data or an error.
  let unsubscribe = () => {};
  const settled = new Promise<QueryObserverResult<T>>((resolve) => {
    unsubscribe = query.subscribe((result) => {
      if (result.isSuccess || result.isError) resolve(result);
    });
  });
  return { query, settled, unsubscribe };
}

describe("createQueryClient", () => {
  // An Error created for every observer keeps its stack frames alive,
  // and with them the Svelte state that was current when the observer was created.
  it("does not reject a new observer's promise with an Error of its own", () => {
    const { query, unsubscribe } = createTestQuery(() => new Promise(() => {}));

    const promise = get(query).promise as Promise<unknown> & {
      status: string;
      reason?: unknown;
    };
    expect(promise.status).toBe("pending");
    expect(promise.reason).toBeUndefined();

    unsubscribe();
  });

  it("settles the result's promise with the query's data or error", async () => {
    const data = createTestQuery(() => Promise.resolve(42));
    // The promise handed out before the fetch settles with its data.
    await expect(get(data.query).promise).resolves.toBe(42);
    data.unsubscribe();

    const failure = new Error("query failed");
    const error = createTestQuery(() => Promise.reject(failure));
    const result = await error.settled;
    expect(result.error).toBe(failure);
    await expect(result.promise).rejects.toBe(failure);
    error.unsubscribe();
  });
});
