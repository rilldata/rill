import type { QueryKey } from "@tanstack/svelte-query";
import { parse } from "yaml";
import { createRuntimeServiceGetFile } from "../../../runtime-client";
import type { RuntimeClient } from "../../../runtime-client/v2";

export function useDashboardPolicyCheck(
  client: RuntimeClient,
  filePath: string,
  queryKey?: QueryKey,
) {
  return createRuntimeServiceGetFile(
    client,
    {
      path: filePath,
    },
    {
      query: {
        ...(queryKey ? { queryKey } : {}),
        enabled: !!filePath,
        select: (data) => {
          if (!data.blob) return false;
          const yamlObj = parse(data.blob);
          const securityPolicy = yamlObj?.security;
          return !!securityPolicy || hasVisibilityConditions(yamlObj?.rows);
        },
      },
    },
  );
}

/**
 * Whether the canvas file shows some of its content to some users only, through `if` conditions.
 * Reading the file requires access to the project's files; without it, the check resolves to an error and no data.
 */
export function useVisibilityConditionsCheck(
  client: RuntimeClient,
  filePath: string,
) {
  return createRuntimeServiceGetFile(
    client,
    {
      path: filePath,
    },
    {
      query: {
        enabled: !!filePath,
        retry: false,
        select: (data) =>
          !!data.blob &&
          hasVisibilityConditions(
            (parse(data.blob) as { rows?: unknown } | null)?.rows,
          ),
      },
    },
  );
}

/**
 * Whether canvas rows (including tab groups, their tabs and containers) use `if` conditions to show content to some users only.
 * Previewing as another user is then useful even without a security policy.
 */
export function hasVisibilityConditions(rows: unknown): boolean {
  if (!Array.isArray(rows)) return false;
  return rows.some((row) => {
    if (!row || typeof row !== "object") return false;
    if (isCondition((row as { if?: unknown }).if)) return true;
    const {
      items,
      tabs,
      rows: containerRows,
    } = row as { items?: unknown; tabs?: unknown; rows?: unknown };
    if (hasVisibilityConditions(containerRows)) return true;
    if (
      Array.isArray(items) &&
      items.some(
        (item) =>
          !!item &&
          typeof item === "object" &&
          isCondition((item as { if?: unknown }).if),
      )
    ) {
      return true;
    }
    return (
      Array.isArray(tabs) &&
      tabs.some(
        (tab) =>
          !!tab &&
          typeof tab === "object" &&
          (isCondition((tab as { if?: unknown }).if) ||
            hasVisibilityConditions((tab as { rows?: unknown }).rows)),
      )
    );
  });
}

/**
 * Whether an `if` value shows content to some users only.
 * An empty condition is ignored, and a literal `true` or `false` shows or hides the content for everyone.
 */
function isCondition(value: unknown): boolean {
  if (typeof value !== "string") return false;
  const condition = value.trim();
  return condition !== "" && condition !== "true" && condition !== "false";
}

export function useRillYamlPolicyCheck(
  client: RuntimeClient,
  queryKey?: QueryKey,
) {
  return createRuntimeServiceGetFile(
    client,
    {
      path: "/rill.yaml",
    },
    {
      query: {
        ...(queryKey ? { queryKey } : {}),
        select: (data) => {
          if (!data.blob) return false;
          const yamlObj = parse(data.blob);
          const exploresSecurityPolicy = yamlObj?.explores?.security;
          const metricsViewsSecurityPolicy = yamlObj?.metricsViews?.security;
          const canvasesSecurityPolicy = yamlObj?.canvases?.security;
          return (
            !!exploresSecurityPolicy ||
            !!metricsViewsSecurityPolicy ||
            !!canvasesSecurityPolicy
          );
        },
      },
    },
  );
}
