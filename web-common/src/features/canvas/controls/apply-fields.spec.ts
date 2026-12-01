import { describe, expect, it } from "vitest";
import { applyPropertyControls, propertyFields } from "./apply-fields";
import type { AppliedControl } from "./controls";

function applied(
  control: AppliedControl["control"],
  values: string[] | null,
): AppliedControl {
  return {
    control: { kind: "property", ...control },
    values,
    level: "item",
    scope: ["chart"],
    path: ["rows", 0, "items", 0],
    urlKey: "c.chart.x",
    targetKey: `property:${control.target}`,
  };
}

const spec = {
  metrics_view: "spend",
  title: "spend",
  measure: "spend",
  x: { field: "device" },
  y: { field: "spend", fields: ["spend", "clicks"] },
  columns: ["device", { name: "spend", width: 10 }],
  sort_by: "spend",
};

describe("applyPropertyControls", () => {
  it("returns the same spec while its controls are on their defaults", () => {
    const unset = applied({ target: "columns", multiple: true }, null);
    expect(applyPropertyControls(spec, [])).toBe(spec);
    expect(applyPropertyControls(spec, [unset])).toBe(spec);
    expect(applyPropertyControls(undefined, [unset])).toBeUndefined();
  });

  it("replaces a list of fields with the fields viewers picked", () => {
    const many = applied({ target: "columns", multiple: true }, [
      "country",
      "clicks",
    ]);
    expect(applyPropertyControls(spec, [many])).toEqual({
      ...spec,
      columns: ["country", "clicks"],
    });
    // The YAML spec is never modified.
    expect(spec.columns).toHaveLength(2);
  });

  it("keeps the settings of a field the list has an entry for", () => {
    const many = applied({ target: "columns", multiple: true }, [
      "spend",
      "clicks",
    ]);
    expect(applyPropertyControls(spec, [many]).columns).toEqual([
      { name: "spend", width: 10 },
      "clicks",
    ]);
  });

  it("sets a single field, and only at the control's property", () => {
    const one = applied({ target: "measure" }, ["impressions"]);
    expect(applyPropertyControls(spec, [one])).toEqual({
      ...spec,
      measure: "impressions",
    });
  });

  it("sets a field at a nested path and keeps the rest of the object", () => {
    const axis = applied({ target: "y.field" }, ["impressions"]);
    const result = applyPropertyControls(spec, [axis]);
    expect(result.y).toEqual({
      field: "impressions",
      fields: ["spend", "clicks"],
    });
    expect(result.x).toBe(spec.x);
  });

  it("gives a chart axis the type of the field picked for it", () => {
    const pick = (x: Record<string, unknown>, field: string) =>
      applyPropertyControls(
        { x, y: { field: "spend", type: "quantitative" } },
        [applied({ target: "x.field" }, [field])],
        "ts",
      ).x;
    // A dimension on an axis drawn over time makes it nominal, showing as many values as a
    // new chart's dimension axis unless the axis sets a limit.
    expect(pick({ field: "ts", type: "temporal" }, "device")).toEqual({
      field: "device",
      type: "nominal",
      limit: 20,
    });
    expect(pick({ field: "ts", type: "temporal", limit: 5 }, "device")).toEqual(
      { field: "device", type: "nominal", limit: 5 },
    );
    // The time dimension makes a nominal axis temporal and drops its sort.
    const sorted = { field: "device", type: "nominal", sort: "-y" };
    expect(pick(sorted, "ts")).toEqual({ field: "ts", type: "temporal" });
    // A pick of the same kind keeps the axis's type and sort.
    expect(pick(sorted, "country")).toEqual({
      field: "country",
      type: "nominal",
      sort: "-y",
    });
  });

  it("leaves filter and time controls to the queries", () => {
    const filter: AppliedControl = {
      ...applied({ target: "device" }, ["phone"]),
      control: { kind: "filter", target: "device" },
    };
    expect(applyPropertyControls(spec, [filter])).toBe(spec);
  });
});

describe("propertyFields", () => {
  it("reads the fields a spec sets at a property's path", () => {
    expect(propertyFields(spec, "measure")).toEqual(["spend"]);
    expect(propertyFields(spec, "y.field")).toEqual(["spend"]);
    expect(propertyFields(spec, "y.fields")).toEqual(["spend", "clicks"]);
    // An entry with settings of its own counts by its name.
    expect(propertyFields(spec, "columns")).toEqual(["device", "spend"]);
  });

  it("reads nothing where the spec sets no field", () => {
    expect(propertyFields(spec, "color.field")).toEqual([]);
    expect(propertyFields(spec, "x.field.name")).toEqual([]);
    expect(propertyFields({ measures: [] }, "measures")).toEqual([]);
    expect(propertyFields(undefined, "measures")).toEqual([]);
  });
});
