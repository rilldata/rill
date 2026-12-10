import {
  escapeVegaLiteTitles,
  escapeVegaString,
  sanitizeFieldName,
} from "@rilldata/web-common/components/vega/util";
import type { Scene, View } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import type { TopLevelSpec } from "vega-lite";
import type { VisualizationSpec } from "svelte-vega";
import { beforeAll, describe, expect, it } from "vitest";
import { generateVLMultiMetricChartSpec } from "./cartesian/multi-metric-chart";
import { generateVLStackedBarChartSpec } from "./cartesian/stacked-bar/default";
import { generateVLStackedBarNormalizedSpec } from "./cartesian/stacked-bar/normalized";
import { chartData, stubCanvasContext } from "./cartesian/test-fixtures";
import type { CircularChartSpec } from "./circular/CircularChartProvider";
import { PERCENT_OF_TOTAL_FIELD, TOTAL_DOMAIN_KEY } from "./circular/constants";
import { generateVLPieChartSpec } from "./circular/pie";
import { generateVLComboChartSpec } from "./combo/spec";
import { resolveEphemeralMeasureSpec } from "./ephemeral-measures";
import { generateVLFunnelChartSpec } from "./funnel/spec";
import { generateVLHeatmapSpec } from "./heatmap/spec";

// Measure display names are free text from metrics views and authored specs.
// The builders splice them into Vega expressions (legend `labelExpr`, `calculate`),
// and Vega-Lite turns tooltip titles into expression keys,
// so each must reach the chart verbatim instead of being parsed as expression code.
// Vega-Lite also quotes axis and legend titles in each mark's ARIA description,
// which VegaLiteRenderer escapes too (`escapeVegaLiteTitles`).
const DISPLAY_NAMES = {
  post_count: `Owner's "share" \\ ' + upper('injected') + '`,
  comment_count: `It's a 'comment'\ncount`,
};

function data() {
  const result = chartData();
  for (const [name, displayName] of Object.entries(DISPLAY_NAMES)) {
    result.fields[name] = { name, displayName };
  }
  return result;
}

const rows = [
  { post_title: "First", post_count: 3, comment_count: 5 },
  { post_title: "Second", post_count: 2, comment_count: 1 },
];

// The app runs Vega expressions through the default compiler or, where a strict CSP
// forbids it, through the interpreter (`useExpressionInterpreter`); both must treat names as data.
const EXPRESSION_MODES = [
  { mode: "the expression compiler", interpreter: false },
  { mode: "the expression interpreter", interpreter: true },
];

/** Compiles and runs a generated spec the way the app does, failing on any Vega error. */
async function runChart(
  spec: VisualizationSpec,
  {
    interpreter,
    values = rows,
    measures = Object.keys(DISPLAY_NAMES),
  }: {
    interpreter: boolean;
    values?: Record<string, unknown>[];
    measures?: string[];
  },
) {
  const { compile } = await import("vega-lite");
  const vega = await import("vega");
  // The app registers a formatter per measure for tooltips (see Chart.svelte).
  for (const measure of measures) {
    vega.expressionFunction(sanitizeFieldName(measure), (value: unknown) =>
      String(value),
    );
  }

  const errors: unknown[] = [];
  // VegaLiteRenderer escapes tooltip titles before Vega-Lite compiles them.
  const compiled = compile(escapeVegaLiteTitles(spec) as TopLevelSpec).spec;
  const view = new vega.View(
    vega.parse(compiled, undefined, { ast: interpreter }),
    {
      renderer: "none",
      ...(interpreter && { expr: expressionInterpreter }),
    },
  )
    .logger(
      vega.logger(vega.Error, "error", (_method, _level, args) => {
        errors.push(...Array.from(args as ArrayLike<unknown>));
      }),
    )
    .width(400)
    .height(200);
  view.data("metrics-view", values);
  await view.runAsync();
  expect(errors).toEqual([]);
  // Every row of every dataset the compiled spec declares.
  const rowsOf = () =>
    (compiled.data ?? []).flatMap(
      ({ name }) => view.data(name) as Record<string, unknown>[],
    );
  return { view, rowsOf };
}

/** `field` of every row that has it, keyed by `key(row)`; derived datasets repeat rows. */
function valuesBy(
  rows: Record<string, unknown>[],
  field: string,
  key: (row: Record<string, unknown>) => string,
): Record<string, unknown> {
  return Object.fromEntries(
    rows.filter((row) => field in row).map((row) => [key(row), row[field]]),
  );
}

