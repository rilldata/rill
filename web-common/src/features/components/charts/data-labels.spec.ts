import { DATA_LABELS_USERMETA_KEY } from "@rilldata/web-common/components/vega/data-labels";
import type { VisualizationSpec } from "svelte-vega";
import { beforeAll, describe, expect, it } from "vitest";
import { generateVLAreaChartSpec } from "./cartesian/area/spec";
import { generateVLBarChartSpec } from "./cartesian/bar-chart/spec";
import type { CartesianChartSpec } from "./cartesian/CartesianChartProvider";
import { generateVLLineChartSpec } from "./cartesian/line-chart/spec";
import { generateVLMultiMetricChartSpec } from "./cartesian/multi-metric-chart";
import { generateVLStackedBarChartSpec } from "./cartesian/stacked-bar/default";
import { generateVLStackedBarNormalizedSpec } from "./cartesian/stacked-bar/normalized";
import { chartData } from "./cartesian/test-fixtures";
import type { ComboChartSpec } from "./combo/ComboChartProvider";
import { generateVLComboChartSpec } from "./combo/spec";
import {
  PLOT_WIDTH,
  renderDataLabels,
  stubCanvas2D,
} from "./data-labels-test-utils";
import type { ChartDataResult } from "./types";

type Row = Record<string, unknown>;

// The builders measure axis labels on a canvas, which jsdom does not implement.
beforeAll(stubCanvas2D);

// The formatter functions a chart registers for its measures, by `sanitizeFieldName`.
const formatters = {
  rill_post_count: (value: number) => `${value}p`,
  rill_comment_count: (value: number) => `${value}c`,
};

const bar: CartesianChartSpec = {
  metrics_view: "reddit_posts",
  color: "primary",
  show_data_labels: true,
  x: { field: "post_title", type: "nominal", sort: "-y", limit: 10 },
  y: { field: "post_count", type: "quantitative", zeroBasedOrigin: true },
};
const horizontalBar: CartesianChartSpec = {
  ...bar,
  x: { field: "post_count", type: "quantitative", zeroBasedOrigin: true },
  y: { field: "post_title", type: "nominal", sort: "-x", limit: 10 },
};
const byRegion: CartesianChartSpec = {
  ...bar,
  color: { field: "region", type: "nominal" },
};
const twoMeasures: CartesianChartSpec = {
  ...bar,
  color: { field: "rill_measures", type: "value" },
  y: {
    field: "post_count",
    fields: ["post_count", "comment_count"],
    type: "quantitative",
    zeroBasedOrigin: true,
  },
};
const overTime: CartesianChartSpec = {
  ...bar,
  x: { field: "created", type: "temporal" },
};

const rows: Row[] = [
  { post_title: "A", post_count: 1200, comment_count: 80 },
  { post_title: "B", post_count: 300, comment_count: 20 },
];
const regionRows: Row[] = [
  { post_title: "A", region: "us", post_count: 900 },
  { post_title: "A", region: "eu", post_count: 300 },
  { post_title: "B", region: "us", post_count: 100 },
  { post_title: "B", region: "eu", post_count: 100 },
];
const comparisonRows: Row[] = [
  { post_title: "A", post_count: 1200, post_count_prev: 1000 },
  { post_title: "B", post_count: 300, post_count_prev: 400 },
];
const timeRows: Row[] = [
  { created: new Date(2026, 0, 1), post_count: 10 },
  { created: new Date(2026, 0, 2), post_count: 40 },
  { created: new Date(2026, 0, 3), post_count: 25 },
];

function dataFor(
  chartRows: Row[],
  opts: { hasComparison?: boolean; colorValues?: string[] } = {},
): ChartDataResult {
  return {
    ...chartData(opts),
    data: chartRows,
    fields: {
      ...chartData().fields,
      created: {
        field: "created",
        displayName: "Created",
        timeUnit: "yearmonthdate",
      },
    },
  };
}

function texts(labels: { text: string }[]): string[] {
  return labels.map((label) => label.text).sort();
}

