import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { Interval } from "luxon";
import { afterEach, describe, expect, it } from "vitest";
import { FormatPreset } from "@rilldata/web-common/lib/number-formatting/humanizer-types";
import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
import KPITest from "./KPITest.svelte";

afterEach(cleanup);

const measure = {
  name: "total_records",
  displayName: "Total records",
};

const idle = { isError: false, isLoading: false, isFetching: false };

function renderKPI(
  size?: unknown,
  {
    sparkline = "none",
    comparisonOptions = [],
  }: { sparkline?: string; comparisonOptions?: string[] } = {},
) {
  render(KPITest, {
    kpiProps: {
      measure,
      size,
      sparkline,
      comparisonOptions,
      showTimeComparison: comparisonOptions.length > 0,
      hasTimeSeries: true,
      hideTimeRange: true,
      comparisonLabel: undefined,
      timeGrain: undefined,
      timeZone: "UTC",
      interval: Interval.invalid("unset"),
      primaryTotalResult: {
        ...idle,
        data: { data: [{ total_records: 1234 }] },
      },
      comparisonTotalResult: { ...idle, data: undefined },
      primarySparklineResult: { ...idle, data: undefined },
      comparisonSparklineResult: { ...idle, data: undefined },
      // The component's query props are typed as full TanStack results.
    } as never,
  });

  const data = screen.getByRole("button", { name: "total_records KPI data" });
  const card = data.closest(".wrapper");
  return { data, card };
}

describe("KPI size", () => {
  it("renders at the medium size by default", () => {
    const { card, data } = renderKPI();
    expect(card).toHaveAttribute("data-size", "medium");
    expect(data).toHaveTextContent("1,234");
  });

  it.each(["small", "medium", "large", "xlarge"])(
    "renders the %s preset",
    (size) => {
      expect(renderKPI(size).card).toHaveAttribute("data-size", size);
    },
  );

  it("falls back to the medium size for an unknown value", () => {
    expect(renderKPI("huge").card).toHaveAttribute("data-size", "medium");
  });

  // The column beside a right-hand sparkline must widen with the value, or a
  // value that fits at medium is clipped at a larger size.
  it.each([
    ["medium", "150px"],
    ["large", "220px"],
    ["xlarge", "320px"],
  ])(
    "widens the value column beside a right-hand sparkline at the %s size",
    (size, width) => {
      const { data } = renderKPI(size, {
        sparkline: "right",
        comparisonOptions: ["delta", "percent_change"],
      });
      expect(data.getAttribute("style")).toContain(`min(${width}, 100%)`);
    },
  );
});

// A card that compares its measure against a target, the way the KPI grid
// renders a `measure_comparisons` entry.
const revenue = {
  name: "revenue",
  displayName: "Revenue",
  formatPreset: FormatPreset.HUMANIZE,
};

// The target: a currency measure, so it needs its own format.
const budget = {
  name: "budget",
  displayName: "Budget",
  formatPreset: FormatPreset.CURRENCY_USD,
};

// A target computed per dimension value, so it has no single total.
const rollingBudget = {
  name: "rolling_budget",
  displayName: "Rolling budget",
  requiredDimensions: [{ name: "ts", timeGrain: V1TimeGrain.TIME_GRAIN_MONTH }],
};

function renderTargetKPI(
  comparisonMeasure: unknown,
  // A target with no total has no value to compare against, so the provider
  // turns the comparison off.
  showTimeComparison = true,
) {
  const { container } = render(KPITest, {
    kpiProps: {
      measure: revenue,
      comparisonMeasure,
      sparkline: "none",
      comparisonOptions: ["previous", "delta", "percent_change"],
      showTimeComparison,
      hasTimeSeries: true,
      hideTimeRange: true,
      comparisonLabel: "Budget",
      timeGrain: undefined,
      timeZone: "UTC",
      interval: Interval.invalid("unset"),
      primaryTotalResult: { ...idle, data: { data: [{ revenue: 11640 }] } },
      // The provider rewrites the target's value onto the card's measure.
      comparisonTotalResult: { ...idle, data: { data: [{ revenue: 10800 }] } },
      primarySparklineResult: { ...idle, data: undefined },
      comparisonSparklineResult: { ...idle, data: undefined },
    } as never,
  });
  return container;
}

describe("KPI target comparison", () => {
  it("formats the target with the target's own format", () => {
    renderTargetKPI(budget);

    expect(screen.getByText("$10,800")).toBeDefined();
  });

  it("keeps the card measure's format for the delta", () => {
    renderTargetKPI(budget);

    // A difference is in the card measure's unit, not the target's.
    expect(screen.getByText("+840")).toBeDefined();
    expect(screen.queryByText("+$840")).toBeNull();
  });

  it("formats the comparison with the card's measure when there is no target", () => {
    renderTargetKPI(undefined);

    expect(screen.getByText("10,800")).toBeDefined();
    expect(screen.queryByText(/\$/)).toBeNull();
  });

  it("explains in its tooltip that a target with no total is not shown", async () => {
    // Nothing else on the card can say why the comparison is missing.
    const container = renderTargetKPI(rollingBudget, false);
    await fireEvent.pointerEnter(
      container.querySelector(".data-wrapper") as HTMLElement,
    );

    await waitFor(() =>
      expect(document.body.textContent).toContain(
        "The target Rolling budget is computed per dimension value",
      ),
    );
    expect(document.body.textContent).toContain("no comparison is shown");
  });

  it("leaves the tooltip of a target with a total unannotated", async () => {
    const container = renderTargetKPI(budget);
    await fireEvent.pointerEnter(
      container.querySelector(".data-wrapper") as HTMLElement,
    );

    // The note replaces the copy shortcut, so the shortcut being there is the
    // tooltip open without a note.
    await waitFor(() =>
      expect(document.body.textContent).toContain("this value to clipboard"),
    );
    expect(document.body.textContent).not.toContain(
      "computed per dimension value",
    );
  });
});
