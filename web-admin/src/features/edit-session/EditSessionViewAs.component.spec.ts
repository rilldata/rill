// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import { get, type Writable } from "svelte/store";
import { selectedMockUserStore } from "@rilldata/web-common/features/dashboards/granular-access-policies/stores";
import EditSessionViewAs from "./EditSessionViewAs.svelte";

// The preview client carries the mock user's JWT, which cannot read files;
// only a client with the editor's JWT can see rill.yaml.
const mocks = vi.hoisted(() => ({
  editorJwt: "editor-jwt",
  rillYamlPolicy: undefined as Writable<{ data: boolean }> | undefined,
  canReadFiles: (client: { jwt?: string }) => client.jwt === "editor-jwt",
}));

vi.mock("$app/state", () => ({
  page: {
    route: { id: "/[organization]/[project]/-/edit/(viz)/explore/[name]" },
    params: { name: "dashboard" },
  },
}));
vi.mock("$app/navigation", () => ({ beforeNavigate: vi.fn() }));
vi.mock("@rilldata/web-common/runtime-client/v2", () => ({
  useRuntimeClient: () => ({
    host: "http://runtime",
    instanceId: "default",
    jwt: "mock-user-jwt",
  }),
  RuntimeClient: class {
    instanceId = "default";
    jwt: string;
    constructor({ jwt }: { jwt: string }) {
      this.jwt = jwt;
    }
    updateJwt(jwt: string) {
      this.jwt = jwt;
    }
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
      useRillYamlPolicyCheck: (client: { jwt?: string }) =>
        mocks.canReadFiles(client)
          ? mocks.rillYamlPolicy
          : writable({ data: false }),
    };
  },
);
vi.mock(
  "@rilldata/web-common/features/dashboards/granular-access-policies/useMockUsers.ts",
  async () => {
    const { writable } = await import("svelte/store");
    return {
      useMockUsers: (client: { jwt?: string }) =>
        writable({
          data: mocks.canReadFiles(client)
            ? [{ email: "mock@example.com" }, { email: "other@example.com" }]
            : [],
        }),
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
    editSessionJwt: mocks.editorJwt,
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

it("lists mock users from rill.yaml while viewing as a mock user who cannot read it", async () => {
  selectedMockUserStore.set({ email: "mock@example.com" });
  render(EditSessionViewAs, {
    deploymentId: "deployment",
    editSessionJwt: mocks.editorJwt,
    editSessionRefreshJwt: undefined,
  });

  const trigger = screen.getByText("mock@example.com").closest("button");
  await fireEvent.pointerDown(trigger, { button: 0, pointerType: "mouse" });
  await fireEvent.click(trigger);
  await fireEvent.click(await screen.findByText("other@example.com"));

  await waitFor(() =>
    expect(get(selectedMockUserStore)?.email).toBe("other@example.com"),
  );
});
