import { tick } from "svelte";
import { mockAnimationsForComponentTesting } from "@rilldata/web-common/lib/test/mock-animations";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import DashboardShortcuts from "../shortcuts/DashboardShortcuts.svelte";
import GlobalDimensionSearch from "./GlobalDimensionSearch.svelte";

vi.mock("./GlobalDimensionSearchResults.svelte", () => ({
  default: () => ({}),
}));

describe("Global dimension search shortcut", () => {
  mockAnimationsForComponentTesting();

  it("gives the search controls accessible names", async () => {
    render(GlobalDimensionSearch);

    await fireEvent.click(
      screen.getByRole("button", { name: "Open Global Dimension Search" }),
    );
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("returns focus to the collapsed magnifier after activating Close", async () => {
    render(GlobalDimensionSearch);
    render(DashboardShortcuts, { view: "explore" });
    const help = screen.getByRole("button", { name: /keyboard shortcuts/i });
    await fireEvent.keyDown(help, { key: "g" });

    const close = screen.getByRole("button", { name: "Close" });
    close.focus();
    // The browser dispatches a click with detail 0 for keyboard activation.
    await fireEvent.click(close, { detail: 0 });

    expect(
      screen.getByRole("button", { name: "Open Global Dimension Search" }),
    ).toHaveFocus();
  });

  it("reopens and focuses search during its closing transition", async () => {
    render(GlobalDimensionSearch);
    render(DashboardShortcuts, { view: "pivot" });
    const help = screen.getByRole("button", { name: /keyboard shortcuts/i });
    await fireEvent.keyDown(help, { key: "g" });
    const search = screen.getByRole("textbox", { name: "Search dimensions" });
    await waitFor(() => expect(search).toHaveFocus());

    const close = screen.getByRole("button", { name: "Close" });
    const searchBar = close.parentElement!;
    // jsdom does not reflect the inert property to the HTML attribute.
    Object.defineProperty(searchBar, "inert", {
      get: () => searchBar.hasAttribute("inert"),
      set: (inert: boolean) => searchBar.toggleAttribute("inert", inert),
    });
    close.click();
    await tick();
    expect(search.closest("[inert]")).toBe(searchBar);
    await fireEvent.keyDown(help, { key: "g" });

    await waitFor(() =>
      expect(
        screen.getByRole("textbox", { name: "Search dimensions" }),
      ).toHaveFocus(),
    );
  });

  it.each(["explore", "pivot"] as const)(
    "opens search and returns focus to the existing query in %s",
    async (view) => {
      render(GlobalDimensionSearch);
      render(DashboardShortcuts, { view });
      const help = screen.getByRole("button", { name: /keyboard shortcuts/i });

      await fireEvent.keyDown(help, { key: "g" });
      const search = await screen.findByPlaceholderText("Search dimensions");
      await waitFor(() => expect(search).toHaveFocus());

      await fireEvent.input(search, { target: { value: "country" } });
      help.focus();
      await fireEvent.keyDown(help, { key: "G" });
      expect(search).toHaveFocus();
      expect(search).toHaveValue("country");
    },
  );
});
