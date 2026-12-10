// @vitest-environment jsdom
import { featureFlags } from "@rilldata/web-common/features/feature-flags";
import { QueryClient } from "@tanstack/svelte-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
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
  await fireEvent.click(screen.getByRole("button", { name: "Share" }));
  await screen.findByRole("tab", { name: "Copy URL" });
}

beforeEach(() => {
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
  featureFlags.publicUrl.resetToDefault();
  vi.unstubAllGlobals();
});

describe("ShareDashboardPopover", () => {
  it("offers to create a public URL", async () => {
    await openPopover();

    expect(screen.getByRole("tab", { name: "Create public URL" })).toBeTruthy();
  });

  it("hides the public URL tab when the project's public_url flag is off", async () => {
    featureFlags.set(false, "publicUrl");
    await openPopover();

    expect(screen.queryByRole("tab", { name: "Create public URL" })).toBeNull();
  });
});
