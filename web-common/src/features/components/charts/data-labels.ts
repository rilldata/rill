import {
  DATA_LABELS_USERMETA_KEY,
  quote,
  type DataLabelLayer,
} from "@rilldata/web-common/components/vega/data-labels";
import { sanitizeFieldName } from "@rilldata/web-common/components/vega/util";
import { ComparisonDeltaPreviousSuffix } from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry";
import type { VisualizationSpec } from "svelte-vega";
import type { ColorDef, Field } from "vega-lite/types_unstable/channeldef.js";
import type { UnitSpec } from "vega-lite/types_unstable/spec/unit.js";
import { MeasureKeyField } from "./comparison-builder";
import type { ChartDataResult } from "./types";
import { resolveCSSVariable } from "./util";

/**
 * Helpers the chart builders use to ask for data labels (`show_data_labels`).
 * A builder names the Vega-Lite layer to label and attaches a `DataLabelLayer` to its spec;
 * the renderer turns those into label marks (see `components/vega/data-labels.ts`).
 */

/**
 * Names for the layers a chart with one series of marks labels.
 * Vega-Lite compiles a layer named `foo` to the mark `foo_marks` (see `compiledMarkName`).
 */
export const BAR_LABEL_LAYER = "rill_bars";
export const LINE_LABEL_LAYER = "rill_lines";
export const POINT_LABEL_LAYER = "rill_label_points";
export const FENCE_LABEL_LAYERS = [
  "rill_label_fence_start",
  "rill_label_fence_end",
] as const;

// Room for one line of text above the tallest mark, which may reach the top of the axis.
const LABEL_HEADROOM_PX = 14;
// Text drawn on top of a colored mark; independent of the theme mode.
const LABEL_ON_DARK = "#f9fafb";
const LABEL_ON_LIGHT = "#111827";
// The fill opacity of area marks in the shared chart config (`components/vega/vega-config.ts`).
const AREA_FILL_OPACITY = 0.8;
// Luminance above which a color takes dark text (as in `components/vega/data-labels.ts`).
const CONTRAST_THRESHOLD = 0.45;

/** The color of the surface charts are drawn on, for label marks that have to blend into it. */
export function chartBackground(isDarkMode: boolean): string {
  return resolveCSSVariable("var(--surface-card)", isDarkMode);
}

export function compiledMarkName(layerName: string): string {
  return `${layerName}_marks`;
}

/**
 * The compiled marks of a named line layer. Vega-Lite nests the line mark in a
 * `_pathgroup` when the lines are split by a field; only one of the two exists.
 */
export function compiledLineMarkNames(layerName: string): string[] {
  return [compiledMarkName(layerName), `${layerName}_pathgroup`];
}

/** Vega expression that reads `field` from the data row behind a labeled item. */
export function rowValue(field: string): string {
  return `datum.datum[${quote(field)}]`;
}

/**
 * Vega expression that formats `value` (an expression) the way the measure's axis and
 * tooltip do. Charts register one formatter function per measure of the metrics view.
 */
export function formatMeasure(measure: string, value: string): string {
  return `isValid(${value}) ? ${sanitizeFieldName(measure)}(${value}) : ''`;
}

/** Like `formatMeasure`, for a row whose measure is named by the expression `measureName`. */
export function formatOneOfMeasures(
  measures: string[],
  measureName: string,
  value: string,
): string {
  const byMeasure = measures
    .map(
      (measure) =>
        `${measureName} === ${quote(measure)} ? ${sanitizeFieldName(measure)}(${value}) : `,
    )
    .join("");
  return `isValid(${value}) ? (${byMeasure}'') : ''`;
}

/**
 * Vega expression that is true for current-period rows of a chart built with
 * `createComparisonTransforms`. Previous-period marks are drawn faded and stay unlabeled.
 */
export function isCurrentPeriod(measure: string): string {
  return `${rowValue(MeasureKeyField)} !== ${quote(measure + ComparisonDeltaPreviousSuffix)}`;
}

interface LabelOptions {
  /** Compiled name of the mark to label. */
  mark: string;
  /** Vega expression for the label text, e.g. from `formatMeasure`. */
  text: string;
  /** Vega expression; rows for which it is falsy stay unlabeled. */
  test?: string;
  /** Compiled names of other marks the labels must stay clear of. */
  avoidMarks?: string[];
}

/**
 * Labels at the value end of each bar: above a vertical bar and to the right of a horizontal
 * one, or below and to the left when the value is negative.
 * A bar that reaches too close to the plot's edge on that side has its label inside its end.
 *
 * `value` is the Vega expression for the bar's value. The transform takes one list of
 * anchors for all the items of a layer, so the two signs are labeled by a layer each.
 */
