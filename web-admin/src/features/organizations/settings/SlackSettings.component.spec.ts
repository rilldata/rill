import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import type { V1GetSlackIntegrationResponse } from "@rilldata/web-admin/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { writable } from "svelte/store";
import SlackSettings from "./SlackSettings.svelte";

const mocks = vi.hoisted(() => ({
  integration: undefined as V1GetSlackIntegrationResponse | undefined,
  integrationError: false,
  integrationRefetch: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  refetch: vi.fn(),
}));
// Keep the real query key functions, so the test checks the key the page refetches.
vi.mock("@rilldata/web-admin/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@rilldata/web-admin/client")>()),
  createAdminServiceGetSlackIntegration: () =>
    writable({
      data: mocks.integration,
      isLoading: false,
      isError: mocks.integrationError,
      refetch: mocks.integrationRefetch,
    }),
  createAdminServiceUpdateSlackIntegration: () =>
    writable({ mutateAsync: mocks.update, isPending: false, error: null }),
  createAdminServiceDeleteSlackIntegration: () =>
    writable({ mutateAsync: mocks.remove, isPending: false, error: null }),
}));
vi.mock("@rilldata/web-common/lib/svelte-query/globalQueryClient", () => ({
  queryClient: { refetchQueries: mocks.refetch },
}));

const installUrl = "https://admin.example.com/slack/install?org=org";

beforeEach(() => {
  vi.clearAllMocks();
  mocks.integrationError = false;
  mocks.update.mockResolvedValue({});
  mocks.remove.mockResolvedValue({});
  mocks.refetch.mockResolvedValue(undefined);
});
afterEach(async () => {
  cleanup();
  // bits-ui restores the body scroll lock on a short timer after unmount; let it fire before teardown.
  await new Promise((resolve) => setTimeout(resolve, 50));
});

it("offers to add the app when it isn't installed", () => {
  mocks.integration = { available: true, installUrl };
  render(SlackSettings, { organization: "org" });

  // Rill's Button renders a link with the role of a button.
  const add = screen.getByRole("button", { name: "Add to Slack" });
  expect(add.tagName).toBe("A");
  expect(add.getAttribute("href")).toBe(installUrl);
  expect(screen.queryByText("Uninstall")).toBeNull();
});

it("says so when the app isn't available on the Rill Cloud", () => {
  mocks.integration = { available: false };
  render(SlackSettings, { organization: "org" });

  expect(
    screen.getByText(
      "The Rill app for Slack isn't available on this Rill Cloud.",
    ),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Add to Slack" })).toBeNull();
});

it("offers to try again when the settings can't be loaded", async () => {
  mocks.integration = undefined;
  mocks.integrationError = true;
  render(SlackSettings, { organization: "org" });

  expect(screen.getByText("Couldn't load the Slack settings.")).toBeTruthy();
  expect(
    screen.queryByText(
      "The Rill app for Slack isn't available on this Rill Cloud.",
    ),
  ).toBeNull();
  await fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(mocks.integrationRefetch).toHaveBeenCalled();
});

it("shows the installation and the permissions to grant again", () => {
  mocks.integration = {
    available: true,
    installUrl,
    installation: {
      teamName: "Example",
      teamUrl: "https://example.slack.com/",
      installedByUserEmail: "admin@example.com",
      connectedUsers: 12,
      enabled: true,
      missingScopes: ["users:read"],
    },
  };
  render(SlackSettings, { organization: "org", installed: true });

  expect(
    screen.getByRole("link", { name: "Example" }).getAttribute("href"),
  ).toBe("https://example.slack.com/");
  expect(screen.getByText("admin@example.com")).toBeTruthy();
  expect(screen.getByText("12")).toBeTruthy();
  expect(
    screen.getByText(/People can now send it a direct message/),
  ).toBeTruthy();
  expect(
    screen.getByText(/didn't grant these permissions: users:read/),
  ).toBeTruthy();
  expect(
    screen.getByRole("button", { name: "Reinstall" }).getAttribute("href"),
  ).toBe(installUrl);
});

it("pauses the app", async () => {
  mocks.integration = {
    available: true,
    installUrl,
    installation: { teamName: "Example", enabled: true, connectedUsers: 1 },
  };
  render(SlackSettings, { organization: "org" });

  await fireEvent.click(screen.getByRole("switch"));
  expect(mocks.update).toHaveBeenCalledWith({
    org: "org",
    data: { enabled: false },
  });
  expect(mocks.refetch).toHaveBeenCalledWith({
    queryKey: ["/v1/orgs/org/slack"],
  });
});

it("explains why an installation failed", () => {
  mocks.integration = { available: true, installUrl };
  render(SlackSettings, {
    organization: "org",
    installError: "workspace_taken",
  });

  expect(
    screen.getByText(
      "This Slack workspace is already connected to another Rill organization.",
    ),
  ).toBeTruthy();
});
