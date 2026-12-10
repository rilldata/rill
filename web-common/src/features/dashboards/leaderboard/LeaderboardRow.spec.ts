import { render } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import type { LeaderboardItemData } from "./leaderboard-utils";
import LeaderboardRowTest from "./test/LeaderboardRowTest.svelte";

// The row binds its cells' sizes, which Svelte observes with `ResizeObserver`; jsdom has none.
vi.stubGlobal(
  "ResizeObserver",
  class {
    observe() {}
    unobserve() {}
    disconnect() {}
  },
);

function renderRow(dimensionValue: string, uri: string | null) {
  const itemData: LeaderboardItemData = {
    dimensionValue,
    uri,
    values: { impressions: 10 },
    pctOfTotals: { impressions: null },
    prevValues: { impressions: null },
    deltaRels: { impressions: null },
    deltaAbs: { impressions: null },
    selectedIndex: -1,
  };
  const { container } = render(LeaderboardRowTest, {
    props: {
      rowProps: {
        itemData,
        dimensionName: "site",
        isBeingCompared: false,
        filterExcludeMode: false,
        atLeastOneActive: false,
        isTimeComparisonActive: false,
        leaderboardMeasureNames: ["impressions"],
        measuresWithContext: new Set<string>(),
        isValidPercentOfTotal: () => false,
        dimensionColumnWidth: 164,
        toggleDimensionValueSelection: () => {},
        formatters: { impressions: (value) => String(value) },
        tooltipFormatters: { impressions: (value) => String(value) },
      },
    },
  });
  return container.querySelector("tbody tr")!;
}

describe("LeaderboardRow", () => {
  it.each([
    ["https://example.com/a?b=1&c=2", "https://example.com/a?b=1&c=2"],
    ["mailto:team@example.com", "mailto:team@example.com"],
    ["example.com/a", "https://example.com/a"],
  ])("links the URI %s", (uri, expected) => {
    const row = renderRow("Example", uri);
    expect(row.querySelector("a")?.getAttribute("href")).toBe(expected);
  });

  it.each([
    "javascript:alert(document.domain)",
    "JavaScript:alert(document.domain)",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
  ])("does not link the URI %s", (uri) => {
    const row = renderRow("Example", uri);
    expect(row.textContent).toContain("Example");
    expect(row.querySelector("a")).toBeNull();
  });
});