describe("data labels are opt-in", () => {
  const builders: [string, () => VisualizationSpec][] = [
    [
      "bar",
      () =>
        generateVLBarChartSpec(
          { ...bar, show_data_labels: undefined },
          dataFor(rows),
        ),
    ],
    [
      "stacked bar",
      () =>
        generateVLStackedBarChartSpec(
          { ...byRegion, show_data_labels: false },
          dataFor(regionRows, { colorValues: ["us", "eu"] }),
        ),
    ],
    [
      "line",
      () =>
        generateVLLineChartSpec(
          { ...overTime, show_data_labels: undefined },
          dataFor(timeRows),
        ),
    ],
    [
      "area",
      () =>
        generateVLAreaChartSpec(
          { ...overTime, show_data_labels: false },
          dataFor(timeRows),
        ),
    ],
    [
      "two measures",
      () =>
        generateVLMultiMetricChartSpec(
          { ...twoMeasures, show_data_labels: undefined },
          dataFor(rows),
        ),
    ],
  ];

  it.each(builders)(
    "a %s chart without the option asks for none",
    async (_name, build) => {
      const spec = build();
      expect(
        (spec.usermeta as Record<string, unknown> | undefined)?.[
          DATA_LABELS_USERMETA_KEY
        ],
      ).toBeUndefined();
      expect(await renderDataLabels(spec, rows, formatters)).toEqual([]);
    },
  );
});