/** Text of every legend label the view drew. */
function legendLabels(view: View): string[] {
  // At runtime `scenegraph()` returns the Scenegraph wrapper, not the root mark.
  const { root } = view.scenegraph() as unknown as { root: Scene };
  const labels: string[] = [];
  const visit = (node: Record<string, unknown>) => {
    if (node.role === "legend-label") {
      for (const item of node.items as Array<{ text: string }>) {
        labels.push(item.text);
      }
      return;
    }
    for (const child of (node.items as Record<string, unknown>[]) ?? []) {
      visit(child);
    }
  };
  visit(root as unknown as Record<string, unknown>);
  return labels;
}

/** Keys of every tooltip the view computed for its marks. */
function tooltipKeys(view: View): string[] {
  const { root } = view.scenegraph() as unknown as { root: Scene };
  const keys = new Set<string>();
  const visit = (node: Record<string, unknown>) => {
    const tooltip = node.tooltip;
    if (tooltip && typeof tooltip === "object") {
      Object.keys(tooltip).forEach((key) => keys.add(key));
    }
    for (const child of (node.items as Record<string, unknown>[]) ?? []) {
      visit(child);
    }
  };
  visit(root as unknown as Record<string, unknown>);
  return [...keys];
}

describe.each(EXPRESSION_MODES)(
  "display names under $mode",
  ({ interpreter }) => {
    // The spec builders and Vega both measure text on a canvas, which jsdom lacks.
    beforeAll(() => stubCanvasContext());

    it("shows tooltip titles verbatim", async () => {
      // Stacked bars title the hover tooltip with each color value, which is data.
      const regions = [`East \\`, `West "x"`];
      const spec = generateVLStackedBarChartSpec(
        {
          metrics_view: "reddit_posts",
          color: { field: "region", type: "nominal" },
          x: { field: "post_title", type: "nominal" },
          y: { field: "post_count", type: "quantitative" },
        },
        { ...data(), domainValues: { region: regions } },
      );
      const { view } = await runChart(spec, {
        interpreter,
        values: regions.map((region) => ({
          post_title: "First",
          region,
          post_count: 3,
        })),
      });
      expect(tooltipKeys(view)).toEqual(
        expect.arrayContaining([DISPLAY_NAMES.post_count, ...regions]),
      );
    });

    it("shows multi-metric legend labels verbatim", async () => {
      const spec = generateVLMultiMetricChartSpec(
        {
          metrics_view: "reddit_posts",
          color: { field: "rill_measures", type: "value" },
          x: { field: "post_title", type: "nominal" },
          y: {
            field: "post_count",
            fields: ["post_count", "comment_count"],
            type: "quantitative",
          },
        },
        data(),
        "grouped_bar",
      );
      const { view } = await runChart(spec, { interpreter });
      expect(legendLabels(view).sort()).toEqual(
        Object.values(DISPLAY_NAMES).sort(),
      );
    });

    it("shows combo legend labels verbatim", async () => {
      const spec = generateVLComboChartSpec(
        {
          metrics_view: "reddit_posts",
          x: { field: "post_title", type: "nominal" },
          y1: { field: "post_count", type: "quantitative", mark: "bar" },
          y2: { field: "comment_count", type: "quantitative", mark: "line" },
        },
        data(),
      );
      const { view } = await runChart(spec, { interpreter });
      expect(legendLabels(view).sort()).toEqual(
        Object.values(DISPLAY_NAMES).sort(),
      );
    });

    it("labels multi-measure funnel rows verbatim", async () => {
      const spec = generateVLFunnelChartSpec(
        {
          metrics_view: "reddit_posts",
          breakdownMode: "measures",
          measure: {
            field: "post_count",
            fields: ["post_count", "comment_count"],
            type: "quantitative",
          },
          color: "name",
        },
        data(),
      );
      const { rowsOf } = await runChart(spec, { interpreter });
      const labels = new Set(rowsOf().map((row) => row.measure_label));
      labels.delete(undefined);
      expect([...labels].sort()).toEqual(Object.values(DISPLAY_NAMES).sort());
    });
  },
);

// Measure names reach the builders' expressions as `datum['<name>']` and as string literals.
// Ad hoc measures in a canvas spec carry their own names, so each name must stay a property name:
// spliced in raw, the first one closes the property access and adds 3 to every computed value
// (the rows also carry `post_count` so the injected code has something to read),
// and the second one ends the string literal with a backslash before its quote.
const POSTS = `post_count'] + length(sequence(0, 3)) + datum['post_count`;
const COMMENTS = `comment_count\\' + upper('x') + '`;
const HOSTILE_DISPLAY_NAMES = { [POSTS]: "Posts", [COMMENTS]: "Comments" };

