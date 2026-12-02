import {
  createInExpression,
  createLikeExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  V1TimeGrain,
  type V1Expression,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import { parseDocument, type Document } from "yaml";
import {
  addControl,
  controlLevelsForItem,
  controlToYAML,
  draftFromYAML,
  filterBarTimeRanges,
  listLevelItems,
  moveControl,
  moveControlToLevel,
  readControls,
  readPropertyControl,
  removeControl,
  saveControl,
  saveControlDefaults,
  setControlFollowers,
  setPickedFields,
  setPropertyControl,
  propertyForInput,
  syncPropertyControls,
  takenOnLevel,
  updateControl,
  type ControlDraft,
  type PropertyInput,
} from "./control-edit";
import type { AppliedControl } from "./controls";

const YAML = `type: canvas
rows:
  - items:
      - width: 6
        bar_chart:
          metrics_view: bids
          x: { field: publisher }
          y: { field: total_bids }
      - width: 6
        name: bar_chart
        ignore_controls: true
        bar_chart:
          metrics_view: bids
          x: { field: publisher }
          y: { field: total_bids }
  - name: deep_dive
    rows:
      - items:
          - width: 12
            leaderboard:
              metrics_view: bids
              measures: [total_bids]
              dimensions: [domain]
  - name: views
    tabs:
      - label: Records
        rows:
          - items:
              - width: 12
                kpi_grid:
                  metrics_view: bids
                  measures: [total_bids, spend]
`;

const CHART = ["rows", 0, "items", 0];
const LEADERBOARD = ["rows", 1, "rows", 0, "items", 0];
const KPIS = ["rows", 2, "tabs", 0, "rows", 0, "items", 0];

function draft(overrides: Partial<ControlDraft>): ControlDraft {
  return {
    kind: "filter",
    field: "publisher",
    options: [],
    default: [],
    multiple: false,
    exclude: false,
    label: "",
    name: "",
    ...overrides,
  };
}

function json(doc: Document, path: (string | number)[]) {
  return (
    doc.getIn(path) as { toJSON: () => Record<string, unknown> }
  ).toJSON();
}

describe("controlToYAML", () => {
  it("writes a filter's default as a list only when it takes several values", () => {
    const filter = draft({ default: ["Acme", "Globex"] });
    expect(controlToYAML(filter)).toEqual({
      filter: "publisher",
      default: "Acme",
    });
    expect(controlToYAML({ ...filter, multiple: true })).toEqual({
      filter: "publisher",
      default: ["Acme", "Globex"],
      multiple: true,
    });
  });

  it("writes a default that excludes its values only for a filter that takes several", () => {
    const filter = draft({ default: ["test"], exclude: true });
    expect(controlToYAML({ ...filter, multiple: true })).toEqual({
      filter: "publisher",
      default: ["test"],
      exclude: true,
      multiple: true,
    });
    expect(controlToYAML(filter)).toEqual({
      filter: "publisher",
      default: "test",
    });
    expect(
      draftFromYAML(controlToYAML({ ...filter, multiple: true }))?.exclude,
    ).toBe(true);
  });

  it("writes time controls and drops a default that isn't an option", () => {
    expect(
      controlToYAML(
        draft({
          kind: "time_range",
          options: ["P7D", "P4W"],
          default: ["P3M"],
        }),
      ),
    ).toEqual({ time: "range", options: ["P7D", "P4W"] });
    expect(
      controlToYAML(
        draft({
          kind: "time_grain",
          options: ["day", "week"],
          default: ["week"],
          // Only a filter takes several values.
          multiple: true,
        }),
      ),
    ).toEqual({ time: "grain", options: ["day", "week"], default: "week" });
  });

  it("keeps keys the form doesn't own, and replaces the ones it does", () => {
    expect(
      controlToYAML(draft({ label: "Seller" }), {
        filter: "domain",
        label: "Old",
        default: "a.com",
        note: "kept",
      }),
    ).toEqual({ filter: "publisher", label: "Seller", note: "kept" });
  });
});

describe("draftFromYAML", () => {
  it("round-trips a control, with the name its YAML sets", () => {
    const yaml = {
      filter: "publisher",
      name: "pub",
      label: "Publisher",
      options: ["Acme", "Globex"],
      default: ["Acme"],
      multiple: true,
    };
    const parsed = draftFromYAML(yaml);
    expect(parsed).toMatchObject({ kind: "filter", name: "pub" });
    expect(controlToYAML(parsed!)).toEqual(yaml);
    // Without a name in the YAML, none is written.
    expect(draftFromYAML({ time: "range", options: ["P7D"] })?.name).toBe("");
  });

  it("reads a scalar default", () => {
    expect(draftFromYAML({ time: "grain", default: "day" })?.default).toEqual([
      "day",
    ]);
  });

  it("has no form for a field picker, which its field input edits", () => {
    expect(
      draftFromYAML({
        property: "measures",
        options: ["spend"],
        multiple: true,
      }),
    ).toBeNull();
  });
});

describe("editing controls in the document", () => {
  it("adds a control to an item before its component, and names the item", () => {
    const doc = parseDocument(YAML);
    expect(addControl(doc, CHART, draft({}))).toBe(0);
    const item = json(doc, CHART);
    // "bar_chart" is taken by the item next to it.
    expect(Object.keys(item)).toEqual([
      "width",
      "name",
      "controls",
      "bar_chart",
    ]);
    expect(item.name).toBe("bar_chart_2");
    expect(item.controls).toEqual([{ filter: "publisher" }]);
  });

  it("keeps the name of an item that has one", () => {
    const doc = parseDocument(YAML);
    addControl(doc, ["rows", 0, "items", 1], draft({}));
    expect(doc.getIn(["rows", 0, "items", 1, "name"])).toBe("bar_chart");
  });

  it("names a control whose default name is taken at its level", () => {
    const doc = parseDocument(YAML);
    const path = ["rows", 1];
    for (let i = 0; i < 3; i++)
      addControl(doc, path, draft({ field: "domain" }));
    addControl(doc, path, draft({ kind: "time_range", options: ["P7D"] }));
    expect(readControls(doc, path)).toEqual([
      { filter: "domain" },
      { filter: "domain", name: "domain_filter" },
      { filter: "domain", name: "domain_2" },
      { time: "range", options: ["P7D"] },
    ]);
    // A container's controls go before its rows.
    const keys = Object.keys(json(doc, path));
    expect(keys.indexOf("controls")).toBeLessThan(keys.indexOf("rows"));
  });

  it("updates, reorders and removes controls", () => {
    const doc = parseDocument(YAML);
    const path = ["rows", 2, "tabs", 0];
    addControl(doc, path, draft({ kind: "time_grain", options: ["day"] }));
    addControl(doc, path, draft({ name: "pub" }));

    updateControl(doc, path, 1, draft({ name: "pub", label: "Seller" }));
    expect(readControls(doc, path)[1]).toEqual({
      filter: "publisher",
      name: "pub",
      label: "Seller",
    });

    moveControl(doc, path, 1, -1);
    expect(readControls(doc, path).map((c) => Object.keys(c)[0])).toEqual([
      "filter",
      "time",
    ]);
    // Moving past the ends does nothing.
    moveControl(doc, path, 0, -1);
    expect(readControls(doc, path)).toHaveLength(2);

    removeControl(doc, path, 0);
    expect(readControls(doc, path)).toHaveLength(1);
    removeControl(doc, path, 0);
    expect(doc.hasIn([...path, "controls"])).toBe(false);
  });

  it("moves a control from an item to its container", () => {
    const doc = parseDocument(YAML);
    addControl(doc, LEADERBOARD, draft({ field: "domain", label: "Site" }));
    const control = draftFromYAML(readControls(doc, LEADERBOARD)[0])!;

    moveControlToLevel(doc, LEADERBOARD, 0, ["rows", 1], control);
    expect(doc.hasIn([...LEADERBOARD, "controls"])).toBe(false);
    expect(readControls(doc, ["rows", 1])).toEqual([
      { filter: "domain", label: "Site" },
    ]);
  });
});

describe("controlLevelsForItem", () => {
  it("lists an item, then the container or tab it is in", () => {
    const doc = parseDocument(YAML);
    expect(controlLevelsForItem(doc, ["rows", 0, "items", 1])).toEqual([
      { kind: "item", path: ["rows", 0, "items", 1], name: "bar_chart" },
    ]);
    expect(controlLevelsForItem(doc, LEADERBOARD)).toEqual([
      { kind: "item", path: LEADERBOARD, name: "" },
      { kind: "container", path: ["rows", 1], name: "deep_dive" },
    ]);
    expect(controlLevelsForItem(doc, KPIS)).toEqual([
      { kind: "item", path: KPIS, name: "" },
      { kind: "tab", path: ["rows", 2, "tabs", 0], name: "Records" },
    ]);
  });

  it("names an unnamed container as the parser does", () => {
    const doc = parseDocument(YAML);
    doc.deleteIn(["rows", 1, "name"]);
    expect(controlLevelsForItem(doc, LEADERBOARD)[1].name).toBe("container-1");
  });
});

describe("the widgets of a level", () => {
  const LEVEL = `type: canvas
rows:
  - name: story
    controls:
      - filter: publisher
      - time: range
        options: [P7D]
    rows:
      - items:
          - width: 6
            bar_chart:
              title: Bids per publisher
              metrics_view: bids
              x: { field: publisher }
              y: { field: total_bids }
          - width: 6
            markdown:
              content: Notes
          - name: own_filter
            ignore_controls: [publisher]
            controls:
              - filter: publisher
            kpi_grid: { metrics_view: bids, measures: [total_bids] }
          - name: opted_out
            ignore_controls: true
            kpi_grid: { metrics_view: bids, measures: [total_bids] }
          - name: without_publisher
            ignore_controls: [publisher]
            kpi_grid: { metrics_view: bids, measures: [total_bids] }
  - name: views
    tabs:
      - label: Recent
        rows:
          - items:
              - name: recent_kpis
                kpi_grid: { metrics_view: bids, measures: [total_bids] }
`;
  const STORY = ["rows", 0];
  const storyItem = (index: number) => [...STORY, "rows", 0, "items", index];
  const hasMetricsView = (spec: Record<string, unknown>) =>
    typeof spec.metrics_view === "string";
  const list = (path: (string | number)[], kind: "filter" | "time_range") =>
    listLevelItems(
      parseDocument(LEVEL),
      path,
      kind,
      kind === "filter" ? "publisher" : "",
      kind === "filter" ? "publisher" : "time_range",
      hasMetricsView,
    );

  it("lists the widgets a container's or tab's control can change, with whether each follows it", () => {
    expect(list(STORY, "filter")).toEqual([
      {
        path: storyItem(0),
        name: "bar_chart",
        title: "Bids per publisher",
        follows: true,
        hasOwn: false,
      },
      // Its own filter on the dimension is the one it uses.
      {
        path: storyItem(2),
        name: "own_filter",
        title: "own_filter",
        follows: false,
        hasOwn: true,
      },
      {
        path: storyItem(3),
        name: "opted_out",
        title: "opted_out",
        follows: false,
        hasOwn: false,
      },
      {
        path: storyItem(4),
        name: "without_publisher",
        title: "without_publisher",
        follows: false,
        hasOwn: false,
      },
    ]);
    // A time range isn't what the filter-specific opt-outs are about.
    expect(
      list(STORY, "time_range").map((item) => [item.name, item.follows]),
    ).toEqual([
      ["bar_chart", true],
      ["own_filter", true],
      ["opted_out", false],
      ["without_publisher", true],
    ]);
    expect(
      list(["rows", 1, "tabs", 0], "filter").map((item) => item.path),
    ).toEqual([["rows", 1, "tabs", 0, "rows", 0, "items", 0]]);
  });

  it("lists a widget for its own control, even if it ignores its container's", () => {
    expect(list(storyItem(3), "filter")).toMatchObject([
      { name: "opted_out", follows: true, hasOwn: false },
    ]);
    // A widget the control can't change isn't listed.
    expect(list(storyItem(1), "filter")).toEqual([]);
  });

  it("writes which widgets opt out of a control, and lets the others follow it", () => {
    const doc = parseDocument(LEVEL);
    setControlFollowers(doc, STORY, "publisher", [storyItem(0), storyItem(2)]);
    const ignored = (index: number) =>
      json(doc, storyItem(index)).ignore_controls;

    // The key goes before the widget's component.
    expect(Object.keys(json(doc, storyItem(0)))).toEqual([
      "width",
      "ignore_controls",
      "bar_chart",
    ]);
    expect(ignored(0)).toEqual(["publisher"]);
    expect(ignored(2)).toEqual(["publisher"]);
    // A widget that ignored every control now follows this one, and still ignores the others.
    expect(ignored(3)).toEqual(["time_range"]);
    expect(ignored(4)).toBeUndefined();

    // A widget that ignores every control and still opts out stays as it is.
    const again = parseDocument(LEVEL);
    setControlFollowers(again, STORY, "publisher", [storyItem(3)]);
    expect(json(again, storyItem(3)).ignore_controls).toBe(true);
  });

  it("takes a removed control's name out of the widgets' opt-outs", () => {
    const doc = parseDocument(LEVEL);
    doc.setIn(
      [...storyItem(0), "ignore_controls"],
      doc.createNode(["publisher", "time_range"]),
    );

    // The widget's own control shares its name with the container's, which it still ignores.
    removeControl(doc, storyItem(2), 0);
    expect(json(doc, storyItem(2)).ignore_controls).toEqual(["publisher"]);

    removeControl(doc, STORY, 0);
    expect(json(doc, storyItem(0)).ignore_controls).toEqual(["time_range"]);
    expect(doc.hasIn([...storyItem(2), "ignore_controls"])).toBe(false);
    expect(json(doc, storyItem(3)).ignore_controls).toBe(true);
    expect(doc.hasIn([...storyItem(4), "ignore_controls"])).toBe(false);
  });
});

describe("saveControl", () => {
  it("adds, edits and moves a control, with the widgets that opt out of it", () => {
    const doc = parseDocument(YAML);
    const container = ["rows", 1];

    saveControl(doc, undefined, container, draft({ field: "domain" }), [
      LEADERBOARD,
    ]);
    expect(readControls(doc, container)).toEqual([{ filter: "domain" }]);
    expect(json(doc, LEADERBOARD).ignore_controls).toEqual(["domain"]);

    // Edited in place, and the leaderboard follows it again.
    saveControl(
      doc,
      { path: container, index: 0 },
      container,
      draft({ field: "domain", label: "Site" }),
      [],
    );
    expect(readControls(doc, container)).toEqual([
      { filter: "domain", label: "Site" },
    ]);
    expect(doc.hasIn([...LEADERBOARD, "ignore_controls"])).toBe(false);

    // Moved from the widget to its container, where the widget opts out of it.
    addControl(doc, LEADERBOARD, draft({}));
    saveControl(doc, { path: LEADERBOARD, index: 0 }, container, draft({}), [
      LEADERBOARD,
    ]);
    expect(doc.hasIn([...LEADERBOARD, "controls"])).toBe(false);
    expect(readControls(doc, container).map((c) => c.filter)).toEqual([
      "domain",
      "publisher",
    ]);
    expect(json(doc, LEADERBOARD).ignore_controls).toEqual(["publisher"]);
  });
});

describe("takenOnLevel", () => {
  const doc = parseDocument(`type: canvas
rows:
  - name: story
    controls:
      - time: range
        options: [P7D]
      - filter: publisher
        name: pub
    rows:
      - items:
          - name: kpis
            controls:
              - property: measures
                options: [total_bids]
                multiple: true
            kpi_grid: { metrics_view: mv, measures: [total_bids] }
`);

  it("names the control of the level that already changes the same thing", () => {
    const taken = takenOnLevel(doc, ["rows", 0]);
    expect(taken("time_range", "")).toBe("time_range");
    expect(taken("time_grain", "")).toBe("");
    expect(taken("filter", "publisher")).toBe("pub");
    expect(taken("filter", "domain")).toBe("");
    // A widget's field picker takes no filter or time control's place.
    const onItem = takenOnLevel(doc, ["rows", 0, "rows", 0, "items", 0]);
    expect(onItem("filter", "measures")).toBe("");
    expect(onItem("time_range", "")).toBe("");
  });

  it("leaves out the control being edited", () => {
    const taken = takenOnLevel(doc, ["rows", 0], "pub");
    expect(taken("filter", "publisher")).toBe("");
    expect(taken("time_range", "")).toBe("time_range");
  });
});

describe("propertyForInput", () => {
  it("offers a field picker for inputs that hold measures or dimensions", () => {
    expect(propertyForInput("measure", { type: "measure" })).toEqual({
      target: "measure",
      multiple: false,
      allowed: ["measure"],
    });
    expect(
      propertyForInput("columns", {
        type: "multi_fields",
        meta: { allowedTypes: ["measure", "dimension", "time"] },
      }),
    ).toEqual({
      target: "columns",
      multiple: true,
      allowed: ["measure", "dimension"],
    });
    // A table's or pivot's list, whose chips carry settings per column.
    expect(
      propertyForInput("measures", {
        type: "multi_fields_format",
        meta: { allowedTypes: ["measure"] },
      }),
    ).toEqual({ target: "measures", multiple: true, allowed: ["measure"] });
    // A chart axis holds its field under `field`.
    expect(
      propertyForInput("y", {
        type: "positional",
        meta: { chartFieldInput: { type: "measure" } },
      }),
    ).toEqual({ target: "y.field", multiple: false, allowed: ["measure"] });
  });

  it("offers none for other inputs", () => {
    expect(propertyForInput("title", { type: "text" })).toBeNull();
    expect(
      propertyForInput("time_dimension", {
        type: "dimension",
        meta: { timeFieldsOnly: true },
      }),
    ).toBeNull();
    expect(propertyForInput("fields", { type: "multi_fields" })).toBeNull();

    expect(
      propertyForInput("fields", {
        type: "multi_fields",
        meta: { allowedTypes: ["time"] },
      }),
    ).toBeNull();
    expect(
      propertyForInput("x", {
        type: "positional",
        meta: { chartFieldInput: { type: "time" } },
      }),
    ).toBeNull();
  });
});

describe("field pickers", () => {
  const measures: PropertyInput = {
    target: "measures",
    multiple: true,
    allowed: ["measure"],
  };
  const yAxis: PropertyInput = {
    target: "y.field",
    multiple: false,
    allowed: ["measure"],
  };

  it("adds one for a list of fields, naming the item and offering the fields it shows", () => {
    const doc = parseDocument(YAML);
    expect(readPropertyControl(doc, KPIS, "measures")).toBeNull();

    setPropertyControl(doc, KPIS, measures, { options: ["clicks", "spend"] });
    const item = json(doc, KPIS);
    expect(Object.keys(item)).toEqual([
      "width",
      "name",
      "controls",
      "kpi_grid",
    ]);
    expect(item.name).toBe("kpi_grid");
    const control = {
      property: "measures",
      options: ["clicks", "spend", "total_bids"],
      multiple: true,
    };
    expect(item.controls).toEqual([control]);
    expect(readPropertyControl(doc, KPIS, "measures")).toEqual({
      index: 0,
      control,
    });
    expect(readPropertyControl(doc, KPIS, "dimensions")).toBeNull();
  });

  it("sets a list's fields on offer and the ones that show at the start in one edit", () => {
    const doc = parseDocument(YAML);
    doc.setIn(
      [...KPIS, "kpi_grid", "measures"],
      doc.createNode(["total_bids", { name: "spend", label: "Spend ($)" }]),
    );
    setPropertyControl(doc, KPIS, measures, { options: [] });

    // Offered in the order viewers see them; the widget keeps the ones that show, with settings.
    setPickedFields(
      doc,
      KPIS,
      measures,
      ["clicks", "spend", "total_bids"],
      ["spend", "clicks"],
    );
    expect(json(doc, KPIS).controls).toEqual([
      {
        property: "measures",
        options: ["clicks", "spend", "total_bids"],
        multiple: true,
      },
    ]);
    expect(doc.getIn([...KPIS, "kpi_grid", "measures"])?.toString()).toBe(
      doc
        .createNode(["clicks", { name: "spend", label: "Spend ($)" }])
        .toString(),
    );

    // A list always shows a field.
    const before = doc.toString();
    setPickedFields(doc, KPIS, measures, ["clicks"], []);
    expect(doc.toString()).toBe(before);
  });

  it("adds one for a single field at a nested path", () => {
    const doc = parseDocument(YAML);
    setPropertyControl(doc, CHART, yAxis, { options: [] });
    expect(readControls(doc, CHART)).toEqual([
      { property: "y.field", options: ["total_bids"] },
    ]);
  });

  it("keeps how viewers pick a single field when its fields change", () => {
    const doc = parseDocument(YAML);
    setPropertyControl(doc, CHART, yAxis, { options: [], display: "dropdown" });
    setPropertyControl(doc, CHART, yAxis, {
      options: ["spend"],
      label: "Metric",
    });
    expect(readControls(doc, CHART)).toEqual([
      {
        property: "y.field",
        label: "Metric",
        display: "dropdown",
        options: ["spend", "total_bids"],
      },
    ]);
  });

  it("changes the options and label of an existing one in place", () => {
    const doc = parseDocument(YAML);
    addControl(doc, KPIS, draft({}));
    setPropertyControl(doc, KPIS, measures, { options: [] });
    doc.setIn([...KPIS, "controls", 1, "name"], "kpis");

    setPropertyControl(doc, KPIS, measures, {
      options: ["total_bids", "spend", "clicks"],
      label: "KPIs",
    });
    const labeled = {
      property: "measures",
      name: "kpis",
      label: "KPIs",
      options: ["total_bids", "spend", "clicks"],
      multiple: true,
    };
    expect(readControls(doc, KPIS)).toEqual([{ filter: "publisher" }, labeled]);

    // Options alone keep the label; an empty label clears it.
    setPropertyControl(doc, KPIS, measures, {
      options: ["total_bids", "spend"],
    });
    expect(readPropertyControl(doc, KPIS, "measures")?.control).toEqual({
      ...labeled,
      options: ["total_bids", "spend"],
    });
    setPropertyControl(doc, KPIS, measures, { options: [], label: "" });
    expect(readPropertyControl(doc, KPIS, "measures")?.control).toEqual({
      property: "measures",
      name: "kpis",
      options: ["total_bids", "spend"],
      multiple: true,
    });
  });

  describe("after an edit of the widget", () => {
    function withPickers() {
      const doc = parseDocument(YAML);
      addControl(doc, CHART, draft({}));
      setPropertyControl(doc, CHART, yAxis, { options: ["spend"] });
      setPropertyControl(
        doc,
        CHART,
        { target: "x.field", multiple: false, allowed: ["dimension"] },
        { options: ["domain"] },
      );
      return doc;
    }

    it("offers a field the widget now shows", () => {
      const doc = withPickers();
      doc.setIn([...CHART, "bar_chart", "y", "field"], "clicks");
      syncPropertyControls(doc, CHART);
      expect(readControls(doc, CHART)).toEqual([
        { filter: "publisher" },
        { property: "y.field", options: ["spend", "total_bids", "clicks"] },
        { property: "x.field", options: ["domain", "publisher"] },
      ]);
    });

    it("removes the picker of a property that was cleared, and leaves the others", () => {
      const doc = withPickers();
      doc.deleteIn([...CHART, "bar_chart", "y"]);
      syncPropertyControls(doc, CHART);
      expect(readControls(doc, CHART)).toEqual([
        { filter: "publisher" },
        { property: "x.field", options: ["domain", "publisher"] },
      ]);

      doc.deleteIn([...CHART, "controls", 0]);
      doc.deleteIn([...CHART, "bar_chart", "x"]);
      syncPropertyControls(doc, CHART);
      expect(doc.hasIn([...CHART, "controls"])).toBe(false);
    });

    it("removes the picker of an axis that now draws several measures", () => {
      const doc = withPickers();
      doc.setIn(
        [...CHART, "bar_chart", "y", "fields"],
        doc.createNode(["total_bids", "clicks"]),
      );
      syncPropertyControls(doc, CHART);
      expect(readControls(doc, CHART)).toEqual([
        { filter: "publisher" },
        { property: "x.field", options: ["domain", "publisher"] },
      ]);
    });

    it("changes nothing while the options cover what the widget shows", () => {
      const doc = withPickers();
      const before = doc.toString();
      syncPropertyControls(doc, CHART);
      syncPropertyControls(doc, LEADERBOARD);
      expect(doc.toString()).toBe(before);
    });
  });
});

describe("saveControlDefaults", () => {
  const SAVED = `type: canvas
rows:
  - name: story
    controls:
      - filter: publisher
        multiple: true
      - filter: device
        default: phone
      - filter: domain
        name: site
        default: [a.com]
        multiple: true
      - time: range
        options: [P7D, P14D]
    rows:
      - items:
          - name: kpis
            controls:
              - property: measures
                multiple: true
                options: [total_bids, spend, clicks]
            kpi_grid:
              metrics_view: bids
              measures: [total_bids, spend]
          - name: table
            controls:
              - property: columns
                multiple: true
                options: [publisher, total_bids, spend]
            table:
              metrics_view: bids
              columns: [publisher, { name: total_bids, width: 120 }]
          - name: trend
            controls:
              - property: y.field
                options: [total_bids, spend]
            line_chart:
              metrics_view: bids
              x: { field: __time }
              y: { field: total_bids, zeroBasedOrigin: true }
`;
  const STORY = ["rows", 0];
  const item = (index: number) => ["rows", 0, "rows", 0, "items", index];

  function applied(
    control: AppliedControl["control"],
    path: (string | number)[],
    state: Pick<AppliedControl, "values" | "filter">,
  ): AppliedControl {
    return {
      control,
      ...state,
      path,
      level: path.length > 2 ? "item" : "container",
      scope: ["story"],
      urlKey: `c.story.${control.name}`,
      targetKey: `${control.kind}:${control.target ?? ""}`,
    };
  }
  // A filter control of the container, set to a condition on its dimension or cleared.
  const filter = (
    name: string,
    multiple: boolean,
    expr: V1Expression | undefined,
    target = name,
  ) =>
    applied({ name, kind: "filter", target, multiple }, STORY, {
      values: null,
      filter: expr && { expr, inList: false },
    });

  it("writes the values a filter includes as its default: a list if it takes several, else a value", () => {
    const doc = parseDocument(SAVED);
    saveControlDefaults(doc, [
      filter(
        "publisher",
        true,
        createInExpression("publisher", ["Pluto, Inc.", "Globex"]),
      ),
      filter("device", false, createInExpression("device", ["tablet"])),
    ]);
    expect(readControls(doc, STORY).slice(0, 2)).toEqual([
      {
        filter: "publisher",
        multiple: true,
        default: ["Pluto, Inc.", "Globex"],
      },
      { filter: "device", default: "tablet" },
    ]);
  });

  it("removes the default of a filter the viewer cleared, found by its name", () => {
    const doc = parseDocument(SAVED);
    saveControlDefaults(doc, [
      filter("site", true, undefined, "domain"),
      filter("publisher", true, undefined),
    ]);
    expect(readControls(doc, STORY)[2]).toEqual({
      filter: "domain",
      name: "site",
      multiple: true,
    });
    expect(readControls(doc, STORY)[0]).toEqual({
      filter: "publisher",
      multiple: true,
    });
  });

  it("writes the values a filter excludes with `exclude`, leaves one that matches text as it is, and tells which controls it wrote", () => {
    const doc = parseDocument(SAVED);
    const range = applied({ name: "time_range", kind: "time_range" }, STORY, {
      values: ["P14D"],
    });
    const saved = saveControlDefaults(doc, [
      filter(
        "site",
        true,
        createInExpression("domain", ["b.com"], true),
        "domain",
      ),
      filter("publisher", true, createLikeExpression("publisher", "%corp%")),
      // A null can't be written into a list of values.
      filter("device", false, createInExpression("device", [null])),
      range,
      // A control the canvas no longer has.
      filter("unknown", false, createInExpression("unknown", ["x"])),
    ]);
    expect(saved.map((c) => c.control.name)).toEqual(["site", "time_range"]);
    expect(readControls(doc, STORY)).toEqual([
      { filter: "publisher", multiple: true },
      { filter: "device", default: "phone" },
      {
        filter: "domain",
        name: "site",
        default: ["b.com"],
        multiple: true,
        exclude: true,
      },
      { time: "range", options: ["P7D", "P14D"], default: "P14D" },
    ]);

    // Including values again drops `exclude`.
    saveControlDefaults(doc, [
      filter("site", true, createInExpression("domain", ["c.com"]), "domain"),
    ]);
    expect(readControls(doc, STORY)[2]).toEqual({
      filter: "domain",
      name: "site",
      default: ["c.com"],
      multiple: true,
    });
  });

  it("writes a field picker's fields to the widget's property, not to the control", () => {
    const doc = parseDocument(SAVED);
    const picker = (name: string, target: string, multiple: boolean) => ({
      name,
      kind: "property",
      target,
      multiple,
    });
    saveControlDefaults(doc, [
      applied(picker("measures", "measures", true), item(0), {
        values: ["clicks"],
      }),
      applied(picker("columns", "columns", true), item(1), {
        values: ["spend", "total_bids"],
      }),
      applied(picker("y_field", "y.field", false), item(2), {
        values: ["spend"],
      }),
    ]);
    expect(json(doc, [...item(0), "kpi_grid"]).measures).toEqual(["clicks"]);
    // A column with settings of its own keeps them.
    expect(json(doc, [...item(1), "table"]).columns).toEqual([
      "spend",
      { name: "total_bids", width: 120 },
    ]);
    expect(json(doc, [...item(2), "line_chart"]).y).toEqual({
      field: "spend",
      zeroBasedOrigin: true,
    });
    for (const index of [0, 1, 2]) {
      expect(readControls(doc, item(index))[0]).not.toHaveProperty("default");
    }
  });
});

describe("filterBarTimeRanges", () => {
  it("offers the canvas's time_ranges as the filter bar lists them", () => {
    expect(
      filterBarTimeRanges(
        [{ range: "P7D" }, { range: "rill-MTD" }, { range: "inf" }],
        V1TimeGrain.TIME_GRAIN_DAY,
      ),
    ).toEqual(["P7D", "rill-MTD", "inf"]);
  });

  it("offers the default ranges for the smallest grain otherwise", () => {
    const ranges = filterBarTimeRanges([], V1TimeGrain.TIME_GRAIN_DAY);
    expect(ranges).toContain("7D");
    expect(ranges).toContain("MTD");
    expect(ranges).not.toContain("24h");
  });
});
