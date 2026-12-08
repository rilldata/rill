import {
  ResourceKind,
  fetchResources,
} from "@rilldata/web-common/features/entity-management/resource-selectors";
import {
  getRuntimeServiceGetResourceQueryKey,
  type V1Resource,
  type V1ResourceName,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { QueryClient } from "@tanstack/svelte-query";
import { derived, get, writable } from "svelte/store";
import { FileArtifact } from "./file-artifact";
import { type FileIO } from "./file-io";

class UnsavedFilesStore {
  private unsavedFiles = writable(new Set<string>());

  subscribe = this.unsavedFiles.subscribe;

  delete = (filePath: string) => {
    let deleted = false;
    this.unsavedFiles.update((files) => {
      deleted = files.delete(filePath);
      return files;
    });
    return deleted;
  };

  add = (filePath: string) => {
    this.unsavedFiles.update((files) => {
      files.add(filePath);
      return files;
    });
  };
}

export class FileArtifacts {
  private readonly artifacts: Map<string, FileArtifact> = new Map();
  readonly unsavedFiles = new UnsavedFilesStore();
  private client!: RuntimeClient;
  private io: FileIO;

  /**
   * Must be called synchronously (in the script block, not onMount)
   * so that child components can access the client during initial render.
   * Also propagates the client to any artifacts created before the client
   * was available (e.g. during +page.ts load).
   */
  setClient(client: RuntimeClient, io: FileIO) {
    this.client = client;
    this.io = io;
    this.io.updateClient(client);
    for (const artifact of this.artifacts.values()) {
      artifact.updateClient(client, io);
    }
  }

  async init(client: RuntimeClient, queryClient: QueryClient) {
    if (!this.io) {
      throw new Error("FileArtifacts.init called before setClient");
    }
    this.client = client;
    this.io.updateClient(client);
    const resources = await fetchResources(queryClient, client);
    for (const resource of resources) {
      switch (resource.meta?.name?.kind) {
        case ResourceKind.Connector:
        case ResourceKind.Source:
        case ResourceKind.Model:
        case ResourceKind.MetricsView:
        case ResourceKind.Explore:
        case ResourceKind.Component:
        case ResourceKind.Canvas:
        case ResourceKind.Theme:
        case ResourceKind.API:
        case ResourceKind.Skill:
        case ResourceKind.NotificationTemplate:
        case ResourceKind.Translation:
          // set query data for GetResource to avoid refetching data we already have
          queryClient.setQueryData(
            getRuntimeServiceGetResourceQueryKey(client.instanceId, {
              name: {
                name: resource.meta?.name?.name,
                kind: resource.meta?.name?.kind,
              },
            }),
            {
              resource,
            },
          );
          this.updateArtifacts(resource);
          break;
      }
    }
  }

  removeFile(filePath: string) {
    this.artifacts.delete(filePath);
  }

  deleteResource(name: V1ResourceName) {
    const artifact = this.findFileArtifact(
      (name.kind ?? "") as ResourceKind,
      name.name ?? "",
    );
    if (!artifact) return;

    this.getFileArtifact(artifact.path)?.hardDeleteResource();
  }

  updateArtifacts(resource: V1Resource) {
    resource.meta?.filePaths?.forEach((filePath) => {
      this.getFileArtifact(filePath)?.updateResource(resource);
    });
  }

  getFileArtifact = (filePath: string) => {
    let artifact = this.artifacts.get(filePath);

    if (!artifact) {
      artifact = new FileArtifact(this.client, filePath, this.io);
      this.artifacts.set(filePath, artifact);
    }

    return artifact;
  };

  hasFileArtifact(filePath: string) {
    return this.artifacts.has(filePath);
  }

  findFileArtifact(resKind: ResourceKind, resName: string) {
    for (const [, artifact] of this.artifacts.entries()) {
      if (!artifact) continue;
      const name = get(artifact.resourceName);
      if (name?.kind === resKind && name?.name === resName) {
        return artifact;
      }
    }
    return undefined;
  }

  /**
   * Best effort list of all reconciling resources.
   */
  getReconcilingResourceNames() {
    const artifacts = Array.from(this.artifacts.values());
    return derived(
      artifacts.map((a) => a.reconciling),
      (reconcilingArtifacts) => {
        const currentlyReconciling = new Array<V1ResourceName>();
        reconcilingArtifacts.forEach((reconcilingArtifact, i) => {
          if (reconcilingArtifact) {
            currentlyReconciling.push(
              get(artifacts[i].resourceName) as V1ResourceName,
            );
          }
        });
        return currentlyReconciling;
      },
    );
  }

  /**
   * Filters all fileArtifacts based on kind param and returns the file paths.
   * This can be expensive if the project gets large.
   * If we ever need this reactively then we should look into caching this list.
   */
  getNamesForKind(kind: ResourceKind): string[] {
    return Array.from(this.artifacts.values())
      .filter((artifact) => get(artifact.resourceName)?.kind === kind)
      .map((artifact) => get(artifact.resourceName)?.name ?? "");
  }

  async saveAll() {
    await Promise.all(
      Array.from(this.artifacts.values()).map((artifact) =>
        artifact.saveLocalContent(),
      ),
    );
  }

  /**
   * Checks if a file has any errors and returns the first error message if any exist.
   * Returns null if there are no errors.
   */
  checkFileErrors(queryClient: QueryClient, filePath: string): string | null {
    const fileArtifact = this.getFileArtifact(filePath);
    const fileParseErrors = fileArtifact.fetchParserErrors(queryClient);
    return fileParseErrors[0]?.message ?? null;
  }

  recheckReadonlyStatus() {
    this.artifacts.forEach((artifact) => artifact.recheckReadonlyStatus());
  }
}

export const fileArtifacts = new FileArtifacts();
