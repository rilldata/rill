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