export function barEndLabels(
  opts: LabelOptions & {
    value: string;
    horizontal: boolean;
    temporal: boolean;
  },
): DataLabelLayer[] {
  const { mark, text, test, avoidMarks, value, horizontal, temporal } = opts;
  const isNegative = `${value} < 0`;
  const forSign = (sign: string) => (test ? `(${test}) && (${sign})` : sign);
  const positive = {
    mark,
    text,
    avoidMarks,
    test: forSign(`!(${isNegative})`),
  };
  const negative = { mark, text, avoidMarks, test: forSign(isNegative) };
  const insideColor: DataLabelLayer["insideColor"] = {
    contrast: "fill",
    dark: LABEL_ON_LIGHT,
    light: LABEL_ON_DARK,
  };

  if (horizontal) {
    const priority = { field: "width", order: "descending" } as const;
    return [
      {
        ...positive,
        anchor: ["right", "right"],
        offset: [4, -4],
        insideColor,
        priority,
      },
      {
        ...negative,
        anchor: ["left", "left"],
        offset: [4, -4],
        insideColor,
        priority,
      },
    ];
  }
  // Most recent first on a time axis, tallest first otherwise.
  const priority = temporal
    ? ({ field: "x", order: "descending" } as const)
    : ({ field: "height", order: "descending" } as const);
  return [
    // A plot too short for headroom lets the tallest bars reach its top edge.
    {
      ...positive,
      anchor: ["top", "top"],
      offset: [2, -2],
      insideColor,
      headroom: LABEL_HEADROOM_PX,
      priority,
    },
    // No room is kept below the plot's lowest bar, so its label may go inside the bar.
    {
      ...negative,
      anchor: ["bottom", "bottom"],
      offset: [2, -2],
      insideColor,
      priority,
    },
  ];
}

/** Labels centered inside each bar segment, where the text fits in it. */
export function barSegmentLabels(opts: LabelOptions): DataLabelLayer {
  return {
    mark: opts.mark,
    text: opts.text,
    test: opts.test,
    avoidMarks: opts.avoidMarks,
    anchor: ["middle"],
    color: { contrast: "fill", dark: LABEL_ON_LIGHT, light: LABEL_ON_DARK },
  };
}

/**
 * Vega expression for a stacked segment's share of its stack, as a percentage.
 * It is read off the drawn segment, so it holds for any normalized stack
 * without knowing how the chart computed it.
 */
export function segmentShare(horizontal: boolean): string {
  const [scale, start, size] = horizontal
    ? ["x", "datum.x", "datum.width"]
    : ["y", "datum.y", "datum.height"];
  return `format(abs(invert('${scale}', ${start}) - invert('${scale}', ${start} + ${size})), '.0%')`;
}

/**
 * An invisible point per data row, as the anchor for point labels: a line or area mark
 * is one scenegraph item per series, so it cannot be labeled point by point.
 * Add it next to the line so that it shares the line's position encodings.
 *
 * `color` is the line's color encoding. It is repeated without a legend so the
 * points carry their series' color without changing the chart's legend.
 * `size` is the area of the point a label keeps clear of; pass the size of the
 * line's own point markers when it draws them.
 */
export function labelPointLayer(
  name: string,
  color: ColorDef<Field>,
  size = 1,
): UnitSpec<Field> {
  const hasColorField = "field" in color && color.field !== undefined;
  return {
    name,
    mark: { type: "point", size },
    encoding: {
      // As an encoding it also overrides an inherited comparison opacity.
      opacity: { value: 0 },
      ...(hasColorField && { color: { ...color, legend: null } }),
    },
  };
}

/**
 * Labels next to each point of a line, in whatever free space is nearest.
 * `seriesColored` draws each label in its line's color, to tell several series apart.
 * `halo` outlines the text in the given color, for lines drawn over other marks.
 */
export function linePointLabels(
  opts: LabelOptions & {
    seriesColored: boolean;
    temporal: boolean;
    halo?: string;
  },
): DataLabelLayer {
  return {
    mark: opts.mark,
    text: opts.text,
    test: opts.test,
    anchor: [
      "top",
      "bottom",
      "top-right",
      "top-left",
      "bottom-right",
      "bottom-left",
    ],
    offset: [4],
    avoidMarks: opts.avoidMarks,
    priority: { field: "x", order: opts.temporal ? "descending" : "ascending" },
    ...(opts.seriesColored && { color: { item: "stroke" } }),
    ...(opts.halo && { halo: opts.halo }),
  };
}