function hostileData() {
  const result = chartData({ colorValues: ["East", "West"] });
  for (const [name, displayName] of Object.entries(HOSTILE_DISPLAY_NAMES)) {
    result.fields[name] = { name, displayName };
  }
  return result;
}

describe.each(EXPRESSION_MODES)(
  "measure names and stage values under $mode",
  ({ interpreter }) => {
    beforeAll(() => stubCanvasContext());
    const measures = [POSTS, COMMENTS];

    it("computes normalized stacked bar shares", async () => {
      const spec = generateVLStackedBarNormalizedSpec(
        {
          metrics_view: "reddit_posts",
          color: { field: "region", type: "nominal" },
          x: { field: "post_title", type: "nominal" },
          y: { field: POSTS, type: "quantitative" },
        },
        hostileData(),
      );
      const { rowsOf } = await runChart(spec, {
        interpreter,
        measures,
        values: [
          { post_title: "First", region: "East", post_count: 3, [POSTS]: 3 },
          { post_title: "First", region: "West", post_count: 1, [POSTS]: 1 },
          { post_title: "Second", region: "East", post_count: 2, [POSTS]: 2 },
        ],
      });
      expect(
        valuesBy(
          rowsOf(),
          "percentage",
          (row) => `${String(row.post_title)} ${String(row.region)}`,
        ),
      ).toEqual({ "First East": 0.75, "First West": 0.25, "Second East": 1 });
    });

    it("computes pie percentages for an ad hoc measure", async () => {
      const config: CircularChartSpec = {
        metrics_view: "reddit_posts",
        adhoc_measures: [
          { name: POSTS, display_name: "Posts", expression: "post_count" },
        ],
        measure: { field: POSTS, type: "quantitative" },
        color: { field: "region", type: "nominal" },
        labels: { show: true, format: "percent" },
      };
      const data = hostileData();
      // As the chart provider does, describe the ad hoc measure from its definition.
      data.fields[POSTS] = resolveEphemeralMeasureSpec(config, POSTS);
      data.domainValues = {
        [TOTAL_DOMAIN_KEY]: [10],
        region: ["East", "West"],
      };

      const { rowsOf } = await runChart(generateVLPieChartSpec(config, data), {
        interpreter,
        measures,
        values: [
          { region: "East", post_count: 6, [POSTS]: 6 },
          { region: "West", post_count: 4, [POSTS]: 4 },
        ],
      });
      expect(
        valuesBy(rowsOf(), PERCENT_OF_TOTAL_FIELD, (row) => String(row.region)),
      ).toEqual({ East: 0.6, West: 0.4 });
    });

    it("computes funnel widths and percentages", async () => {
      const spec = generateVLFunnelChartSpec(
        {
          metrics_view: "reddit_posts",
          stage: { field: "post_title", type: "nominal" },
          measure: { field: POSTS, type: "quantitative" },
          color: "stage",
        },
        hostileData(),
      );
      const { rowsOf } = await runChart(spec, {
        interpreter,
        measures,
        values: [
          { post_title: "Visit", [POSTS]: 10 },
          { post_title: "Signup", [POSTS]: 5 },
          { post_title: "Buy", [POSTS]: 2 },
        ],
      });
      const stage = (row: Record<string, unknown>) => String(row.post_title);
      expect(valuesBy(rowsOf(), "funnel_width", stage)).toEqual({
        Visit: 10,
        Signup: 5,
        Buy: 2,
      });
      expect(valuesBy(rowsOf(), "pct_of_top_num", stage)).toEqual({
        Visit: 100,
        Signup: 50,
        Buy: 20,
      });
    });

    it("orders a funnel by stage values with quotes, backslashes and line breaks", async () => {
      // A custom stage order lists dimension values, which are data.
      const stages = ["Visit", `Sign "up" \\now`, "Buy\nnow"];
      const spec = generateVLFunnelChartSpec(
        {
          metrics_view: "reddit_posts",
          stage: { field: "post_title", type: "nominal", sort: stages },
          measure: { field: POSTS, type: "quantitative" },
          color: "stage",
        },
        hostileData(),
      );
      // Rows arrive out of order; only the stage order puts "Visit" on top.
      const { rowsOf } = await runChart(spec, {
        interpreter,
        measures,
        values: [
          { post_title: stages[2], [POSTS]: 2 },
          { post_title: stages[0], [POSTS]: 10 },
          { post_title: stages[1], [POSTS]: 5 },
        ],
      });
      expect(
        valuesBy(rowsOf(), "pct_of_top_num", (row) => String(row.post_title)),
      ).toEqual({ [stages[0]]: 100, [stages[1]]: 50, [stages[2]]: 20 });
    });

    it("renders a funnel whose stage order lists numbers and nulls", async () => {
      // Stage values come from the data, so a year or a null can reach the sort despite its type.
      const stages = [2024, null, 2025] as unknown as string[];
      const spec = generateVLFunnelChartSpec(
        {
          metrics_view: "reddit_posts",
          stage: { field: "post_title", type: "nominal", sort: stages },
          measure: { field: POSTS, type: "quantitative" },
          color: "stage",
        },
        hostileData(),
      );
      const { rowsOf } = await runChart(spec, {
        interpreter,
        measures,
        values: [
          { post_title: "2025", [POSTS]: 2 },
          { post_title: "2024", [POSTS]: 10 },
          { post_title: "null", [POSTS]: 5 },
        ],
      });
      expect(
        valuesBy(rowsOf(), "pct_of_top_num", (row) => String(row.post_title)),
      ).toEqual({ "2024": 100, null: 50, "2025": 20 });
    });

    it("colors heatmap labels from the measure", async () => {
      const spec = generateVLHeatmapSpec(
        {
          metrics_view: "reddit_posts",
          x: { field: "post_title", type: "nominal" },
          y: { field: "region", type: "nominal" },
          color: { field: POSTS, type: "quantitative" },
          show_data_labels: true,
        },
        hostileData(),
      );
      await runChart(spec, {
        interpreter,
        measures,
        values: [
          { post_title: "First", region: "East", [POSTS]: 3 },
          { post_title: "Second", region: "West", [POSTS]: 1 },
        ],
      });
    });

    it("labels multi-metric legends from the measure names", async () => {
      const spec = generateVLMultiMetricChartSpec(
        {
          metrics_view: "reddit_posts",
          color: { field: "rill_measures", type: "value" },
          x: { field: "post_title", type: "nominal" },
          y: { field: POSTS, fields: measures, type: "quantitative" },
        },
        hostileData(),
        "grouped_bar",
      );
      const { view } = await runChart(spec, {
        interpreter,
        measures,
        values: [{ post_title: "First", [POSTS]: 3, [COMMENTS]: 5 }],
      });
      expect(legendLabels(view).sort()).toEqual(["Comments", "Posts"]);
    });

    it("splits combo series by measure name", async () => {
      const spec = generateVLComboChartSpec(
        {
          metrics_view: "reddit_posts",
          x: { field: "post_title", type: "nominal" },
          y1: { field: POSTS, type: "quantitative", mark: "bar" },
          y2: { field: COMMENTS, type: "quantitative", mark: "line" },
        },
        hostileData(),
      );
      const { view } = await runChart(spec, {
        interpreter,
        measures,
        values: [{ post_title: "First", [POSTS]: 3, [COMMENTS]: 5 }],
      });
      expect(legendLabels(view).sort()).toEqual(["Comments", "Posts"]);
    });

    it("labels multi-measure funnel rows from the measure names", async () => {
      const spec = generateVLFunnelChartSpec(
        {
          metrics_view: "reddit_posts",
          breakdownMode: "measures",
          measure: { field: POSTS, fields: measures, type: "quantitative" },
          color: "name",
        },
        hostileData(),
      );
      const { rowsOf } = await runChart(spec, {
        interpreter,
        measures,
        values: [{ [POSTS]: 3, [COMMENTS]: 5 }],
      });
      const labels = new Set(rowsOf().map((row) => row.measure_label));
      labels.delete(undefined);
      expect([...labels].sort()).toEqual(["Comments", "Posts"]);
    });
  },
);

describe("escapeVegaString", () => {
  it.each([
    ["plain", "plain"],
    ["Owner's", "Owner\\'s"],
    ["back\\slash", "back\\\\slash"],
    ["two\nlines\r", "two\\nlines\\r"],
    ["sep\u2028arators\u2029", "sep\\u2028arators\\u2029"],
  ])("escapes %j", (value, expected) => {
    expect(escapeVegaString(value)).toBe(expected);
  });
});
