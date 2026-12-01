import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { getAdminServiceListMagicAuthTokensInfiniteQueryKey } from "@rilldata/web-admin/client";
import { QueryClient, type QueryFilters } from "@tanstack/query-core";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { writable } from "svelte/store";
import EditPublicURLDialog from "./EditPublicURLDialog.svelte";

// The org query's state, which the tests change while the dialog is open.
const org = writable<{
  data?: { organization: { name: string; disablePublicUrls?: boolean } };
}>({});

const mocks = vi.hoisted(() => ({
  update: vi.fn(),
  invalidate: vi.fn(),
  write: vi.fn(),
}));
vi.mock("$app/state", () => ({
  page: { params: { organization: "org", project: "project" } },
}));
// Keep the real query key functions, so the test checks the keys the settings page uses.
vi.mock("@rilldata/web-admin/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@rilldata/web-admin/client")>()),
  createAdminServiceUpdateMagicAuthToken: () =>
    writable({ mutateAsync: mocks.update, isPending: false }),
  createAdminServiceGetOrganization: () => org,
}));
vi.mock("@tanstack/svelte-query", () => ({
  useQueryClient: () => ({ invalidateQueries: mocks.invalidate }),
}));

beforeEach(() => {
  vi.clearAllMocks();
  org.set({ data: { organization: { name: "org" } } });
  vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {} });
  mocks.update.mockResolvedValue({});
  mocks.invalidate.mockResolvedValue(undefined);
  mocks.write.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: mocks.write },
  });
});
afterEach(async () => {
  cleanup();
  // bits-ui's Dialog restores the body scroll lock on a short timer after unmount.
  // Let it fire while the jsdom environment still exists, or the last test's timer
  // throws "document is not defined" after teardown and fails the whole run.
  await new Promise((resolve) => setTimeout(resolve, 50));
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function open(passwordProtected: boolean, displayName = "Label") {
  render(EditPublicURLDialog, {
    open: true,
    token: { id: "token", displayName, passwordProtected },
  });
}

async function save() {
  await fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(mocks.update).toHaveBeenCalled());
}

it("keeps the password when only the label changes", async () => {
  open(true);
  await fireEvent.input(screen.getByLabelText("Label"), {
    target: { value: "Renamed" },
  });
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { displayName: "Renamed" },
  });
});

it("sets a password and preserves its display after refreshing the list", async () => {
  open(true);
  await fireEvent.input(screen.getByPlaceholderText("Set a new password"), {
    target: { value: "new password" },
  });
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { password: "new password" },
  });
  await waitFor(() => expect(screen.getByText("new password")).toBeTruthy());
});

it("removes a password and discards a replacement entered earlier", async () => {
  open(true);
  const input = screen.getByPlaceholderText("Set a new password");
  await fireEvent.input(input, { target: { value: "new password" } });
  await fireEvent.click(
    screen.getByRole("switch", { name: "Remove password" }),
  );
  expect((input as HTMLInputElement).value).toBe("");
  expect(input.hasAttribute("disabled")).toBe(true);
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { removePassword: true },
  });
});

it("doesn't offer to remove the password while the org has public URLs turned off", async () => {
  org.set({ data: { organization: { name: "org", disablePublicUrls: true } } });
  open(true);
  expect(screen.queryByRole("switch", { name: "Remove password" })).toBeNull();
  // A new password can still be set.
  await fireEvent.input(screen.getByPlaceholderText("Set a new password"), {
    target: { value: "new password" },
  });
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { password: "new password" },
  });
});

it("waits for the org before offering to remove the password, and drops a removal it no longer offers", async () => {
  org.set({});
  open(true);
  expect(screen.queryByRole("switch", { name: "Remove password" })).toBeNull();

  org.set({ data: { organization: { name: "org" } } });
  await fireEvent.click(
    await screen.findByRole("switch", { name: "Remove password" }),
  );
  org.set({ data: { organization: { name: "org", disablePublicUrls: true } } });
  await waitFor(() =>
    expect(
      screen.queryByRole("switch", { name: "Remove password" }),
    ).toBeNull(),
  );
  expect(
    screen.getByPlaceholderText("Set a new password").hasAttribute("disabled"),
  ).toBe(false);

  await fireEvent.input(screen.getByLabelText("Label"), {
    target: { value: "Renamed" },
  });
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { displayName: "Renamed" },
  });
});

it("refreshes the settings page's list after saving", async () => {
  open(true);
  await fireEvent.click(
    screen.getByRole("switch", { name: "Remove password" }),
  );
  await save();
  await waitFor(() => expect(mocks.invalidate).toHaveBeenCalled());

  // The settings page lists the URLs with an infinite query, 50 per page
  const queryClient = new QueryClient();
  queryClient.setQueryData(
    getAdminServiceListMagicAuthTokensInfiniteQueryKey("org", "project", {
      pageSize: 50,
    }),
    { pages: [], pageParams: [] },
  );
  const filters = mocks.invalidate.mock.calls[0][0] as QueryFilters;
  expect(queryClient.getQueryCache().findAll(filters)).toHaveLength(1);
});

it("changes the password of a URL without a label, but doesn't let a label be cleared", async () => {
  open(true, "");
  await fireEvent.click(
    screen.getByRole("switch", { name: "Remove password" }),
  );
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { removePassword: true },
  });

  cleanup();
  open(true);
  await fireEvent.input(screen.getByDisplayValue("Label"), {
    target: { value: "" },
  });
  expect(
    screen.getByRole("button", { name: "Save" }).hasAttribute("disabled"),
  ).toBe(true);
});

it("requires a valid password when adding protection, including generated passwords", async () => {
  open(false);
  await fireEvent.click(
    screen.getByRole("switch", { name: "Require password" }),
  );
  const saveButton = screen.getByRole("button", { name: "Save" });
  expect(saveButton.hasAttribute("disabled")).toBe(true);
  const input = screen.getByPlaceholderText("Password");
  await fireEvent.input(input, { target: { value: "é".repeat(37) } });
  expect(saveButton.hasAttribute("disabled")).toBe(true);
  await fireEvent.click(
    screen.getByRole("button", { name: "Generate and copy secure password" }),
  );
  await waitFor(() => expect(saveButton.hasAttribute("disabled")).toBe(false));
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Copied password" }),
    ).toBeTruthy(),
  );
  const password = (input as HTMLInputElement).value;
  expect(password).toHaveLength(16);
  await save();
  expect(mocks.update).toHaveBeenCalledWith({
    tokenId: "token",
    data: { password },
  });
  expect(mocks.write).toHaveBeenCalledWith(password);
});

it("does not claim a generated password was copied when clipboard access fails", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  mocks.write.mockRejectedValue(new Error("Permission denied"));
  open(false);
  await fireEvent.click(
    screen.getByRole("switch", { name: "Require password" }),
  );
  await fireEvent.click(
    screen.getByRole("button", { name: "Generate and copy secure password" }),
  );
  await waitFor(() => expect(mocks.write).toHaveBeenCalled());
  expect(screen.queryByRole("button", { name: "Copied password" })).toBeNull();
  expect(
    (screen.getByPlaceholderText("Password") as HTMLInputElement).value,
  ).toHaveLength(16);
});
