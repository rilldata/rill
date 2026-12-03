import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import { writable } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CanvasEntity } from "../stores/canvas-entity";
import type { ControlLevelRef } from "./control-edit";
import type { AppliedControl } from "./controls";
import LevelControls from "./LevelControls.svelte";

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

// A time grain control declared on a level, which shows as the buttons Day and Week.
function grain(
  level: AppliedControl["level"],
  scope: string[],
  values: string[] | null = null,
): AppliedControl {
  return {
    control: {
      name: "time_grain",
      kind: "time_grain",
      options: ["day", "week"],
    },
    values,
    level,
    scope,
    path: ["rows", 0],
    urlKey: `c.${scope.join(".")}.time_grain`,
    targetKey: "time_grain:",
  };
}

// A canvas with only the stores the bar reads.
function canvas(
  all: AppliedControl[],
  { enabled = true, changed = [] as AppliedControl[] } = {},
) {
  const reset = vi.fn();
  const entity = {
    controls: {
      enabled: writable(enabled),
      all: writable(all),
      changed: writable(changed),
      hovered: writable(null),
      set: vi.fn(),
      reset,
    },
    exportMode: writable(false),
    _metricsViews: writable({}),
    componentsStore: writable(new Map()),
    timeFilterManager: {
      timeGrain: "TIME_GRAIN_DAY",
      aggregationOptions: ["TIME_GRAIN_DAY"],
    },
    dashboardProvider: { metricsViewsProvider: { availableTimeGrains: [] } },
  } as unknown as CanvasEntity;
  return { entity, reset };
}

const story: ControlLevelRef = {
  kind: "container",
  path: ["rows", 0],
  name: "story",
};
const addButton = () => screen.queryByRole("button", { name: "Add control" });

describe("LevelControls", () => {
  it("shows the controls of its container or tab, and no other level's", () => {
    const { entity } = canvas([
      grain("container", ["story"]),
      grain("container", ["other"]),
      grain("tab", ["story", "first"]),
      grain("item", ["story"]),
    ]);
    render(LevelControls, { canvasEntity: entity, scope: ["story"] });
    expect(
      screen.getAllByRole("button", { name: "Select aggregation grain" }),
    ).toHaveLength(1);
    // Viewers get no button to add a control.
    expect(addButton()).toBeNull();
  });

  it("offers to add a control after the bar in the editor", () => {
    const { entity } = canvas([grain("container", ["story"])]);
    render(LevelControls, {
      canvasEntity: entity,
      scope: ["story"],
      add: story,
    });
    expect(addButton()).toBeTruthy();
  });

  it("leaves a level without controls to its menu", () => {
    const { entity } = canvas([grain("container", ["other"])]);
    const { container } = render(LevelControls, {
      canvasEntity: entity,
      scope: ["story"],
      add: story,
    });
    expect(container.querySelector(".level-controls")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("shows nothing with the canvas_controls flag off", () => {
    const { entity } = canvas([grain("container", ["story"])], {
      enabled: false,
    });
    render(LevelControls, {
      canvasEntity: entity,
      scope: ["story"],
      add: story,
    });
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("resets its own changed controls, and offers it only then", async () => {
    const mine = grain("container", ["story"], ["week"]);
    const other = grain("container", ["other"], ["week"]);
    const unchanged = canvas([mine, other], { changed: [other] });
    const first = render(LevelControls, {
      canvasEntity: unchanged.entity,
      scope: ["story"],
    });
    expect(screen.queryByRole("button", { name: "Reset controls" })).toBeNull();
    first.unmount();

    const { entity, reset } = canvas([mine, other], { changed: [mine, other] });
    render(LevelControls, { canvasEntity: entity, scope: ["story"] });
    await fireEvent.click(
      screen.getByRole("button", { name: "Reset controls" }),
    );
    expect(reset).toHaveBeenCalledWith(["c.story.time_grain"]);
  });
});
