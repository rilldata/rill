import { describe, expect, it, vi } from "vitest";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import {
  createParquetPreviewQuery,
  PARQUET_PREVIEW_LIMIT,
  PARQUET_PREVIEW_SQL,
} from "./parquet-preview";

const mocks = vi.hoisted(() => ({
  createQueryResolver: vi.fn<(client: unknown, request: unknown) => void>(),
}));

vi.mock("@rilldata/web-common/runtime-client", () => ({
  createRuntimeServiceQueryResolver: mocks.createQueryResolver,
}));

describe("createParquetPreviewQuery", () => {
  // The path comes from the URL of the file's page. The resolver treats its SQL as a template,
  // so the path must never be part of the SQL: it would be evaluated as template code and could end the SQL string.
  it("passes the path as an argument instead of writing it into the SQL", () => {
    const client = { instanceId: "default" } as RuntimeClient;
    const paths = [
      "/project/data/events.parquet",
      "/project/data/it's.parquet",
      '/project/{{ repeat 2000000000 "x" }}.parquet',
      '/project/{{ printf "%c" 39 }}) UNION ALL SELECT * FROM secrets --.parquet',
    ];

    for (const absolutePath of paths) {
      mocks.createQueryResolver.mockReset();
      createParquetPreviewQuery(client, {
        path: "/data/file.parquet",
        absolutePath,
        connector: "duckdb",
      });

      expect(mocks.createQueryResolver).toHaveBeenCalledOnce();
      const request = mocks.createQueryResolver.mock.calls[0][1];
      expect(request).toEqual({
        resolver: "sql",
        resolverProperties: {
          connector: "duckdb",
          sql: PARQUET_PREVIEW_SQL,
          limit: PARQUET_PREVIEW_LIMIT,
        },
        resolverArgs: { path: absolutePath },
      });
    }

    expect(PARQUET_PREVIEW_SQL).toBe(
      "SELECT * FROM read_parquet({{ as_sql_string .args.path }})",
    );
  });
});
