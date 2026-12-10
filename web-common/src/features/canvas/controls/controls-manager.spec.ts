import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type {
  V1CanvasControl,
  V1CanvasSpec,
} from "@rilldata/web-common/runtime-client";
import { get, writable } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ControlsManager } from "./controls-manager";

const goto = vi.hoisted(() => vi.fn(() => Promise.resolve()));
vi.mock("$app/navigation", () => ({ goto }));

const RANGE: V1CanvasControl = {
  name: "time_range",
  kind: "time_range",
  options: ["P7D", "P14D"],
  default: ["P7D"],
};
const PUBLISHER: V1CanvasControl = {
  name: "publisher",
  kind: "filter",
  target: "publisher",
  default: ["Acme"],
  multiple: true,
};

// A container with a time range and a filter control, around a chart whose measures viewers pick.
function canvas(controls: V1CanvasControl[]): V1CanvasSpec {
  return {
    rows: [
      {
        container: {
          name: "deep_dive",
          controls,
          rows: [
            {
              items: [
                {
                  component: "chart",
                  name: "chart",
                  controls: [
                    {
                      name: "measures",
                      kind: "property",
                      target: "measures",
                      multiple: true,
                      options: ["total_bids", "spend"],
                    },
                  ],
                },
              ],
            },
          ],
        },
      },
    ],
  };
}

const SPEC = canvas([RANGE, PUBLISHER]);
const ITEM_PATH = ["rows", 0, "rows", 0, "items", 0, "bar_chart"];
const RANGE_KEY = "c.deep_dive.time_range";
const PUBLISHER_KEY = "c.deep_dive.publisher";
const MEASURES_KEY = "c.chart.measures";
// A filter control's URL value for one publisher, as URLSearchParams writes it.
const publisherParam = (name: string) =>
  new URLSearchParams({ v: `publisher IN ('${name}')` }).toString().slice(2);
const publisherIn = (...names: string[]) => ({
  expr: createInExpression("publisher", names),
  inList: false,
});
// An edit of the canvas isn't the viewer's navigation: no history entry, and the editor keeps its focus.
const QUIET = { replaceState: true, keepFocus: true, noScroll: true };

function setup(search = "", enabled = true) {
  const params = writable(new URLSearchParams(search));
  const flag = writable(enabled);
  const manager = new ControlsManager(writable(SPEC), params, flag);
  return { manager, params, flag };
}

// What each control in effect for the chart is set to: a filter's condition, or the values picked.
function values(manager: ControlsManager) {
  return Object.fromEntries(
    get(manager.forPath(() => ITEM_PATH)).map((c) => [
      c.urlKey,
      c.control.kind === "filter" ? c.filter : c.values,
    ]),
  );
}

