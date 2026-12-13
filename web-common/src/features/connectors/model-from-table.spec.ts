import type { QueryClient } from "@tanstack/svelte-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import type { RuntimeClient } from "../../runtime-client/v2";
import {
  createSqlModelFromTable,
  createYamlModelFromTable,
} from "./code-utils";
import { escapeTemplateDelimiters } from "./connectors-utils";

const mocks = vi.hoisted(() => ({
  driver: "postgres",
  putFile: vi.fn<(client: unknown, request: { blob: string }) => void>(),
}));

type ModelFile = {
  connector: string;
  sql: string;
  dev: { sql: string };
  output: { connector: string };
};

vi.mock("../../runtime-client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../runtime-client")>()),
  runtimeServiceAnalyzeConnectors: vi.fn(() =>
    Promise.resolve({
      connectors: [{ name: "db", driver: { name: mocks.driver } }],
    }),
  ),
  runtimeServiceGetInstance: vi.fn(() =>
    Promise.resolve({ instance: { olapConnector: "duckdb" } }),
  ),
  runtimeServicePutFile: mocks.putFile,
}));

const client = { instanceId: "default" } as RuntimeClient;
const queryClient = {
  fetchQuery: ({ queryFn }: { queryFn: () => Promise<unknown> }) => queryFn(),
  invalidateQueries: () => Promise.resolve(),
} as unknown as QueryClient;

function writtenFile(): string {
  expect(mocks.putFile).toHaveBeenCalledOnce();
  return mocks.putFile.mock.calls[0][1].blob;
}

// Names that a connected database can give its tables. The database is not part of the project,
// so a model that is generated for one of its tables must not let the table's name act as anything but a name.
const TEMPLATE_NAME = "{{ .env.connector.postgres.password }}";
const NESTED_TEMPLATE_NAME = '{{{{ env "SECRET" }}}}';

describe("escapeTemplateDelimiters", () => {
  it("leaves text without template delimiters as is", () => {
    expect(escapeTemplateDelimiters("public.my_table")).toBe("public.my_table");
    expect(escapeTemplateDelimiters("a { b } }} c")).toBe("a { b } }} c");
  });

  it("replaces each opening delimiter with an action that prints it", () => {
    expect(escapeTemplateDelimiters(TEMPLATE_NAME)).toBe(
      '{{ "{{" }} .env.connector.postgres.password }}',
    );
    expect(escapeTemplateDelimiters(NESTED_TEMPLATE_NAME)).toBe(
      '{{ "{{" }}{{ "{{" }} env "SECRET" }}}}',
    );
    expect(escapeTemplateDelimiters("{{{")).toBe('{{ "{{" }}{');
  });
});

describe("createYamlModelFromTable", () => {
  beforeEach(() => {
    mocks.driver = "postgres";
    mocks.putFile.mockReset();
  });

  it("writes plain SQL for an ordinary table", async () => {
    await createYamlModelFromTable(
      client,
      queryClient,
      "db",
      "",
      "public",
      "orders",
    );

    const model = parse(writtenFile()) as ModelFile;
    expect(writtenFile()).toContain("\nsql: select * from public.orders\n");
    expect(model).toMatchObject({
      type: "model",
      connector: "db",
      sql: "select * from public.orders",
      dev: { sql: "select * from public.orders limit 10000" },
      output: { connector: "duckdb" },
    });
  });

  it("escapes template delimiters in the table name", async () => {
    await createYamlModelFromTable(
      client,
      queryClient,
      "db",
      "",
      "public",
      TEMPLATE_NAME,
    );

    const model = parse(writtenFile()) as ModelFile;
    expect(model.sql).toBe(
      'select * from public.{{ "{{" }} .env.connector.postgres.password }}',
    );
    expect(model.dev.sql).toBe(
      'select * from public.{{ "{{" }} .env.connector.postgres.password }} limit 10000',
    );
  });

  it("keeps a table name from adding to the YAML", async () => {
    for (const table of [
      "orders # comment",
      "orders: x",
      'orders" limit 1',
      "orders' or '1'='1",
      "$& $1 $$ $` $'",
    ]) {
      mocks.putFile.mockReset();
      await createYamlModelFromTable(
        client,
        queryClient,
        "db",
        "",
        "public",
        table,
      );

      const model = parse(writtenFile()) as ModelFile;
      expect(Object.keys(model)).toEqual([
        "type",
        "materialize",
        "connector",
        "sql",
        "dev",
        "output",
      ]);
      expect(model.sql).toBe(`select * from public.${table}`);
      expect(model.dev).toEqual({
        sql: `select * from public.${table} limit 10000`,
      });
      expect(model.connector).toBe("db");
      expect(model.output).toEqual({ connector: "duckdb" });
    }
  });

  it("refuses a table name with line breaks", async () => {
    for (const table of [
      "orders\nconnector: duckdb",
      "orders\r\nsql: select 1",
      "orders x",
    ]) {
      await expect(
        createYamlModelFromTable(
          client,
          queryClient,
          "db",
          "",
          "public",
          table,
        ),
      ).rejects.toThrow("control characters");
    }
    expect(mocks.putFile).not.toHaveBeenCalled();
  });
});

describe("createSqlModelFromTable", () => {
  beforeEach(() => {
    mocks.driver = "duckdb";
    mocks.putFile.mockReset();
  });

  it("writes plain SQL for an ordinary table", async () => {
    await createSqlModelFromTable(client, queryClient, "db", "", "", "orders");

    expect(writtenFile()).toContain("\n\nselect * from orders\n{{ if dev }}");
  });

  it("escapes template delimiters in the table name", async () => {
    await createSqlModelFromTable(
      client,
      queryClient,
      "db",
      "",
      "",
      NESTED_TEMPLATE_NAME,
    );

    expect(writtenFile()).toContain(
      '\n\nselect * from "{{ "{{" }}{{ "{{" }} env "SECRET" }}}}"\n{{ if dev }}',
    );
  });

  it("refuses a table name with line breaks", async () => {
    await expect(
      createSqlModelFromTable(
        client,
        queryClient,
        "db",
        "",
        "",
        "orders\n-- @connector: other",
      ),
    ).rejects.toThrow("control characters");
    expect(mocks.putFile).not.toHaveBeenCalled();
  });
});