/**
 * Labels for a stacked area: inside each series' own band, just below its upper edge,
 * and only where the band is thick enough to hold the text.
 * `isDarkMode` tells which background shows through the band's translucent fill.
 */
export function areaBandLabels(
  opts: LabelOptions & { temporal: boolean; isDarkMode: boolean },
): DataLabelLayer {
  // The band is the series color at the area's opacity over the background, so the color
  // counts as light from a lower luminance on a light background and a higher one on a dark.
  const backgroundLuminance = opts.isDarkMode ? 0 : 1;
  const threshold =
    (CONTRAST_THRESHOLD - (1 - AREA_FILL_OPACITY) * backgroundLuminance) /
    AREA_FILL_OPACITY;
  return {
    mark: opts.mark,
    text: opts.text,
    test: opts.test,
    // The diagonal positions serve the first and last points, whose centered label
    // would reach past the end of the area.
    anchor: ["bottom", "bottom-right", "bottom-left"],
    offset: [3],
    avoidMarks: opts.avoidMarks,
    priority: { field: "x", order: opts.temporal ? "descending" : "ascending" },
    color: {
      contrast: "stroke",
      dark: LABEL_ON_LIGHT,
      light: LABEL_ON_DARK,
      threshold: Math.round(threshold * 100) / 100,
    },
  };
}

/**
 * Two near-invisible rectangles covering the plot before the first and after the last
 * value of a stacked area, for its band labels to avoid. The labels are colored to read
 * on the bands, so they must not reach past the area onto the chart's background.
 * A mark has to leave pixels to be avoided, hence a trace of the `background` color
 * instead of no opacity at all.
 *
 * Add them as top-level layers: they read the shared `x` encoding from rows of their own.
 * `xField` is the raw name of the field on x and `ends` its first and last value.
 */
export function labelFenceLayers(
  xField: string,
  ends: [unknown, unknown],
  background: string,
): UnitSpec<Field>[] {
  const [first, last] = ends;
  const side = (
    name: string,
    value: unknown,
    plotEdge: 0 | "width",
  ): UnitSpec<Field> => ({
    name,
    data: { values: [{ [xField]: value }] },
    mark: { type: "rect", opacity: 0.01, fill: background },
    encoding: { x2: { value: plotEdge } },
  });
  return [
    side(FENCE_LABEL_LAYERS[0], first, 0),
    side(FENCE_LABEL_LAYERS[1], last, "width"),
  ];
}

/**
 * The first and last x value at which a chart draws one of `measures`: the earliest and
 * latest time with a value on a temporal axis, the ends of the domain otherwise.
 * Time series are padded with empty rows up to the end of the time range, so the
 * last row is not necessarily the last point. Undefined when there is nothing to draw.
 */
export function drawnXExtent(
  x: { field: string; type: string } | undefined,
  measures: string[],
  data: Pick<ChartDataResult, "data" | "domainValues">,
): [unknown, unknown] | undefined {
  if (!x) return undefined;
  if (x.type !== "temporal") {
    const domain = data.domainValues?.[x.field];
    return domain?.length ? [domain[0], domain[domain.length - 1]] : undefined;
  }
  const times = data.data
    .filter((row) => measures.some((measure) => row[measure] != null))
    .map((row) => new Date(row[x.field] as string | number | Date).getTime())
    .filter((time) => !Number.isNaN(time));
  return times.length ? [Math.min(...times), Math.max(...times)] : undefined;
}

/** Labels above each point of a single area, clear of its fill. */
export function areaTopLabels(
  opts: LabelOptions & { temporal: boolean },
): DataLabelLayer {
  return {
    mark: opts.mark,
    text: opts.text,
    test: opts.test,
    anchor: ["top", "top-right", "top-left"],
    offset: [4],
    headroom: LABEL_HEADROOM_PX,
    avoidMarks: opts.avoidMarks,
    priority: { field: "x", order: opts.temporal ? "descending" : "ascending" },
  };
}

/** Attaches label layers to a spec for the renderer to pick up; a no-op without layers. */
export function withDataLabels<T extends VisualizationSpec>(
  spec: T,
  layers: DataLabelLayer[],
): T {
  if (!layers.length) return spec;
  return {
    ...spec,
    usermeta: {
      ...(spec as { usermeta?: Record<string, unknown> }).usermeta,
      [DATA_LABELS_USERMETA_KEY]: layers,
    },
  };
}
