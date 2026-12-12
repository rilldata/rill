import type { QueryKey } from "@tanstack/svelte-query";
import { parseDocument } from "yaml";
import { createRuntimeServiceGetFile } from "../../../runtime-client";
import type { RuntimeClient } from "../../../runtime-client/v2";

export interface MockUser {
  email?: string;
  name?: string;
  admin?: boolean;
  groups?: string[];
  attributes?: { [key: string]: any };
}

export function useMockUsers(client: RuntimeClient, queryKey?: QueryKey) {
  return createRuntimeServiceGetFile(
    client,
    { path: "/rill.yaml" },
    {
      query: {
        ...(queryKey ? { queryKey } : {}),
        select: (data) => {
          if (!data.blob) return [];
          const yamlObj = parseDocument(data.blob, {
            logLevel: "error",
          })?.toJS();
          const mockUsers =
            yamlObj?.mock_users?.filter((user: MockUser) => user?.email) || [];
          return mockUsers as Array<MockUser>;
        },
        refetchOnMount: true,
      },
    },
  );
}
