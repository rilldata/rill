import type { DimensionSearchContext } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/queries.svelte.ts";
import {
  createAndExpression,
  createInExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { tick } from "svelte";
import { writable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CanvasEntity } from "../stores/canvas-entity";
import ControlBar from "./ControlBar.svelte";
import type { AppliedControl } from "./controls";

// The filter chip's value search, answered with two publishers. `searched` is what the chip
// last searched in.
const query = vi.hoisted(() => ({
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
        current: { data: ["Acme", "Globex"], error: null, isFetching: false },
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
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

function applied(
  control: AppliedControl["control"],
  state: Pick<AppliedControl, "values" | "filter"> = { values: null },
): AppliedControl {
  return {
    control,
    ...state,
    level: "container",
    scope: ["section"],
    path: ["rows", 0],
    urlKey: `c.section.${control.name}`,
    targetKey: `${control.kind}:${control.target ?? ""}`,
  };
}
const publisher = (state?: Pick<AppliedControl, "values" | "filter">) =>
  applied(
    { name: "publisher", kind: "filter", target: "publisher", label: "Seller" },
    state,
  );
const grain = (options = ["day", "week"]) =>
  applied({ name: "time_grain", kind: "time_grain", options });

// A canvas with only what the bar reads.
function canvas(overrides: Record<string, unknown> = {}) {
  const set = vi.fn();
  const entity = {
    controls: {
      enabled: writable(true),
      changed: writable([]),
      hovered: writable(null),
      set,
    },
    exportMode: writable(false),
    _metricsViews: writable({}),
    componentsStore: writable(new Map()),
    // The canvas's time: what a time control's widgets show while it isn't set.
    timeFilterManager: {
      timeGrain: "TIME_GRAIN_DAY",
      aggregationOptions: ["TIME_GRAIN_DAY", "TIME_GRAIN_WEEK"],
    },
    expressionFilterManager: { getOtherDimensionsFilter: () => undefined },
    dashboardProvider: { metricsViewsProvider: { availableTimeGrains: [] } },
    ...overrides,
  } as unknown as CanvasEntity;
  return { entity, set };
}
// Opens the grain picker, the filter bar's own, and returns its options.
async function openGrainPicker() {
  await fireEvent.click(
    screen.getByRole("button", { name: "Select aggregation grain" }),
  );
  return (await screen.findAllByRole("menuitemcheckbox")).map((item) =>
    item.textContent?.trim(),
  );
}

describe("ControlBar", () => {
  it("sets what viewers pick on the canvas: a filter's condition, or a time control's value", async () => {
    const { entity, set } = canvas();
    const controls = [publisher(), grain()];
    render(ControlBar, { controls, canvasEntity: entity });

    await openGrainPicker();
    await fireEvent.click(
      screen.getByRole("menuitemcheckbox", { name: "week" }),
    );
    expect(set).toHaveBeenLastCalledWith(controls[1], { values: ["week"] });

    // The filter holds one value, so picking it applies it.
    await fireEvent.click(
      screen.getByRole("button", { name: "Open publisher filter" }),
    );
    await fireEvent.click(
      await screen.findByRole("menuitemcheckbox", { name: "Globex" }),
    );
    expect(set).toHaveBeenLastCalledWith(controls[0], {
      values: null,
      filter: {
        expr: createInExpression("publisher", ["Globex"]),
        inList: false,
      },
    });
  });

  it("reads a filter's values from the widgets it applies to whose metrics view has its dimension, within the filter bar", async () => {
    const control = publisher();
    const inherited = writable([control]);
    // The filter bar filters another dimension of "inside".
    const device = createInExpression("device", ["phone"]);
    const { entity } = canvas({
      _metricsViews: writable({
        inside: {
          state: { validSpec: { dimensions: [{ name: "publisher" }] } },
        },
        outside: {
          state: { validSpec: { dimensions: [{ name: "publisher" }] } },
        },
        other: { state: { validSpec: { dimensions: [{ name: "device" }] } } },
      }),
      componentsStore: writable(
        new Map([
          ["affected", { metricsViewName: "inside", controls: inherited }],
          // In the container too, but its metrics view has no such dimension to read values from.
          ["unfiltered", { metricsViewName: "other", controls: inherited }],
          [
            "unaffected",
            { metricsViewName: "outside", controls: writable([]) },
          ],
        ]),
      ),
      expressionFilterManager: {
        getOtherDimensionsFilter: (name: string, view: string) =>
          name === "publisher" && view === "inside" ? device : undefined,
      },
    });
    const views = () => {
      const context = query.searched?.().manager as DimensionSearchContext;
      return Object.keys(
        context.metricsViewsProvider.dimensionSpecs.publisher ?? {},
      );
    };
    const bar = render(ControlBar, {
      controls: [control],
      canvasEntity: entity,
    });
    expect(views()).toEqual(["inside"]);
    const context = query.searched?.().manager as DimensionSearchContext;
    expect(context.getOtherDimensionsFilter("publisher", "inside")).toEqual(
      createAndExpression([device]),
    );

    inherited.set([]);
    await tick();
    expect(views()).toEqual([]);
    bar.unmount();

    // A widget's own control reads the values of the widget's metrics view.
    render(ControlBar, {
      controls: [control],
      canvasEntity: entity,
      metricsViewName: "outside",
    });
    expect(views()).toEqual(["outside"]);
  });

  it("offers inheriting and the control's grains that the time range allows", async () => {
    const { entity, set } = canvas();
    const control = grain(["hour", "day", "week"]);
    render(ControlBar, { controls: [control], canvasEntity: entity });
    expect(await openGrainPicker()).toEqual([
      "Inherit from canvas",
      "day",
      "week",
    ]);
    await fireEvent.click(
      screen.getByRole("menuitemcheckbox", { name: "Inherit from canvas" }),
    );
    expect(set).toHaveBeenLastCalledWith(control, { values: null });
  });

  it("doesn't offer inheriting for a grain control with a default", async () => {
    const { entity } = canvas();
    const control = applied(
      {
        name: "time_grain",
        kind: "time_grain",
        options: ["day", "week"],
        default: ["week"],
      },
      { values: ["week"] },
    );
    render(ControlBar, { controls: [control], canvasEntity: entity });
    expect(await openGrainPicker()).toEqual(["day", "week"]);
  });

  it("shows the grain its widgets use: the canvas's, or the widget's own", () => {
    const { entity } = canvas();
    const bar = render(ControlBar, {
      controls: [grain()],
      canvasEntity: entity,
    });
    expect(
      screen.getByRole("button", { name: "Select aggregation grain" }),
    ).toHaveTextContent("by day");
    bar.unmount();

    render(ControlBar, {
      controls: [grain()],
      canvasEntity: entity,
      timeFilters: {
        timeGrain: "TIME_GRAIN_WEEK",
        aggregationOptions: ["TIME_GRAIN_DAY", "TIME_GRAIN_WEEK"],
      } as unknown as TimeFilterManager,
    });
    expect(
      screen.getByRole("button", { name: "Select aggregation grain" }),
    ).toHaveTextContent("by week");
  });

  it("reads as text in an export, where there is nothing to click", () => {
    const { entity } = canvas({
      exportMode: writable(true),
      timeFilterManager: {
        timeGrain: "TIME_GRAIN_WEEK",
        aggregationOptions: [],
      },
    });
    const excluded = {
      values: null,
      filter: {
        expr: createInExpression("publisher", ["Acme"], true),
        inList: false,
      },
    };
    const { container } = render(ControlBar, {
      controls: [publisher(excluded), grain()],
      canvasEntity: entity,
    });
    expect(screen.queryByRole("button")).toBeNull();
    expect(
      [...container.querySelectorAll("span")].map((span) => span.textContent),
    ).toEqual(["Seller: all except Acme", "Time grain: Week"]);
  });
});
