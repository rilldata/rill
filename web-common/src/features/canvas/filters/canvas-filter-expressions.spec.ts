import { oneFilterPerMetricsView } from "@rilldata/web-common/features/canvas/filters/canvas-filter-expressions";
import { describe, expect, it } from "vitest";

describe("oneFilterPerMetricsView", () => {
  it("keeps one spelling of each metrics view, in the original order", () => {
    expect(
      oneFilterPerMetricsView({
        targets: "region = 'West'",
        sales_mv: "region = 'West'",
        Sales_MV: "region = 'West'",
        SALES_MV: "region = 'West'",
      }),
    ).toEqual([
      ["targets", "region = 'West'"],
      ["SALES_MV", "region = 'West'"],
    ]);
  });

  it("keeps the spelling the YAML already has", () => {
    expect(
      oneFilterPerMetricsView(
        {
          Sales_MV: "region = 'West'",
          sales_mv: "region = 'West'",
          targets: "region = 'West'",
        },
        ["sales_mv", "Other_MV"],
      ),
    ).toEqual([
      ["sales_mv", "region = 'West'"],
      ["targets", "region = 'West'"],
    ]);
  });
});
