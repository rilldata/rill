import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  runtimeServiceGetInstance,
  runtimeServicePutFile,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import {
  GetInstanceResponse,
  PutFileResponse,
} from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { makeTestEnvEditSession } from "@rilldata/web-common/features/env-management/test/test-env-store";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { runImportSteps } from "./import";
import { AddDataStep, ImportDataStep, type ImportAddDataStep } from "./types";

vi.mock("@rilldata/web-common/runtime-client", async (importOriginal) => ({
  ...(await importOriginal<
    typeof import("@rilldata/web-common/runtime-client")
  >()),
  runtimeServiceGetInstance: vi.fn(),
  runtimeServicePutFile: vi.fn(),
}));

vi.mock("./utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./utils")>()),
  maybeGetConnectorDriver: vi.fn().mockResolvedValue({ name: "postgres" }),
}));

vi.mock(
  "@rilldata/web-common/features/entity-management/actions/actions",
  async (importOriginal) => ({
    ...(await importOriginal<
      typeof import("@rilldata/web-common/features/entity-management/actions/actions")
    >()),
    waitForResourceReconciliation: vi.fn().mockResolvedValue(undefined),
  }),
);

const runtimeClient = { instanceId: "default" } as RuntimeClient;

async function importTable(table: string) {
  const step: ImportAddDataStep = {
    step: AddDataStep.Import,
    schema: "postgres",
    importStep: ImportDataStep.Init,
    config: {
      importSteps: [ImportDataStep.CreateModel],
      connector: "postgres",
      importFrom: { from: "table", database: "", schema: "public", table },
      importTo: { modelName: "model", modelPath: "/models/model.yaml" },
      envEditSession: (await makeTestEnvEditSession("postgres", undefined))
        .envEditSession,
    },
  };
  await runImportSteps(runtimeClient, {}, step, () => {});
}

describe("runImportSteps with a table", () => {
  beforeEach(() => {
    queryClient.clear();
    vi.mocked(runtimeServiceGetInstance).mockReset();
    vi.mocked(runtimeServiceGetInstance).mockResolvedValue(
      new GetInstanceResponse({ instance: { olapConnector: "duckdb" } }),
    );
    vi.mocked(runtimeServicePutFile).mockReset();
    vi.mocked(runtimeServicePutFile).mockResolvedValue(new PutFileResponse());
  });

  it("writes a model that selects from the table", async () => {
    await importTable("orders");

    expect(runtimeServicePutFile).toHaveBeenCalledOnce();
    const blob = vi.mocked(runtimeServicePutFile).mock.calls[0][1].blob;
    expect(blob).toContain("SELECT * FROM public.orders");
  });

  it("doesn't let a table name be read as template code", async () => {
    await importTable("{{ .env.password }}");

    const blob = vi.mocked(runtimeServicePutFile).mock.calls[0][1].blob;
    expect(blob).toContain('SELECT * FROM public.{{ "{{" }} .env.password }}');
  });

  // The model's SQL is a YAML block scalar, which any YAML line break ends, so these names would add keys to the file.
  it.each(["x\rmaterialize: false", "x\nmaterialize: false", "x y"])(
    "refuses a table name with a line break: %j",
    async (table) => {
      await expect(importTable(table)).rejects.toThrow(/control characters/);
      expect(runtimeServicePutFile).not.toHaveBeenCalled();
    },
  );
});
