import type { Spec, TextMark } from "vega";
import { compile, type TopLevelSpec } from "vega-lite";
import { describe, expect, it } from "vitest";
import {
  applyDataLabels,
  DATA_LABELS_USERMETA_KEY,
  type DataLabelLayer,
} from "./data-labels";

/** A compiled two-layer chart: bars named `bars` and a line named `trend`. */
function compiledChart(
  layers: unknown,
  config?: Record<string, unknown>,
): Spec {
  const spec = {
    width: 400,
    height: 300,
    data: { name: "metrics-view" },
    usermeta: { [DATA_LABELS_USERMETA_KEY]: layers },
    encoding: { x: { field: "category", type: "nominal" } },
    layer: [
      {
        name: "bars",
        mark: "bar",
        encoding: { y: { field: "value", type: "quantitative" } },
      },
      {
        name: "trend",
        mark: "line",
        encoding: { y: { field: "value", type: "quantitative" } },
      },
    ],
  };
  return compile(spec as TopLevelSpec, { config }).spec;
}

function labelMarks(spec: Spec): TextMark[] {
  return (spec.marks ?? []).filter(
    (mark): mark is TextMark =>
      mark.type === "text" && !!mark.name?.startsWith("rill_data_labels_"),
  );
}

const barLabels: DataLabelLayer = {
  mark: "bars_marks",
  text: "datum.datum.value",
  anchor: ["top"],
  offset: [2],
};

// A label's text is padded with a guarded space on either side; see `paddedText`.
function padded(text: string) {
  return {
    signal: `(${text}) === '' ? '' : "\u2060 " + (${text}) + " \u2060"`,
  };
}

