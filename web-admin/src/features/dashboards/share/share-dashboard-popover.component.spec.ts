// @vitest-environment jsdom
import { httpClient } from "@rilldata/web-admin/client/http-client";
import { QueryClient } from "@tanstack/svelte-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ShareDashboardPopover from "./ShareDashboardPopover.svelte";

// jsdom has no matchMedia, which the canvas and export modules read when they are imported; web-common's test setup stubs it the same way.
vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }),
  });
});

vi.mock("@rilldata/web-admin/client/http-client", () => ({
  httpClient: vi.fn(),
}));
vi.mock("$app/stores", async () => {
  const { readable } = await import("svelte/store");
  return {
    // Without a dashboard route, the popover shows the public URL tab but not the form,
    // which needs a dashboard's state.
    page: readable({
      url: new URL("http://localhost/acme/sales"),
      params: { organization: "acme", project: "sales" },
      route: { id: "/[organization]/[project]" },
    }),
  };
});
vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({ instanceId: "default" }),
}));

const request = vi.mocked(httpClient);

function respondWithOrg(organization: Record<string, unknown>) {
  request.mockImplementation((() =>
    Promise.resolve({
      organization: { name: "acme", ...organization },
    })) as typeof httpClient);
}

async function openPopover() {
  render(ShareDashboardPopover, {
    props: { createMagicAuthTokens: true },
    context: new Map<string | symbol, unknown>([
      [
        "$$_queryClient",
        new QueryClient({ defaultOptions: { queries: { retry: false } } }),
      ],
    ]),
  });
  // Wait for the org to load before opening, so the tab list is final.
  await waitFor(() => expect(request).toHaveBeenCalled());
  await fireEvent.click(screen.getByRole("button", { name: "Share" }));
  await screen.findByRole("tab", { name: "Copy URL" });
  // Let the org response settle, so a missing tab isn't just a loading org.
  await new Promise((resolve) => setTimeout(resolve, 50));
}

beforeEach(() => {
  request.mockReset();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("ShareDashboardPopover", () => {
  it("offers to create a public URL", async () => {
    respondWithOrg({});
    await openPopover();

    expect(
      await screen.findByRole("tab", { name: "Create public URL" }),
    ).toBeTruthy();
  });

  it("hides the public URL tab when the org has turned off public URLs", async () => {
    respondWithOrg({ disablePublicUrls: true });
    await openPopover();

    expect(screen.queryByRole("tab", { name: "Create public URL" })).toBeNull();
  });
});
