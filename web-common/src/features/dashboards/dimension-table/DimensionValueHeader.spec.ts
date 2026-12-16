import { render } from "@testing-library/svelte";
import { readable } from "svelte/store";
import { describe, expect, it, vi } from "vitest";
import { URI_DIMENSION_SUFFIX } from "../dashboard-utils";
import { DIMENSION_TABLE_CONFIG } from "./DimensionTableConfig";
import DimensionValueHeader from "./DimensionValueHeader.svelte";

vi.mock("../state-managers/state-managers", () => ({
  getStateManagers: () => ({
    actions: { sorting: { sortByDimensionValue: () => {} } },
    selectors: {
      sorting: {
        sortedByDimensionValue: readable(false),
        sortedAscending: readable(false),
      },
    },
  }),
}));

function renderValueCell(uri: string) {
  const { container } = render(DimensionValueHeader, {
    context: new Map([["config", DIMENSION_TABLE_CONFIG]]),
    props: {
      totalHeight: 24,
      virtualRowItems: [
        { index: 0, key: 0, start: 0, end: 24, size: 24, lane: 0 },
      ],
      column: { name: "site", label: "Site", type: "VARCHAR" },
      rows: [{ site: "Example", [`site${URI_DIMENSION_SUFFIX}`]: uri }],
      horizontalScrolling: false,
      scrolling: false,
      activeIndex: -1,
    },
  });
  return container;
}

describe("DimensionValueHeader", () => {
  it.each([
    ["https://example.com/a?b=1&c=2", "https://example.com/a?b=1&c=2"],
    ["mailto:team@example.com", "mailto:team@example.com"],
    ["example.com/a", "https://example.com/a"],
  ])("links the URI %s", (uri, expected) => {
    const cell = renderValueCell(uri);
    expect(cell.querySelector("a")?.getAttribute("href")).toBe(expected);
  });

  it.each([
    "javascript:alert(document.domain)",
    "JavaScript:alert(document.domain)",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
  ])("does not link the URI %s", (uri) => {
    const cell = renderValueCell(uri);
    expect(cell.textContent).toContain("Example");
    expect(cell.querySelector("a")).toBeNull();
  });
});