describe("applyDataLabels", () => {
  it("returns a spec without label layers unchanged", () => {
    const withoutUsermeta = compile({
      data: { name: "metrics-view" },
      mark: "bar",
      encoding: { x: { field: "category", type: "nominal" } },
    }).spec;
    expect(applyDataLabels(withoutUsermeta)).toBe(withoutUsermeta);

    const emptyLayers = compiledChart([]);
    expect(applyDataLabels(emptyLayers)).toBe(emptyLayers);

    // Anything that is not a well-formed layer is ignored rather than compiled into a mark.
    const malformed = compiledChart([{ mark: "bars_marks" }, "bars_marks", 3]);
    expect(applyDataLabels(malformed)).toBe(malformed);
  });

  it("labels the items of the named mark, above every other mark", () => {
    const compiled = compiledChart([barLabels]);
    const patched = applyDataLabels(compiled);

    const marks = patched.marks ?? [];
    expect(marks).toHaveLength((compiled.marks ?? []).length + 1);

    const label = marks.at(-1) as TextMark;
    expect(label.type).toBe("text");
    // The label mark's data is the bar mark's scenegraph items.
    expect(label.from).toEqual({ data: "bars_marks" });
    expect(label.interactive).toBe(false);
    expect(label.encode?.update?.text).toEqual(padded("datum.datum.value"));
    expect(label.transform?.[0]).toMatchObject({
      type: "label",
      anchor: ["top"],
      offset: [2],
      // Labels may not reach past the plot, where the canvas would cut them off.
      padding: 0,
    });
  });

  it("guards the label transform against a chart with no size", () => {
    const [label] = labelMarks(applyDataLabels(compiledChart([barLabels])));
    expect(label.transform?.[0]).toMatchObject({
      size: { signal: "[max(1, width), max(1, height)]" },
    });
  });

  it("only labels rows that pass the layer's test", () => {
    const [label] = labelMarks(
      applyDataLabels(
        compiledChart([{ ...barLabels, test: "datum.datum.value > 0" }]),
      ),
    );
    expect(label.encode?.update?.text).toEqual(
      padded("(datum.datum.value > 0) ? (datum.datum.value) : ''"),
    );
  });

  it("passes placement options on to the label transform", () => {
    const [label] = labelMarks(
      applyDataLabels(
        compiledChart([
          {
            ...barLabels,
            anchor: ["right", "right"],
            offset: [4, -4],
            avoidMarks: ["trend_marks"],
            priority: { field: "height", order: "descending" },
          },
        ]),
      ),
    );
    expect(label.transform?.[0]).toMatchObject({
      anchor: ["right", "right"],
      offset: [4, -4],
      avoidMarks: ["trend_marks"],
      // Sorted on the label items, whose datum is the labeled bar.
      sort: { field: "datum.height", order: "descending" },
    });
  });

  it("skips a layer whose mark was compiled away and drops unknown marks to avoid", () => {
    const patched = applyDataLabels(
      compiledChart([
        { ...barLabels, mark: "missing_marks" },
        { ...barLabels, avoidMarks: ["trend_marks", "missing_marks"] },
      ]),
    );

    const labels = labelMarks(patched);
    expect(labels).toHaveLength(1);
    expect(labels[0].from).toEqual({ data: "bars_marks" });
    expect(labels[0].transform?.[0]).toMatchObject({
      avoidMarks: ["trend_marks"],
    });
  });

  it("takes the text color and font from the chart's config", () => {
    const themed = applyDataLabels(
      compiledChart([barLabels], {
        font: "Brand Sans",
        text: { fill: "#abcdef" },
        axisY: { labelFont: "Inter, sans-serif", labelColor: "#111111" },
      }),
    );
    expect(labelMarks(themed)[0].encode?.update).toMatchObject({
      fill: { signal: `"#abcdef"` },
      font: { value: "Brand Sans" },
    });

    // Without a text style the labels follow the axis labels.
    const axisOnly = applyDataLabels(
      compiledChart([barLabels], {
        axisY: { labelFont: "Inter, sans-serif", labelColor: "#111111" },
      }),
    );
    expect(labelMarks(axisOnly)[0].encode?.update).toMatchObject({
      fill: { signal: `"#111111"` },
      font: { value: "Inter, sans-serif" },
    });
  });

  it("colors labels from the item they sit on when asked to", () => {
    const [series, contrast] = labelMarks(
      applyDataLabels(
        compiledChart([
          { ...barLabels, color: { item: "stroke" } },
          {
            ...barLabels,
            color: { contrast: "fill", dark: "#111827", light: "#f9fafb" },
          },
        ]),
      ),
    );
    expect(series.encode?.update?.fill).toEqual({ signal: "datum.stroke" });
    expect(contrast.encode?.update?.fill).toEqual({
      signal: `cssLuminance(datum.fill) > 0.45 ? "#111827" : "#f9fafb"`,
    });
  });

  it("recolors a label the transform placed inside its item", () => {
    const [label] = labelMarks(
      applyDataLabels(
        compiledChart(
          [
            {
              ...barLabels,
              anchor: ["right", "right"],
              offset: [4, -4],
              insideColor: {
                contrast: "fill",
                dark: "#111827",
                light: "#f9fafb",
              },
            },
          ],
          { text: { fill: "#555555" } },
        ),
      ),
    );
    // Outside the right edge a label is left-aligned; inside it, right-aligned.
    // The formula runs on the label, whose datum is the labeled item.
    expect(label.transform?.at(-1)).toEqual({
      type: "formula",
      as: "fill",
      expr: `datum.align === 'right' ? cssLuminance(datum.datum.fill) > 0.45 ? "#111827" : "#f9fafb" : "#555555"`,
    });
  });

  it("keeps room above the labeled marks by shortening their y scale's range", () => {
    const compiled = compiledChart([{ ...barLabels, headroom: 14 }]);
    const yScale = (spec: Spec) =>
      spec.scales?.find((scale) => scale.name === "y") as { range: unknown };

    expect(yScale(compiled).range).toEqual([{ signal: "height" }, 0]);
    // A plot too short to spare the room keeps its range, which would otherwise flip.
    expect(yScale(applyDataLabels(compiled)).range).toEqual([
      { signal: "height" },
      { signal: "height >= 2 * 14 ? 14 : 0" },
    ]);
    // Other scales are left alone, and so is the y scale without headroom.
    const xScale = (spec: Spec) =>
      spec.scales?.find((scale) => scale.name === "x");
    expect(xScale(applyDataLabels(compiled))).toEqual(xScale(compiled));
    expect(yScale(applyDataLabels(compiledChart([barLabels]))).range).toEqual([
      { signal: "height" },
      0,
    ]);
  });

  it("outlines labels with a halo mark drawn beneath them", () => {
    const patched = applyDataLabels(
      compiledChart([{ ...barLabels, halo: "#ffffff" }]),
    );
    const marks = patched.marks ?? [];
    const label = marks.at(-2) as TextMark;
    const halo = marks.at(-1) as TextMark;

    // The halo repeats the placed labels, so it is defined after them and takes their
    // positions; the labels' higher z-index still draws them on top.
    expect(halo.from).toEqual({ data: label.name });
    expect(label.zindex).toBe(1);
    expect(halo.zindex).toBeUndefined();
    expect(halo.encode?.update).toMatchObject({
      x: { field: "x" },
      y: { field: "y" },
      align: { field: "align" },
      baseline: { field: "baseline" },
      stroke: { value: "#ffffff" },
      fill: { value: "transparent" },
    });
    expect(halo.interactive).toBe(false);
  });
});
