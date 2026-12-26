import { mockFilterMenuLayout } from "@rilldata/web-common/features/dashboards/filters/test/filter-test-utils";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { DimensionSearchContext } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/queries.svelte.ts";
import type { V1Expression } from "@rilldata/web-common/runtime-client";
import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AppliedControl } from "./controls";
import FilterControl from "./FilterControl.svelte";

// The chip's value search, answered with `found`. `searched` is what the chip last searched in.
const query = vi.hoisted(() => ({
  found: [] as string[],
  searched: undefined as (() => { manager: unknown }) | undefined,
}));
vi.mock(
  "@rilldata/web-common/features/dashboards/filters/dimension-filters/queries.svelte.ts",
  () => ({
    createDimensionSearchQuery: (
      _client: unknown,
      getArgs: () => { manager: unknown },
    ) => {
      query.searched = getArgs;
      return {
        get current() {
          return { data: query.found, error: null, isFetching: false };
        },
      };
    },
    createDimensionSearchCountQuery: () => ({
      current: { data: undefined, error: null, isFetching: false },
    }),
  }),
);
vi.mock("@rilldata/web-common/runtime-client/v2", async (original) => ({
  ...(await original<
    typeof import("@rilldata/web-common/runtime-client/v2")
  >()),
  useRuntimeClient: () => ({ instanceId: "test" }),
}));

afterEach(cleanup);
beforeEach(() => {
  query.found = ["Acme", "Globex"];
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

// A container's filter control on the publisher dimension, set to `expr` or not set.
function publisher(
  expr: V1Expression | undefined,
  extra: AppliedControl["control"] = {},
): AppliedControl {
  return {
    control: {
      name: "publisher",
      kind: "filter",
      target: "publisher",
      ...extra,
    },
    values: null,
    filter: expr && { expr, inList: false },
    level: "container",
    scope: ["section"],
    path: ["rows", 0],
    urlKey: "c.section.publisher",
    targetKey: "filter:publisher",
  };
}

function show(
  control: AppliedControl,
  otherFilters: (view: string) => V1Expression | undefined = () => undefined,
) {
  const onChange = vi.fn();
  render(FilterControl, {
    control,
    label: "Seller",
    metricsViewNames: ["bids", "wins"],
    otherFilters,
    dimensionType: () => undefined,
    onChange,
  });
  return onChange;
}
const chip = () =>
  screen.getByRole("button", { name: "Open publisher filter" });

describe("FilterControl", () => {
  mockFilterMenuLayout();

  it("shows the control as a filter chip with its label and what it is set to", () => {
    show(
      publisher(createInExpression("publisher", ["Acme", "Globex"], true), {
        multiple: true,
      }),
    );
    expect(chip()).toHaveTextContent("Exclude Seller");
    expect(chip()).toHaveTextContent("Acme");
    expect(chip()).toHaveTextContent("+1 other");
  });

  it("reports the value picked in a control that holds one, and a cleared control", async () => {
    const onChange = show(publisher(createInExpression("publisher", ["Acme"])));
    await fireEvent.click(chip());
    await fireEvent.click(
      await screen.findByRole("menuitemcheckbox", { name: "Globex" }),
    );
    expect(onChange).toHaveBeenLastCalledWith({
      expr: createInExpression("publisher", ["Globex"]),
      inList: false,
    });

    await fireEvent.click(chip());
    const search = screen.getByRole("textbox", {
      name: "publisher search list",
    });
    const clear = await screen.findByRole("button", {
      name: "Clear selection",
    });
    await fireEvent.keyDown(search, { key: "Tab" });
    expect(clear).toHaveFocus();
    await fireEvent.keyDown(clear, { key: "Tab", shiftKey: true });
    expect(search).toHaveFocus();
    await fireEvent.click(clear);
    expect(onChange).toHaveBeenLastCalledWith(undefined);
  });

  it("searches the dimension's values in the metrics views given, within the other filters and its options", () => {
    const device = createInExpression("device", ["phone"]);
    show(publisher(undefined, { options: ["Acme", "Globex"] }), (view) =>
      view === "bids" ? device : undefined,
    );
    const context = query.searched?.().manager as DimensionSearchContext;
    expect(
      Object.keys(context.metricsViewsProvider.dimensionSpecs.publisher ?? {}),
    ).toEqual(["bids", "wins"]);
    const allowed = createInExpression("publisher", ["Acme", "Globex"]);
    expect(context.getOtherDimensionsFilter("publisher", "bids")).toEqual(
      createAndExpression([device, allowed]),
    );
    expect(context.getOtherDimensionsFilter("publisher", "wins")).toEqual(
      createAndExpression([allowed]),
    );
  });
});