describe("bar chart data labels", () => {
  it("labels each bar above it, in the measure's format", async () => {
    const labels = await renderDataLabels(
      generateVLBarChartSpec(bar, dataFor(rows)),
      rows,
      formatters,
    );

    expect(texts(labels)).toEqual(["1200p", "300p"]);
    for (const label of labels) {
      expect(label.align).toBe("center");
      expect(label.baseline).toBe("bottom");
    }
    // The taller bar's label sits higher, and still inside the plot: the tallest bar
    // stops short of the top by the height of a label.
    const [tall, short] = ["1200p", "300p"].map(
      (text) => labels.find((label) => label.text === text)!,
    );
    expect(tall.y).toBeLessThan(short.y);
    expect(tall.x).not.toBe(short.x);
    expect(tall.y).toBeGreaterThanOrEqual(11);
  });

  it("labels the tallest bar inside its end on a plot too short for headroom", async () => {
    // The x axis takes part of the height, which leaves a plot of about 23px.
    const labels = await renderDataLabels(
      generateVLBarChartSpec(bar, dataFor(rows)),
      rows,
      formatters,
      40,
    );

    const tall = labels.find((label) => label.text === "1200p");
    expect(tall?.baseline).toBe("top");
    expect(["#111827", "#f9fafb"]).toContain(tall?.fill);
  });

  it("labels a horizontal bar to its right", async () => {
    const labels = await renderDataLabels(
      generateVLBarChartSpec(horizontalBar, dataFor(rows)),
      rows,
      formatters,
    );

    expect(texts(labels)).toEqual(["1200p", "300p"]);
    const [long, short] = ["1200p", "300p"].map(
      (text) => labels.find((label) => label.text === text)!,
    );
    expect(short.baseline).toBe("middle");
    expect(long.baseline).toBe("middle");
    // The short bar has room to its right: the label starts after the bar's end.
    expect(short.align).toBe("left");
    // The long bar ends at the plot's edge, so its label moves inside the bar's end,
    // in a color that reads on the bar.
    expect(long.align).toBe("right");
    expect(long.x).toBeLessThanOrEqual(PLOT_WIDTH);
    expect(["#111827", "#f9fafb"]).toContain(long.fill);
    expect(short.fill).not.toBe(long.fill);
  });

  it("labels a negative bar at its value end", async () => {
    const mixed = [
      rows[0],
      { post_title: "B", post_count: -300 },
      { post_title: "C", post_count: -600 },
    ];
    const labelsOf = async (spec: CartesianChartSpec) => {
      const labels = await renderDataLabels(
        generateVLBarChartSpec(spec, dataFor(mixed)),
        mixed,
        formatters,
      );
      expect(texts(labels)).toEqual(["-300p", "-600p", "1200p"]);
      return Object.fromEntries(labels.map((label) => [label.text, label]));
    };

    // Below the bar, which hangs from the zero line; a positive bar's label stays above it.
    const vertical = await labelsOf(bar);
    expect(vertical["-300p"].baseline).toBe("top");
    expect(vertical["-300p"].y).toBeGreaterThan(vertical["1200p"].y);

    // Left of a horizontal bar, which runs left from the zero line.
    const horizontal = await labelsOf(horizontalBar);
    expect(horizontal["-300p"].align).toBe("right");
    expect(horizontal["-300p"].x).toBeLessThan(horizontal["1200p"].x);
    // The longest negative bar ends at the plot's edge, so its label moves inside its end.
    expect(horizontal["-600p"].align).toBe("left");
    expect(horizontal["-600p"].x).toBeLessThan(horizontal["-300p"].x);
  });

  it("leaves a missing value unlabeled", async () => {
    const withNull = [rows[0], { post_title: "B", post_count: null }];
    const labels = await renderDataLabels(
      generateVLBarChartSpec(bar, dataFor(withNull)),
      withNull,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p"]);
  });

  it("labels every bar of a chart split by a dimension", async () => {
    const labels = await renderDataLabels(
      generateVLBarChartSpec(
        byRegion,
        dataFor(regionRows, { colorValues: ["us", "eu"] }),
      ),
      regionRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["100p", "100p", "300p", "900p"]);
    // Grouped bars sit side by side, so no two labels share a position.
    expect(new Set(labels.map((label) => label.x)).size).toBe(4);
  });

  it("labels the current period only when comparing", async () => {
    const labels = await renderDataLabels(
      generateVLBarChartSpec(
        bar,
        dataFor(comparisonRows, { hasComparison: true }),
      ),
      comparisonRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p", "300p"]);
  });

  it("formats each measure of a multi-measure chart with its own format", async () => {
    const labels = await renderDataLabels(
      generateVLMultiMetricChartSpec(twoMeasures, dataFor(rows), "grouped_bar"),
      rows,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p", "20c", "300p", "80c"]);
  });

  it("labels the current period only on a multi-measure comparison", async () => {
    const multiComparison = [
      { ...rows[0], post_count_prev: 1000, comment_count_prev: 70 },
      { ...rows[1], post_count_prev: 400, comment_count_prev: 30 },
    ];
    const labels = await renderDataLabels(
      generateVLMultiMetricChartSpec(
        twoMeasures,
        dataFor(multiComparison, { hasComparison: true }),
        "grouped_bar",
      ),
      multiComparison,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p", "20c", "300p", "80c"]);
  });
});

describe("stacked bar data labels", () => {
  const regionData = () => dataFor(regionRows, { colorValues: ["us", "eu"] });

  it("labels each segment in its middle, in a color that reads on the segment", async () => {
    const labels = await renderDataLabels(
      generateVLStackedBarChartSpec(byRegion, regionData()),
      regionRows,
      formatters,
    );

    expect(texts(labels)).toEqual(["100p", "100p", "300p", "900p"]);
    for (const label of labels) {
      expect(label.align).toBe("center");
      expect(label.baseline).toBe("middle");
      expect(["#111827", "#f9fafb"]).toContain(label.fill);
    }
  });

  it("labels an unsplit stacked bar like a plain bar", async () => {
    const labels = await renderDataLabels(
      generateVLStackedBarChartSpec(bar, dataFor(rows)),
      rows,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p", "300p"]);
    expect(labels.every((label) => label.baseline === "bottom")).toBe(true);
  });

  it("labels a normalized bar with each segment's share", async () => {
    const labels = await renderDataLabels(
      generateVLStackedBarNormalizedSpec(byRegion, regionData()),
      regionRows,
      formatters,
    );
    // A: 900 of 1200 and 300 of 1200; B: 100 of 200 twice.
    expect(texts(labels)).toEqual(["25%", "50%", "50%", "75%"]);
  });

  it("labels a horizontal normalized bar with the same shares", async () => {
    const labels = await renderDataLabels(
      generateVLStackedBarNormalizedSpec(
        { ...byRegion, x: horizontalBar.x, y: horizontalBar.y },
        regionData(),
      ),
      regionRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["25%", "50%", "50%", "75%"]);
  });

  it("labels the segments of a multi-measure stack by measure", async () => {
    const stacked = await renderDataLabels(
      generateVLMultiMetricChartSpec(twoMeasures, dataFor(rows), "stacked_bar"),
      rows,
      formatters,
    );
    expect(texts(stacked)).toEqual(["1200p", "20c", "300p", "80c"]);

    const normalized = await renderDataLabels(
      generateVLMultiMetricChartSpec(
        twoMeasures,
        dataFor(rows),
        "stacked_bar_normalized",
      ),
      rows,
      formatters,
    );
    // 1200 of 1280 and 80 of 1280; 300 of 320 and 20 of 320.
    expect(texts(normalized)).toEqual(["6%", "6%", "94%", "94%"]);
  });
});

describe("line and area chart data labels", () => {
  it("labels each point of a line", async () => {
    const labels = await renderDataLabels(
      generateVLLineChartSpec(overTime, dataFor(timeRows)),
      timeRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["10p", "25p", "40p"]);
  });

  it("draws the labels of a split line in each series' color", async () => {
    const splitRows: Row[] = timeRows.flatMap((row) => [
      { ...row, region: "us" },
      { ...row, region: "eu", post_count: (row.post_count as number) + 100 },
    ]);
    const data = dataFor(splitRows, { colorValues: ["us", "eu"] });

    const labels = await renderDataLabels(
      generateVLLineChartSpec(
        { ...overTime, color: { field: "region", type: "nominal" } },
        data,
      ),
      splitRows,
      formatters,
    );

    expect(labels).toHaveLength(6);
    // One color per series, three points each.
    const byColor = new Map<string, number>();
    for (const label of labels) {
      byColor.set(label.fill, (byColor.get(label.fill) ?? 0) + 1);
    }
    expect([...byColor.values()]).toEqual([3, 3]);
  });

  it("labels the current period only when comparing", async () => {
    const compared: Row[] = timeRows.map((row) => ({
      ...row,
      post_count_prev: 1,
    }));
    const labels = await renderDataLabels(
      generateVLLineChartSpec(
        overTime,
        dataFor(compared, { hasComparison: true }),
      ),
      compared,
      formatters,
    );
    expect(texts(labels)).toEqual(["10p", "25p", "40p"]);
  });

  it("labels each measure of a multi-measure line with its own format", async () => {
    const twoMeasureRows: Row[] = timeRows.map((row) => ({
      ...row,
      comment_count: 5,
    }));
    const labels = await renderDataLabels(
      generateVLMultiMetricChartSpec(
        { ...twoMeasures, x: overTime.x },
        dataFor(twoMeasureRows),
        "line",
      ),
      twoMeasureRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["10p", "25p", "40p", "5c", "5c", "5c"]);
  });

  it("labels a single area above its line", async () => {
    const labels = await renderDataLabels(
      generateVLAreaChartSpec(overTime, dataFor(timeRows)),
      timeRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["10p", "25p", "40p"]);
    expect(labels.every((label) => label.baseline === "bottom")).toBe(true);
  });

  it("labels a stacked area inside each series' band", async () => {
    const splitRows: Row[] = timeRows.flatMap((row) => [
      { ...row, region: "us" },
      { ...row, region: "eu", post_count: 100 },
    ]);
    const labels = await renderDataLabels(
      generateVLAreaChartSpec(
        { ...overTime, color: { field: "region", type: "nominal" } },
        dataFor(splitRows, { colorValues: ["us", "eu"] }),
      ),
      splitRows,
      formatters,
    );

    // Each label is the series' own value, not the running total of the stack.
    expect(texts(labels)).toEqual([
      "100p",
      "100p",
      "100p",
      "10p",
      "25p",
      "40p",
    ]);
    // Hanging below the band's upper edge, in a color that reads on the band.
    for (const label of labels) {
      expect(label.baseline).toBe("top");
      expect(["#111827", "#f9fafb"]).toContain(label.fill);
    }
  });

  it("labels a multi-measure stacked area by measure", async () => {
    const twoMeasureRows: Row[] = timeRows.map((row) => ({
      ...row,
      comment_count: 5,
    }));
    const labels = await renderDataLabels(
      generateVLMultiMetricChartSpec(
        { ...twoMeasures, x: overTime.x },
        dataFor(twoMeasureRows),
        "stacked_area",
      ),
      twoMeasureRows,
      formatters,
    );
    expect(texts(labels)).toEqual(["10p", "25p", "40p", "5c", "5c", "5c"]);
  });
});

describe("combo chart data labels", () => {
  const combo: ComboChartSpec = {
    metrics_view: "reddit_posts",
    show_data_labels: true,
    color: { field: "measures", type: "value", legendOrientation: "top" },
    x: { field: "post_title", type: "nominal", limit: 10 },
    y1: { field: "post_count", type: "quantitative", mark: "bar" },
    y2: { field: "comment_count", type: "quantitative", mark: "line" },
  };

  it("labels the bars and the line, each in its measure's format", async () => {
    const labels = await renderDataLabels(
      generateVLComboChartSpec(combo, dataFor(rows)),
      rows,
      formatters,
    );
    expect(texts(labels)).toEqual(["1200p", "20c", "300p", "80c"]);

    // Bar labels sit above their bar; line labels take the line's color.
    const barLabels = labels.filter((label) => label.text.endsWith("p"));
    const lineLabels = labels.filter((label) => label.text.endsWith("c"));
    expect(barLabels.every((label) => label.baseline === "bottom")).toBe(true);
    expect(new Set(lineLabels.map((label) => label.fill)).size).toBe(1);
    expect(lineLabels[0].fill).not.toBe(barLabels[0].fill);
  });

  it("asks for no labels without the option", async () => {
    const labels = await renderDataLabels(
      generateVLComboChartSpec(
        { ...combo, show_data_labels: undefined },
        dataFor(rows),
      ),
      rows,
      formatters,
    );
    expect(labels).toEqual([]);
  });
});
