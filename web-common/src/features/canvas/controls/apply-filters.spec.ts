import {
  createAndExpression,
  createBinaryExpression,
  createInExpression,
  createLikeExpression,
  createOrExpression,
  createSubQueryExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import {
  TypeCode,
  V1Operation,
  type MetricsViewSpecDimension,
  type V1Expression,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import {
  normalizeTimeFilters,
  timeFiltersToParams,
} from "../components/time-filters";
import {
  applyControlFilters,
  applyTimeControls,
  withoutTimeControls,
} from "./apply-filters";
import type { AppliedControl } from "./controls";

// A container's filter control, set to `expr` (or not set), optionally limited to `options`.
function filterControl(
  target: string,
  expr: V1Expression | undefined,
  options?: string[],
): AppliedControl {
  return {
    control: { name: target, kind: "filter", target, options },
    level: "container",
    scope: ["section"],
    path: ["rows", 0],
    urlKey: `c.section.${target}`,
    targetKey: `filter:${target}`,
    values: null,
    filter: expr && { expr, inList: false },
  };
}

describe("applyControlFilters", () => {
  const dimensions: MetricsViewSpecDimension[] = [
    { name: "country" },
    { name: "device" },
    { name: "store_id", dataType: { code: TypeCode.CODE_INT64 } },
  ];
  const hasDimension = (name: string) =>
    dimensions.find((d) => d.name === name);
  const usOnly = createInExpression("country", ["US"]);
  const age = createBinaryExpression("age", V1Operation.OPERATION_GT, 18);

  it("replaces the filter bar's conditions on the control's dimension and keeps the others", () => {
    // A measure filter on the dimension is a subquery, which isn't the dimension's own filter.
    const topCountries = createSubQueryExpression(
      "country",
      ["spend"],
      createBinaryExpression("spend", V1Operation.OPERATION_GT, 100),
    );
    const where = createAndExpression([
      age,
      createInExpression("country", ["CA", "MX"]),
      createLikeExpression("country", "%land%"),
      topCountries,
    ]);
    expect(
      applyControlFilters(
        where,
        [filterControl("country", usOnly)],
        hasDimension,
      ),
    ).toEqual(createAndExpression([age, topCountries, usOnly]));
    // The filter bar's expression is not modified.
    expect(where.cond?.exprs).toHaveLength(4);
  });

  it("leaves the filter bar alone for a control that isn't set or whose dimension the metrics view lacks", () => {
    const where = createAndExpression([createInExpression("country", ["CA"])]);
    expect(
      applyControlFilters(
        where,
        [
          filterControl("country", undefined),
          filterControl("os", createInExpression("os", ["android"])),
        ],
        hasDimension,
      ),
    ).toBe(where);
    expect(
      applyControlFilters(
        undefined,
        [filterControl("country", undefined)],
        hasDimension,
      ),
    ).toBeUndefined();
  });

  it("keeps a control with options within them, whatever viewers match or exclude", () => {
    const notUs = createInExpression("country", ["US"], true);
    expect(
      applyControlFilters(
        undefined,
        [filterControl("country", notUs, ["US", "CA", "MX"])],
        hasDimension,
      ),
    ).toEqual(
      createAndExpression([
        notUs,
        createInExpression("country", ["US", "CA", "MX"]),
      ]),
    );
  });

  it("gives the values from YAML the dimension's type", () => {
    // A default and options come from YAML as strings.
    const stores = createInExpression("store_id", ["1"]);
    expect(
      applyControlFilters(
        undefined,
        [filterControl("store_id", stores, ["1", "2"])],
        hasDimension,
      ),
    ).toEqual(
      createAndExpression([
        createInExpression("store_id", [1]),
        createInExpression("store_id", [1, 2]),
      ]),
    );
  });

  it("adds to a filter that isn't a conjunction without taking it apart", () => {
    const either = createOrExpression([
      createInExpression("country", ["CA"]),
      createInExpression("device", ["tablet"]),
    ]);
    expect(
      applyControlFilters(
        either,
        [filterControl("country", usOnly)],
        hasDimension,
      ),
    ).toEqual(createAndExpression([either, usOnly]));
  });

  it("applies each control in turn", () => {
    const phone = createInExpression("device", ["phone"]);
    expect(
      applyControlFilters(
        createAndExpression([createInExpression("device", ["tablet"]), age]),
        [filterControl("country", usOnly), filterControl("device", phone)],
        hasDimension,
      ),
    ).toEqual(createAndExpression([age, usOnly, phone]));
  });
});

describe("withoutTimeControls", () => {
  const range: AppliedControl = {
    control: { name: "range", kind: "time_range" },
    level: "container",
    scope: ["section"],
    path: ["rows", 0],
    urlKey: "c.section.range",
    targetKey: "time_range:",
    values: ["P7D"],
  };

  // The `time_filters` written back when the widget's time state, given the YAML's time filters
  // with the controls applied, changes to `changed`.
  function writeBack(
    yaml: string,
    controls: AppliedControl[],
    changed: (shown: URLSearchParams) => void,
  ) {
    const shown = timeFiltersToParams(
      applyTimeControls(yaml, controls).toString(),
    );
    const params = new URLSearchParams(shown);
    changed(params);
    return normalizeTimeFilters(
      withoutTimeControls(params, shown, timeFiltersToParams(yaml)),
    );
  }

  it("keeps the control's range out of the YAML when another param changes", () => {
    expect(writeBack("", [range], (p) => p.set("grain", "week"))).toBe(
      "grain=week",
    );
    expect(
      writeBack("tr=P30D&grain=day", [range], (p) => p.set("grain", "week")),
    ).toBe("tr=P30D&grain=week");
  });

  it("writes a range picked over the control's", () => {
    expect(writeBack("", [range], (p) => p.set("tr", "P14D"))).toBe(
      "tr=P14D&compare_tr=inherit",
    );
  });

  it("keeps the zone a control's range names out of the YAML", () => {
    const zoned = {
      ...range,
      values: ["W1 as of watermark tz Asia/Kathmandu"],
    };
    // The time state writes the zone it reads from the range as `tz`.
    expect(
      writeBack("tr=P30D&grain=day", [zoned], (p) => {
        p.set("grain", "week");
        p.set("tz", "Asia/Kathmandu");
      }),
    ).toBe("tr=P30D&grain=week");
  });

  it("keeps the zone the YAML sets when a control's range names another", () => {
    const utc = { ...range, values: ["W1 as of watermark tz UTC"] };
    expect(
      writeBack("tr=P30D&grain=day&tz=America/New_York", [utc], (p) => {
        p.set("grain", "week");
        // The time state leaves out the canvas's default zone, UTC here.
        if (p.get("tz") === "UTC") p.delete("tz");
      }),
    ).toBe("tr=P30D&grain=week&tz=America%2FNew_York");
  });

  it("writes the change as is without time controls", () => {
    expect(writeBack("tr=P30D", [], (p) => p.set("grain", "week"))).toBe(
      "tr=P30D&grain=week",
    );
  });
});