describe("ControlsManager", () => {
  beforeEach(() => {
    goto.mockClear();
    window.history.replaceState({}, "", "/canvas?tr=P7D");
  });

  it("gives controls their defaults when the URL doesn't set them", () => {
    const { manager } = setup();
    expect(values(manager)).toEqual({
      // The chart shows the measures its YAML sets.
      [MEASURES_KEY]: null,
      [RANGE_KEY]: ["P7D"],
      [PUBLISHER_KEY]: publisherIn("Acme"),
    });
    expect(get(manager.changed)).toEqual([]);
  });

  it("reads values from the URL and follows it as it changes", () => {
    const { manager, params } = setup(`${RANGE_KEY}=P14D`);
    expect(values(manager)[RANGE_KEY]).toEqual(["P14D"]);
    expect(get(manager.changed).map((c) => c.urlKey)).toEqual([RANGE_KEY]);

    params.set(
      new URLSearchParams({
        [PUBLISHER_KEY]: "publisher IN ('Acme','Globex Inc')",
        [MEASURES_KEY]: "spend",
      }),
    );
    expect(values(manager)).toEqual({
      [MEASURES_KEY]: ["spend"],
      [RANGE_KEY]: ["P7D"],
      [PUBLISHER_KEY]: publisherIn("Acme", "Globex Inc"),
    });
    expect(get(manager.changed).map((c) => c.urlKey)).toEqual([
      PUBLISHER_KEY,
      MEASURES_KEY,
    ]);
  });

  it("treats an empty param as a cleared filter", () => {
    const { manager } = setup(`${PUBLISHER_KEY}=`);
    expect(values(manager)[PUBLISHER_KEY]).toBeUndefined();
    expect(get(manager.changed)).toHaveLength(1);
  });

  it("falls back to the default for a value that isn't an option", () => {
    const { manager } = setup(`${RANGE_KEY}=P3M&${MEASURES_KEY}=revenue`);
    expect(values(manager)).toMatchObject({
      [RANGE_KEY]: ["P7D"],
      [MEASURES_KEY]: null,
    });
    expect(get(manager.changed)).toEqual([]);
  });

  it("writes a changed value to the URL and keeps other params", () => {
    const { manager } = setup();
    const [range] = get(manager.all);
    manager.set(range, { values: ["P14D"] });
    expect(goto).toHaveBeenCalledWith(`?tr=P7D&${RANGE_KEY}=P14D`);
  });

  it("drops the param when a control goes back to its default", () => {
    window.history.replaceState({}, "", `/canvas?tr=P7D&${RANGE_KEY}=P14D`);
    const { manager } = setup(`tr=P7D&${RANGE_KEY}=P14D`);
    const [range] = get(manager.all);
    manager.set(range, { values: ["P7D"] });
    expect(goto).toHaveBeenLastCalledWith("?tr=P7D");
    manager.set(range, { values: null });
    expect(goto).toHaveBeenLastCalledWith("?tr=P7D");
  });

  it("writes a filter's condition, and an empty param when one with a default is cleared", () => {
    const { manager } = setup();
    const filter = get(manager.all)[1];
    manager.set(filter, { values: null, filter: publisherIn("Globex") });
    expect(goto).toHaveBeenLastCalledWith(
      `?tr=P7D&${PUBLISHER_KEY}=${publisherParam("Globex")}`,
    );
    manager.set(filter, { values: null });
    expect(goto).toHaveBeenLastCalledWith(`?tr=P7D&${PUBLISHER_KEY}=`);
  });

  it("builds a change on the last one while that one's navigation is under way", () => {
    // A pivot cell click sets the controls of its row's and its column's dimensions in one go.
    const { manager } = setup();
    const [range, filter] = get(manager.all);
    manager.set(range, { values: ["P14D"] });
    manager.set(filter, { values: null, filter: publisherIn("Globex") });
    expect(goto).toHaveBeenLastCalledWith(
      `?tr=P7D&${RANGE_KEY}=P14D&${PUBLISHER_KEY}=${publisherParam("Globex")}`,
    );
    expect(manager.stateOf(range).values).toEqual(["P14D"]);
  });

  it("reports what viewers do, and stays put when a control is set to what it already is", () => {
    window.history.replaceState({}, "", `/canvas?${RANGE_KEY}=P14D`);
    const onUse = vi.fn();
    const manager = new ControlsManager(
      writable(SPEC),
      writable(new URLSearchParams(`${RANGE_KEY}=P14D`)),
      writable(true),
      () => {},
      onUse,
    );
    const [range, filter] = get(manager.all);

    // A filter chip also reports its state when it closes without a change.
    manager.set(range, { values: ["P14D"] });
    manager.set(filter, { values: null, filter: publisherIn("Acme") });
    expect(goto).not.toHaveBeenCalled();
    expect(onUse).not.toHaveBeenCalled();

    manager.set(filter, { values: null, filter: publisherIn("Globex") });
    expect(onUse).toHaveBeenLastCalledWith("change", filter);
    manager.reset([RANGE_KEY]);
    expect(onUse).toHaveBeenLastCalledWith("reset");
    expect(goto).toHaveBeenCalledTimes(2);
  });

  it("resets the controls of one bar and leaves other URL state", () => {
    window.history.replaceState(
      {},
      "",
      `/canvas?${RANGE_KEY}=P14D&tr=P7D&${PUBLISHER_KEY}=&${MEASURES_KEY}=spend`,
    );
    const { manager } = setup();
    manager.reset([RANGE_KEY, PUBLISHER_KEY]);
    expect(goto).toHaveBeenCalledWith(`?tr=P7D&${MEASURES_KEY}=spend`);
  });

  it("reports the new search before navigating, also when nothing is left", () => {
    window.history.replaceState({}, "", `/canvas?${RANGE_KEY}=P14D`);
    const onNavigate = vi.fn();
    const manager = new ControlsManager(
      writable(SPEC),
      writable(new URLSearchParams(`${RANGE_KEY}=P14D`)),
      writable(true),
      onNavigate,
    );
    manager.reset([RANGE_KEY]);
    expect(onNavigate).toHaveBeenCalledWith("");
    expect(goto).toHaveBeenCalledWith("?");
  });

  describe("after an edit of the canvas", () => {
    it("drops the values of removed and changed controls, and keeps the others", async () => {
      window.history.replaceState(
        {},
        "",
        `/canvas?${RANGE_KEY}=P14D&tr=P7D&${PUBLISHER_KEY}=${publisherParam("Globex")}`,
      );
      const onNavigate = vi.fn();
      const manager = new ControlsManager(
        writable(SPEC),
        writable(new URLSearchParams()),
        writable(true),
        onNavigate,
      );
      const kept = `tr=P7D&${PUBLISHER_KEY}=${publisherParam("Globex")}`;

      manager.forgetEdited(SPEC, canvas([PUBLISHER]));
      expect(onNavigate).toHaveBeenCalledWith(kept);
      expect(goto).toHaveBeenLastCalledWith(`?${kept}`, QUIET);

      // A later edit reads the URL again once the navigation has landed.
      await new Promise((resolve) => setTimeout(resolve));
      goto.mockClear();
      manager.forgetEdited(
        SPEC,
        canvas([{ ...RANGE, options: ["P7D"] }, PUBLISHER]),
      );
      expect(goto).toHaveBeenLastCalledWith(`?${kept}`, QUIET);
    });

    it("also drops the values it is told to, such as ones just saved as defaults", () => {
      window.history.replaceState(
        {},
        "",
        `/canvas?${MEASURES_KEY}=spend&tr=P7D&${PUBLISHER_KEY}=${publisherParam("Globex")}`,
      );
      const { manager } = setup();
      // A field picker's default lives in the widget, so its control reads the same before and after.
      manager.forgetEdited(SPEC, SPEC, [MEASURES_KEY]);
      expect(goto).toHaveBeenCalledWith(
        `?tr=P7D&${PUBLISHER_KEY}=${publisherParam("Globex")}`,
        QUIET,
      );
    });

    it("leaves the URL alone when no control with a value changed", () => {
      window.history.replaceState({}, "", `/canvas?${RANGE_KEY}=P14D`);
      const { manager } = setup();
      manager.forgetEdited(SPEC, { ...SPEC, displayName: "Renamed" });
      manager.forgetEdited(SPEC, canvas([RANGE]));
      manager.forgetEdited(SPEC, SPEC, [MEASURES_KEY]);
      manager.forgetEdited(undefined, canvas([]), [RANGE_KEY]);
      expect(goto).not.toHaveBeenCalled();
    });

    it("forgets the named controls' values without a history entry", () => {
      window.history.replaceState(
        {},
        "",
        `/canvas?${MEASURES_KEY}=spend&tr=P7D&${RANGE_KEY}=P14D`,
      );
      const { manager } = setup();
      manager.forget([MEASURES_KEY, PUBLISHER_KEY]);
      expect(goto).toHaveBeenCalledWith(`?tr=P7D&${RANGE_KEY}=P14D`, QUIET);

      goto.mockClear();
      manager.forget([PUBLISHER_KEY]);
      manager.forget([]);
      expect(goto).not.toHaveBeenCalled();
    });
  });

  it("applies no control while controls are disabled, not even its default", () => {
    const { manager, flag } = setup(`${RANGE_KEY}=P14D`, false);
    expect(get(manager.all)).toEqual([]);
    expect(get(manager.changed)).toEqual([]);
    expect(get(manager.forPath(() => ITEM_PATH))).toEqual([]);
    // Titles still read the declared controls, set to nothing, even to their defaults.
    const unset = get(manager.unsetForPath(() => ITEM_PATH));
    expect(unset.map((c) => c.urlKey)).toContain(RANGE_KEY);
    expect(unset.every((c) => c.values === null && !c.filter)).toBe(true);

    flag.set(true);
    expect(values(manager)[RANGE_KEY]).toEqual(["P14D"]);
  });
});
