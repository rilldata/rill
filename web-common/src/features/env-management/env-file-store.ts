import { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { EnvStore } from "@rilldata/web-common/features/env-management/env-store.ts";
import {
  runtimeServicePushEnv,
  runtimeServicePutFile,
} from "@rilldata/web-common/runtime-client";
import { getContext, setContext } from "svelte";
import { isCloudRuntimeEditEnvironment } from "@rilldata/web-common/features/entity-management/edit-environment.ts";
import { fileArtifacts } from "@rilldata/web-common/features/entity-management/file-artifacts.ts";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
import {
  parseDotEnv,
  serializeDotEnv,
} from "@rilldata/web-common/features/env-management/dot-env.ts";

const EnvFileStoreKey = "rill:app:env-file-store";

const DotEnvPath = "/.env";
// Cloud editing runs in a dev deployment, which may only change the project's dev variables.
// So on Cloud, edits are saved to `.dev.env`, which overrides `.env` in the dev environment,
// and the runtime pushes them to the dev variables.
const DevDotEnvPath = "/.dev.env";

export function createEnvFileStore(runtimeClient: RuntimeClient) {
  const envStore = new EnvStore(
    async () => {
      const entries = await readDotEnv(DotEnvPath);
      if (!isCloudRuntimeEditEnvironment()) return entries;
      return { ...entries, ...(await readDotEnv(DevDotEnvPath)) };
    },
    async (entries) => {
      if (!isCloudRuntimeEditEnvironment()) {
        await writeDotEnv(runtimeClient, DotEnvPath, entries);
        return;
      }
      // Keep the dev variables, and add the entries that differ from `.env`.
      const base = await readDotEnv(DotEnvPath);
      const dev = await readDotEnv(DevDotEnvPath);
      const devEntries = Object.fromEntries(
        Object.entries(entries).filter(
          ([key, value]) => Object.hasOwn(dev, key) || base[key] !== value,
        ),
      );
      await writeDotEnv(runtimeClient, DevDotEnvPath, devEntries);
      await runtimeServicePushEnv(runtimeClient, {});
    },
  );
  setContext(EnvFileStoreKey, envStore);
  void envStore.pull();
  return eventBus.on("env-file-updated", () => {
    void envStore.pull();
  });
}

export function getEnvFileStore() {
  return getContext<EnvStore>(EnvFileStoreKey);
}

async function readDotEnv(path: string): Promise<Record<string, string>> {
  const blob = await fileArtifacts.getFileArtifact(path).fetchContent();
  return blob ? parseDotEnv(blob) : {};
}

async function writeDotEnv(
  runtimeClient: RuntimeClient,
  path: string,
  entries: Record<string, string>,
) {
  await runtimeServicePutFile(runtimeClient, {
    path,
    blob: serializeDotEnv(entries),
    create: true,
    createOnly: false,
  });
}
