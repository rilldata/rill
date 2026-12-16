import {
  createInExpression,
  createLikeExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type {
  V1CanvasControl,
  V1CanvasSpec,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import {
  collectControls,
  controlAppliesTo,
  controlsForPath,
  controlsInEffect,
  controlUrlKey,
  defaultControlState,
  parseControlValue,
  serializeControlValue,
  controlsForScope,
  controlMetricsViews,
  type AppliedControl,
  type ControlFilter,
} from "./controls";

const spec: V1CanvasSpec = {
  rows: [
    {
      items: [
        {
          component: "top",
          name: "top",
          controls: [
            { kind: "property", target: "measures", name: "measures" },
          ],
        },
      ],
    },
    {
      container: {
        name: "section",
        controls: [
          { kind: "filter", target: "publisher", name: "publisher" },
          { kind: "time_grain", name: "time_grain" },
        ],
        rows: [
          {
            items: [
              {
                name: "own",
                controls: [
                  { kind: "filter", target: "publisher", name: "mine" },
                ],
              },
              { name: "plain" },
              {
                name: "ignore_all",
                ignoreAllControls: true,
                controls: [{ kind: "time_grain", name: "time_grain" }],
              },
              { name: "ignore_one", ignoreControls: ["publisher"] },
            ],
          },
        ],
      },
    },
    {
      tabGroup: {
        name: "group",
        tabs: [
          {
            name: "mobile",
            controls: [{ kind: "filter", target: "os", name: "os" }],
            rows: [{ items: [{ name: "in_tab" }] }],
          },
        ],
      },
    },
  ],
};

const keys = (path: (string | number)[]) =>
  controlsForPath(spec, path).map((c) => c.urlKey);

describe("controlsForPath", () => {
  it("resolves an item's own controls, then those of its container or tab", () => {
    expect(keys(["rows", 0, "items", 0, "kpi_grid"])).toEqual([
      "c.top.measures",
    ]);
    expect(keys(["rows", 1, "rows", 0, "items", 1, "bar_chart"])).toEqual([
      "c.section.publisher",
      "c.section.time_grain",
    ]);
    expect(
      keys(["rows", 2, "tabs", 0, "rows", 0, "items", 0, "bar_chart"]),
    ).toEqual(["c.group.mobile.os"]);
  });

  it("keeps its container's control on the same target after an item's own, for while its own isn't set", () => {
    expect(keys(["rows", 1, "rows", 0, "items", 0, "bar_chart"])).toEqual([
      "c.own.mine",
      "c.section.publisher",
      "c.section.time_grain",
    ]);
  });

  it("applies ignore_controls to the container's controls only", () => {
    expect(keys(["rows", 1, "rows", 0, "items", 2, "bar_chart"])).toEqual([
      "c.ignore_all.time_grain",
    ]);
    expect(keys(["rows", 1, "rows", 0, "items", 3, "bar_chart"])).toEqual([
      "c.section.time_grain",
    ]);
  });

  it("returns nothing for a path that isn't on the canvas", () => {
    expect(keys(["rows", 9, "items", 0, "kpi"])).toEqual([]);
    expect(keys(["rows", 1, "rows", 5, "items", 0, "kpi"])).toEqual([]);
    expect(keys(["rows", 2, "tabs", 3, "rows", 0, "items", 0, "kpi"])).toEqual(
      [],
    );
  });
});

describe("controlsInEffect", () => {
  // The widget's own publisher control and its container's, set to these filters.
  const item = (own?: string, container?: string) =>
    controlsForPath(spec, ["rows", 1, "rows", 0, "items", 0, "bar_chart"]).map(
      (c): AppliedControl => {
        const value = c.level === "item" ? own : container;
        return {
          ...c,
          values: null,
          filter: value
            ? {
                expr: createInExpression(c.control.target ?? "", [value]),
                inList: false,
              }
            : undefined,
        };
      },
    );
  const inEffect = (own?: string, container?: string) =>
    controlsInEffect(item(own, container)).map((c) => c.urlKey);

  it("applies the container's control while the widget's own isn't set", () => {
    expect(inEffect(undefined, "Acme")).toEqual([
      "c.own.mine",
      "c.section.publisher",
      "c.section.time_grain",
    ]);
  });

  it("drops the container's control once the widget's own is set", () => {
    expect(inEffect("Globex", "Acme")).toEqual([
      "c.own.mine",
      "c.section.time_grain",
    ]);
  });
});

describe("collectControls", () => {
  it("lists every control once, with its level and where it is declared", () => {
    expect(
      collectControls(spec).map(({ urlKey, level, path }) => ({
        urlKey,
        level,
        path,
      })),
    ).toEqual([
      { urlKey: "c.section.publisher", level: "container", path: ["rows", 1] },
      { urlKey: "c.section.time_grain", level: "container", path: ["rows", 1] },
      {
        urlKey: "c.own.mine",
        level: "item",
        path: ["rows", 1, "rows", 0, "items", 0],
      },
      {
        urlKey: "c.ignore_all.time_grain",
        level: "item",
        path: ["rows", 1, "rows", 0, "items", 2],
      },
      {
        urlKey: "c.group.mobile.os",
        level: "tab",
        path: ["rows", 2, "tabs", 0],
      },
      {
        urlKey: "c.top.measures",
        level: "item",
        path: ["rows", 0, "items", 0],
      },
    ]);
  });

  it("gives a control the same path whether it is collected or resolved for an item", () => {
    const collected = new Map(
      collectControls(spec).map((c) => [c.urlKey, c.path]),
    );
    for (const path of [
      ["rows", 0, "items", 0, "kpi_grid"],
      ["rows", 1, "rows", 0, "items", 0, "bar_chart"],
      ["rows", 2, "tabs", 0, "rows", 0, "items", 0, "bar_chart"],
    ]) {
      for (const control of controlsForPath(spec, path)) {
        expect(control.path).toEqual(collected.get(control.urlKey));
      }
    }
  });
});

describe("single-select filters", () => {
  const multi = {
    kind: "filter",
    target: "publisher",
    name: "publisher",
    multiple: true,
    default: ["Google", "Meta"],
  };
  const resolved = (singleSelectFilters: string[]) =>
    collectControls({
      singleSelectFilters,
      rows: [
        {
          container: {
            name: "section",
            controls: [multi],
            rows: [{ items: [{ name: "chart", controls: [multi] }] }],
          },
        },
      ],
    }).map((c) => c.control);

  it("holds one value when the canvas lists the dimension under single_select", () => {
    for (const control of resolved(["publisher"])) {
      expect(control).toMatchObject({ multiple: false, default: ["Meta"] });
      expect(
        parseControlValue(control, "publisher IN ('Google','Yahoo')"),
      ).toEqual({
        values: null,
        filter: {
          expr: createInExpression("publisher", ["Yahoo"]),
          inList: false,
        },
        valid: true,
      });
    }
    expect(resolved([]).map((c) => c.multiple)).toEqual([true, true]);
  });

  it("drops a default the control excludes instead of including it", () => {
    const [control] = collectControls({
      singleSelectFilters: ["region"],
      rows: [
        {
          container: {
            name: "section",
            controls: [
              {
                kind: "filter",
                target: "region",
                name: "region",
                multiple: true,
                exclude: true,
                default: ["Unknown"],
              },
            ],
            rows: [],
          },
        },
      ],
    }).map((c) => c.control);

    expect(control).toMatchObject({ multiple: false, exclude: false });
    // Unset, so the widgets follow the filter bar.
    expect(defaultControlState(control)).toEqual({
      values: null,
      filter: undefined,
    });
    expect(parseControlValue(control, null).filter).toBeUndefined();
  });

  it("follows it for the widget's own controls too", () => {
    const spec = {
      singleSelectFilters: ["publisher"],
      rows: [{ items: [{ name: "chart", controls: [multi] }] }],
    };
    expect(
      controlsForPath(spec, ["rows", 0, "items", 0, "bar_chart"])[0].control
        .multiple,
    ).toBe(false);
  });
});

describe("URL keys and values", () => {
  it("escapes dots and separators in key parts", () => {
    expect(controlUrlKey(["a.b", "c,d"], "x")).toBe("c.a%2Eb.c%2Cd.x");
  });

  const filter: V1CanvasControl = {
    kind: "filter",
    target: "publisher",
    multiple: true,
  };
  const roundTrip = (control: V1CanvasControl, state: ControlFilter) => {
    const raw = serializeControlValue(control, { values: null, filter: state });
    return { raw, parsed: parseControlValue(control, raw ?? null) };
  };

  it("writes a filter as the filter bar does, for every mode of its chip", () => {
    // A value with a comma or a quote stays one value, and numbers and null keep their type.
    const include = {
      expr: createInExpression("publisher", [
        "Pluto, Inc.",
        "O'Brien",
        7,
        null,
      ]),
      inList: false,
    };
    expect(roundTrip(filter, include)).toEqual({
      raw: "publisher IN ('Pluto, Inc.','O\\'Brien',7,null)",
      parsed: { values: null, filter: include, valid: true },
    });

    const exclude = {
      expr: createInExpression("publisher", ["Acme"], true),
      inList: false,
    };
    expect(roundTrip(filter, exclude)).toEqual({
      raw: "publisher NIN ('Acme')",
      parsed: { values: null, filter: exclude, valid: true },
    });

    const inList = {
      expr: createInExpression("publisher", ["Acme", "Globex"]),
      inList: true,
    };
    expect(roundTrip(filter, inList)).toEqual({
      raw: "publisher IN LIST ('Acme','Globex')",
      parsed: { values: null, filter: inList, valid: true },
    });

    const contains = {
      expr: createLikeExpression("publisher", "%corp%", true),
      inList: false,
    };
    expect(roundTrip(filter, contains)).toEqual({
      raw: "publisher NOT LIKE '%corp%'",
      parsed: { values: null, filter: contains, valid: true },
    });
  });

  it("omits a filter's default and keeps an explicit cleared value", () => {
    const withDefault = { ...filter, default: ["Google"] };
    const google = {
      expr: createInExpression("publisher", ["Google"]),
      inList: false,
    };
    expect(parseControlValue(withDefault, null).filter).toEqual(google);
    expect(
      serializeControlValue(withDefault, { values: null, filter: google }),
    ).toBeUndefined();
    expect(serializeControlValue(withDefault, { values: null })).toBe("");
    expect(parseControlValue(withDefault, "")).toEqual({
      values: null,
      valid: true,
    });
    // Without a default, a cleared filter is the default: nothing to write.
    expect(serializeControlValue(filter, { values: null })).toBeUndefined();
  });

  it("excludes a filter's default values with `exclude`", () => {
    const excluding = { ...filter, default: ["test"], exclude: true };
    expect(parseControlValue(excluding, null).filter).toEqual({
      expr: createInExpression("publisher", ["test"], true),
      inList: false,
    });
  });

  it("takes only one included value for a filter that holds one", () => {
    const single = { ...filter, multiple: false };
    expect(
      parseControlValue(single, "publisher IN ('Acme','Globex')").filter?.expr,
    ).toEqual(createInExpression("publisher", ["Globex"]));
    // Its chip has no exclude or text match.
    for (const raw of ["publisher NIN ('Acme')", "publisher LIKE '%a%'"]) {
      expect(parseControlValue(single, raw)).toEqual({
        values: null,
        valid: false,
      });
    }
  });

  it("falls back to the default for a condition that isn't the control's", () => {
    const withDefault = { ...filter, default: ["Google"] };
    for (const raw of [
      // Another dimension, more than one condition, a comparison, and text that isn't a filter.
      "os IN ('iOS')",
      "publisher IN ('Acme') AND os IN ('iOS')",
      "publisher IN ('Acme') OR publisher IN ('Globex')",
      "publisher GT 'A'",
      "Acme,Globex",
    ]) {
      expect(parseControlValue(withDefault, raw)).toEqual({
        values: null,
        filter: {
          expr: createInExpression("publisher", ["Google"]),
          inList: false,
        },
        valid: false,
      });
    }
  });

  it("falls back to the default for a time range that isn't allowed", () => {
    const range = {
      kind: "time_range",
      options: ["P7D", "P14D"],
      default: ["P7D"],
    };
    expect(parseControlValue(range, "P14D")).toEqual({
      values: ["P14D"],
      valid: true,
    });
    expect(parseControlValue(range, "nope")).toEqual({
      values: ["P7D"],
      valid: false,
    });
    expect(parseControlValue(range, "P7D,P14D").valid).toBe(false);
    expect(parseControlValue(range, "").valid).toBe(false);
    expect(serializeControlValue(range, { values: ["P7D"] })).toBeUndefined();
    expect(serializeControlValue(range, { values: ["P14D"] })).toBe("P14D");
  });

  it("keeps a field picker on the widget's own fields until the URL names others", () => {
    const picker = {
      kind: "property",
      target: "measures",
      multiple: true,
      options: ["spend", "clicks"],
    };
    // The default is whatever the widget's YAML holds, so it has no values of its own.
    expect(parseControlValue(picker, null)).toEqual({
      values: null,
      valid: true,
    });
    expect(parseControlValue(picker, "clicks,spend")).toEqual({
      values: ["clicks", "spend"],
      valid: true,
    });
    expect(parseControlValue(picker, "revenue")).toEqual({
      values: null,
      valid: false,
    });
    expect(serializeControlValue(picker, { values: ["spend"] })).toBe("spend");
    expect(serializeControlValue(picker, { values: null })).toBeUndefined();
  });
});

describe("level and widget selectors", () => {
  const all = collectControls(spec).map((c) => ({
    ...c,
    values: null,
  })) as AppliedControl[];

  it("shows a container's or a tab's controls on its bar, and never an item's", () => {
    const shown = (scope: string[]) =>
      controlsForScope(all, scope).map((c) => c.urlKey);
    expect(shown(["section"])).toEqual([
      "c.section.publisher",
      "c.section.time_grain",
    ]);
    expect(shown(["group", "mobile"])).toEqual(["c.group.mobile.os"]);
    // The tab group itself and the widgets hold no bar of their own here.
    expect(shown(["group"])).toEqual([]);
    expect(shown(["own"])).toEqual([]);
  });

  it("tells whether a control changes widgets on a metrics view", () => {
    const view = { dimensions: [{ name: "publisher" }], timeDimension: "ts" };
    const filter = { kind: "filter", target: "publisher" };
    expect(controlAppliesTo(filter, view)).toBe(true);
    expect(controlAppliesTo({ ...filter, target: "os" }, view)).toBe(false);
    expect(controlAppliesTo(filter, undefined)).toBe(false);
    expect(controlAppliesTo({ kind: "time_range" }, view)).toBe(true);
    expect(
      controlAppliesTo({ kind: "time_grain" }, { dimensions: view.dimensions }),
    ).toBe(false);
  });

  it("uses only widgets whose resolved controls include the control", () => {
    const components = [
      {
        metricsViewName: "outside",
        controls: controlsForPath(spec, ["rows", 0, "items", 0]),
      },
      {
        metricsViewName: "own",
        controls: controlsForPath(spec, ["rows", 1, "rows", 0, "items", 0]),
      },
      {
        metricsViewName: "inside",
        controls: controlsForPath(spec, ["rows", 1, "rows", 0, "items", 1]),
      },
      {
        metricsViewName: "ignored",
        controls: controlsForPath(spec, ["rows", 1, "rows", 0, "items", 2]),
      },
    ].map((c) => ({
      ...c,
      controls: c.controls.map((control) => ({ ...control, values: null })),
    }));
    // The widget with its own publisher control follows the container's while its own isn't set.
    expect(controlMetricsViews(components).get("c.section.publisher")).toEqual([
      "own",
      "inside",
    ]);
    expect(controlMetricsViews(components).get("c.section.time_grain")).toEqual(
      ["own", "inside"],
    );
    expect(
      controlMetricsViews(components).get("c.group.mobile.os"),
    ).toBeUndefined();
  });
});
