import {
  createInExpression,
  createLikeExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  V1TimeGrain,
  type V1Expression,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import {
  controlLabel,
  controlFieldLabels,
  controlOptionLabel,
  controlSummary,
  fillControlPlaceholders,
  inheritedTime,
  timeRangeLabel,
} from "./control-labels";
import type { AppliedControl } from "./controls";

const fieldLabel = (name: string) =>
  ({ total_bids: "Total bids", publisher: "Publisher" })[name] ?? name;

describe("control labels", () => {
  it("names time ranges and grains the way the time picker does", () => {
    expect(timeRangeLabel("P7D")).toBe("Last 7 Days");
    expect(timeRangeLabel("rill-MTD")).toBe("Month to date");
    expect(controlOptionLabel({ kind: "time_grain" }, "week", fieldLabel)).toBe(
      "Week",
    );
  });

  it("uses display names for the fields of a field picker", () => {
    expect(
      controlOptionLabel({ kind: "property" }, "total_bids", fieldLabel),
    ).toBe("Total bids");
  });

  it("labels a filter by its dimension and a time control by its kind, and leaves a field picker bare", () => {
    expect(
      controlLabel({ kind: "filter", target: "publisher" }, fieldLabel),
    ).toBe("Publisher");
    expect(controlLabel({ kind: "time_range" }, fieldLabel)).toBe("Time range");
    expect(controlLabel({ kind: "time_grain" }, fieldLabel)).toBe("Time grain");
    expect(
      controlLabel({ kind: "property", target: "measures" }, fieldLabel),
    ).toBe("");
    // A label the author wrote wins for every kind.
    expect(
      controlLabel(
        { kind: "property", target: "measures", label: "Metric" },
        fieldLabel,
      ),
    ).toBe("Metric");
    expect(
      controlLabel({ kind: "time_range", label: "Period" }, fieldLabel),
    ).toBe("Period");
  });

  it("summarizes a filter the way its chip reads", () => {
    const control = { kind: "filter", target: "publisher" };
    const summary = (expr?: V1Expression) =>
      controlSummary(
        { control, values: null, filter: expr && { expr, inList: false } },
        fieldLabel,
      );
    expect(summary()).toBe("All");
    expect(summary(createInExpression("publisher", ["Acme"]))).toBe("Acme");
    expect(summary(createInExpression("publisher", ["a", "b", "c"]))).toBe(
      "a +2 others",
    );
    expect(summary(createInExpression("publisher", [null, 7]))).toBe(
      "(null) +1 other",
    );
    expect(
      summary(createInExpression("publisher", ["Acme", "Globex"], true)),
    ).toBe("all except Acme +1 other");
    expect(summary(createLikeExpression("publisher", "%corp%"))).toBe(
      "containing “corp”",
    );
    expect(summary(createLikeExpression("publisher", "%corp%", true))).toBe(
      "not containing “corp”",
    );
  });

  it("summarizes a time control by what it is set to, or by what its widgets inherit", () => {
    const range = { kind: "time_range" };
    const grain = { kind: "time_grain" };
    const inherited = inheritedTime({
      timeRange: "P14D",
      timeGrain: V1TimeGrain.TIME_GRAIN_WEEK,
    });
    expect(
      controlSummary(
        { control: range, values: ["P7D"] },
        fieldLabel,
        inherited,
      ),
    ).toBe("Last 7 Days");
    expect(
      controlSummary({ control: range, values: null }, fieldLabel, inherited),
    ).toBe("Last 14 Days");
    expect(
      controlSummary({ control: grain, values: null }, fieldLabel, inherited),
    ).toBe("Week");
    expect(controlSummary({ control: range, values: null }, fieldLabel)).toBe(
      "Inherit from canvas",
    );
  });
});

describe("fillControlPlaceholders", () => {
  function applied(
    control: AppliedControl["control"],
    state: Pick<AppliedControl, "values" | "filter">,
  ): AppliedControl {
    return {
      control,
      ...state,
      level: "item",
      scope: ["chart"],
      path: ["rows", 0, "items", 0],
      urlKey: `c.chart.${control.name}`,
      targetKey: `${control.kind}:${control.target ?? ""}`,
    };
  }
  const unset = { values: null };
  const measure = { name: "measure", kind: "property", target: "y.field" };
  const publisher = { name: "publisher", kind: "filter", target: "publisher" };
  const range = { name: "time_range", kind: "time_range" };
  const spec = { y: { field: "total_bids" } };
  const fill = (text: string, controls: AppliedControl[]) =>
    fillControlPlaceholders(text, controls, spec, fieldLabel, {
      time_range: "P14D",
    });

  it("shows the field the widget's YAML sets while a field picker is on its default", () => {
    expect(fill("{measure} by device", [applied(measure, unset)])).toBe(
      "Total bids by device",
    );
  });

  it("shows what the viewer picked, summarized like the control does", () => {
    expect(
      fill("{measure} by device", [applied(measure, { values: ["spend"] })]),
    ).toBe("spend by device");
    const excluded = {
      values: null,
      filter: {
        expr: createInExpression("publisher", ["Acme", "Globex"], true),
        inList: false,
      },
    };
    expect(
      fill("Bids for {publisher} ({publisher})", [
        applied(publisher, excluded),
      ]),
    ).toBe("Bids for all except Acme +1 other (all except Acme +1 other)");
  });

  it("reads a filter that isn't set as All, and a time control as what the widget inherits", () => {
    expect(fill("Bids for {publisher}", [applied(publisher, unset)])).toBe(
      "Bids for All",
    );
    expect(fill("Bids, {time_range}", [applied(range, unset)])).toBe(
      "Bids, Last 14 Days",
    );
    expect(
      fill("Bids, {time_range}", [applied(range, { values: ["P7D"] })]),
    ).toBe("Bids, Last 7 Days");
  });

  it("reads the container's control while the widget's own of the same name isn't set", () => {
    const container = {
      ...applied(publisher, {
        values: null,
        filter: {
          expr: createInExpression("publisher", ["Acme"]),
          inList: false,
        },
      }),
      level: "container" as const,
    };
    expect(
      fill("Bids for {publisher}", [applied(publisher, unset), container]),
    ).toBe("Bids for Acme");
  });

  it("leaves braces that don't name one of the widget's controls alone", () => {
    const controls = [applied(measure, unset)];
    expect(fill("{other} and {not a name} {}", controls)).toBe(
      "{other} and {not a name} {}",
    );
    expect(fill("{measure}", [])).toBe("{measure}");
    expect(fillControlPlaceholders(undefined, controls, spec, fieldLabel)).toBe(
      undefined,
    );
  });
});

it("uses the same first field label for the viewer and inspector", () => {
  const labels = controlFieldLabels({
    a: {
      state: {
        validSpec: {
          measures: [{ name: "spend", displayName: "Spend" }],
          dimensions: [{ name: "country" }],
        },
      },
    },
    b: {
      state: {
        validSpec: {
          measures: [{ name: "spend", displayName: "Other spend" }],
        },
      },
    },
  });
  expect([...labels]).toEqual([
    ["spend", "Spend"],
    ["country", "country"],
  ]);
});

it("calls a metrics view's time dimension Time unless it has a display name", () => {
  const labels = (displayName: string) =>
    controlFieldLabels({
      a: {
        state: {
          validSpec: {
            timeDimension: "__time",
            dimensions: [{ name: "__time", displayName }],
          },
        },
      },
    }).get("__time");
  expect(labels("__time")).toBe("Time");
  expect(labels("Event date")).toBe("Event date");
});
