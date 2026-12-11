// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import type { Writable } from "svelte/store";
import { selectedMockUserStore } from "@rilldata/web-common/features/dashboards/granular-access-policies/stores";
import EditSessionViewAs from "./EditSessionViewAs.svelte";

const mocks = vi.hoisted(() => ({
  rillYamlPolicy: undefined as Writable<{ data: boolean }> | undefined,
}));

vi.mock("$app/state", () => ({
  page: {
    route: { id: "/[organization]/[project]/-/edit/(viz)/explore/[name]" },
    params: { name: "dashboard" },
  },
}));
vi.mock("$app/navigation", () => ({ beforeNavigate: vi.fn() }));
vi.mock("@rilldata/web-common/runtime-client/v2", () => ({
  useRuntimeClient: () => ({ host: "http://runtime", instanceId: "default" }),
  RuntimeClient: class {
    instanceId = "default";
    updateJwt() {}
    setJwtRefresher() {}
    dispose() {}
  },
}));
vi.mock(
  "@rilldata/web-common/features/dashboards/granular-access-policies/useSecurityPolicyCheck.ts",
  async () => {
    const { writable } = await import("svelte/store");
    mocks.rillYamlPolicy = writable({ data: true });
    return {
      useDashboardPolicyCheck: () => writable({ data: false }),
      useRillYamlPolicyCheck: () => mocks.rillYamlPolicy,
    };
  },
);
vi.mock(
  "@rilldata/web-common/features/dashboards/granular-access-policies/useMockUsers.ts",
  async () => {
    const { writable } = await import("svelte/store");
    return {
      useMockUsers: () => writable({ data: [{ email: "mock@example.com" }] }),
    };
  },
);
vi.mock("@rilldata/web-common/features/explores/selectors.ts", async () => {
  const { writable } = await import("svelte/store");
  return { useExplore: () => writable({ data: undefined }) };
});
vi.mock("@rilldata/web-common/features/canvas/selector.ts", async () => {
  const { writable } = await import("svelte/store");
  return {
    useCanvas: () => writable({ data: undefined }),
    getResolveCanvasRequest: () => ({}),
  };
});
vi.mock(
  "@rilldata/web-admin/features/edit-session/updateEditSessionDevJWT.ts",
  async () => {
    const { selectedMockUserStore } = await import(
      "@rilldata/web-common/features/dashboards/granular-access-policies/stores"
    );
    return {
      createUpdateEditSessionDevJWT:
        () => (_qc: unknown, _client: unknown, user: unknown) => {
          selectedMockUserStore.set(user as null);
          return Promise.resolve();
        },
    };
  },
);

afterEach(() => {
  cleanup();
  selectedMockUserStore.set(null);
  mocks.rillYamlPolicy?.set({ data: true });
});

it("keeps the View As chip after the last policy is removed until View As is cleared", async () => {
  selectedMockUserStore.set({ email: "mock@example.com" });
  render(EditSessionViewAs, {
    deploymentId: "deployment",
    editSessionJwt: "jwt",
    editSessionRefreshJwt: undefined,
  });
  expect(screen.getByText("mock@example.com")).toBeTruthy();

  mocks.rillYamlPolicy?.set({ data: false });
  await waitFor(() =>
    expect(screen.getByText("mock@example.com")).toBeTruthy(),
  );

  await fireEvent.click(screen.getByRole("button", { name: "Remove" }));
  await waitFor(() => {
    expect(screen.queryByText("mock@example.com")).toBeNull();
    expect(screen.queryByText("View as")).toBeNull();
  });
});
