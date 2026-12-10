import {
  expressionFunction,
  type LabelAnchor,
  type Mark,
  type Scale,
  type Spec,
  type TextMark,
} from "vega";

/**
 * Data labels for the built-in charts.
 *
 * Chart builders emit Vega-Lite, which has no way to lay out labels: a text layer
 * gets a fixed position, so labels run into each other and into the marks as soon
 * as a chart is dense. Vega has a `label` transform that places each label where
 * it fits and hides the ones that do not, but it only exists at the Vega level.
 *
 * So a builder describes what it wants labeled in `usermeta` of its Vega-Lite spec
 * (see `DataLabelLayer`), and `applyDataLabels` adds the label marks to the compiled
 * Vega spec. It is installed as vega-embed's `patch` option, which runs between
 * compiling Vega-Lite and parsing Vega.
 */

/** Key under `usermeta` of a Vega-Lite spec that holds its `DataLabelLayer[]`. */
export const DATA_LABELS_USERMETA_KEY = "rillDataLabels";

const LABEL_MARK_PREFIX = "rill_data_labels_";
const LABEL_FONT_SIZE = 11;
// Used when the chart's config carries no text color or font; matches the axis labels.
const FALLBACK_LABEL_COLOR = "#6b7280";
const FALLBACK_LABEL_FONT = "Inter, sans-serif";
// Luminance above which a color takes dark text; the pie and heatmap labels use the same.
const DEFAULT_CONTRAST_THRESHOLD = 0.45;
const HALO_WIDTH = 3;
// A word joiner: invisible, zero-width and, unlike a space, not trimmed off a text mark.
const WORD_JOINER = "\u2060";

/**
 * Name of the label mark built for the layer at `index` of a spec's label layers.
 * A later layer can list it under `avoidMarks` to keep clear of an earlier layer's labels.
 */
export function dataLabelMarkName(index: number): string {
  return `${LABEL_MARK_PREFIX}${index}`;
}

export type DataLabelColor =
  /** A CSS color. */
  | string
  /** The labeled item's own color, for labels that belong to one of several series. */
  | { item: "fill" | "stroke" }
  /**
   * `dark` or `light`, whichever reads on the labeled item's color; for labels drawn on top
   * of it. `threshold` is the luminance of the item's color above which `dark` is used.
   */
  | {
      contrast: "fill" | "stroke";
      dark: string;
      light: string;
      threshold?: number;
    };

export interface DataLabelLayer {
  /**
   * Name of the compiled Vega mark whose items get a label.
   * A Vega-Lite layer named `foo` compiles to the mark `foo_marks`.
   */
  mark: string;
  /**
   * Vega expression for the label text.
   * `datum` is the labeled scenegraph item, so its data row is `datum.datum`.
   */
  text: string;
  /** Vega expression over the same `datum`; items for which it is falsy get no label. */
  test?: string;
  /**
   * Positions to try in order, relative to the item's bounds.
   * `middle` puts the label inside the item, and only when it fits there.
   */
  anchor: LabelAnchor[];
  /**
   * Gap in pixels between the item's edge and the label, per anchor (the last one repeats).
   * A negative gap puts the label inside the item at that edge, where it has to fit.
   */
  offset?: number[];
  /**
   * Pixels to keep free at the top of the plot, so a label above the tallest mark has room.
   * Taken off the range of the scale the labeled mark's `y` uses.
   */
  headroom?: number;
  /** Other compiled marks the labels must not cover. Labels never cover the mark they label. */
  avoidMarks?: string[];
  /**
   * Which labels to place first when there is no room for all of them:
   * a field of the labeled item (e.g. `height`, `x`) and the order to sort it in.
   */
  priority?: { field: string; order: "ascending" | "descending" };
  /** Text color; defaults to the chart's text color. */
  color?: DataLabelColor;
  /**
   * Text color for a label that ended up inside its item (see `offset`), when that differs
   * from `color`. Needs every anchor to be the same one of `top`, `bottom`, `left` or `right`.
   */
  insideColor?: DataLabelColor;
  /**
   * A CSS color to outline the text with, normally the chart's background.
   * Keeps labels readable where they cannot avoid being drawn over other marks.
   */
  halo?: string;
}

/**
 * Adds a text mark per `DataLabelLayer` to a compiled Vega spec and returns the new spec.
 * A spec without label layers is returned as is.
 *
 * Each text mark takes the labeled mark's scenegraph items as its data, so labels follow
 * whatever Vega-Lite did with stacking, offsets and orientation, and the `label` transform
 * positions them against the items' drawn bounds.
 */
export function applyDataLabels(spec: Spec): Spec {
  const layers = readLabelLayers(spec);
  if (!layers.length) return spec;

  const marks = spec.marks ?? [];
  const markNames = new Set(marks.map((mark) => mark.name));
  const style = readTextStyle(spec);

  const labelMarks: Mark[] = [];
  const headrooms = new Map<string, number>();
  layers.forEach((layer, index) => {
    // A layer Vega-Lite compiled away has nothing to label, and a reference to a missing
    // mark would fail the whole chart. The same goes for the marks to avoid.
    const labeled = marks.find((mark) => mark.name === layer.mark);
    if (!labeled) return;
    const avoidMarks = layer.avoidMarks?.filter((name) => markNames.has(name));
    labelMarks.push(createLabelMark({ ...layer, avoidMarks }, index, style));
    if (layer.halo) labelMarks.push(createHaloMark(layer.halo, index, style));
    // Later layers may avoid this one's labels.
    markNames.add(dataLabelMarkName(index));

    const scale = layer.headroom ? positionScale(labeled, "y") : undefined;
    if (scale && layer.headroom) {
      headrooms.set(scale, Math.max(layer.headroom, headrooms.get(scale) ?? 0));
    }
  });
  if (!labelMarks.length) return spec;

  return {
    ...spec,
    ...(spec.scales && {
      scales: spec.scales.map((scale) =>
        withHeadroom(scale, headrooms.get(scale.name)),
      ),
    }),
    // Appended last so labels draw above every other mark.
    marks: [...marks, ...labelMarks],
  };
}

/** Name of the scale a compiled mark positions `channel` with, if it uses one. */
function positionScale(mark: Mark, channel: "x" | "y"): string | undefined {
  const encoding: unknown = mark.encode?.update?.[channel];
  if (typeof encoding !== "object" || encoding === null) return undefined;
  const scale = (encoding as { scale?: unknown }).scale;
  return typeof scale === "string" ? scale : undefined;
}

// Vega-Lite gives a y scale the range `[height, 0]`. Ending it short of the top leaves
// that many pixels of the plot free above the scale's domain.
// A plot too short to spare them keeps its range: ending it past `height` would flip the marks.
function withHeadroom(scale: Scale, headroom: number | undefined): Scale {
  if (!headroom || !("range" in scale) || !Array.isArray(scale.range)) {
    return scale;
  }
  const [start, end] = scale.range as unknown[];
  if (scale.range.length !== 2 || end !== 0) return scale;
  return {
    ...scale,
    range: [start, { signal: `height >= 2 * ${headroom} ? ${headroom} : 0` }],
  } as Scale;
}

function readLabelLayers(spec: Spec): DataLabelLayer[] {
  const layers: unknown = spec.usermeta?.[DATA_LABELS_USERMETA_KEY];
  if (!Array.isArray(layers)) return [];
  return layers.filter(isLabelLayer);
}

function isLabelLayer(value: unknown): value is DataLabelLayer {
  if (typeof value !== "object" || value === null) return false;
  const layer = value as Partial<DataLabelLayer>;
  return (
    typeof layer.mark === "string" &&
    typeof layer.text === "string" &&
    Array.isArray(layer.anchor) &&
    layer.anchor.length > 0
  );
}

interface TextStyle {
  color: string;
  font: string;
}

// Vega-Lite compiles its `text` mark config into the `text` style, and the axis config
// passes through unchanged. Reading them keeps labels in step with the chart's theme.
function readTextStyle(spec: Spec): TextStyle {
  const config = spec.config as
    | {
        style?: { text?: { fill?: unknown; font?: unknown } };
        axisY?: { labelFont?: unknown; labelColor?: unknown };
      }
    | undefined;
  const textStyle = config?.style?.text;
  return {
    color:
      asString(textStyle?.fill) ??
      asString(config?.axisY?.labelColor) ??
      FALLBACK_LABEL_COLOR,
    font:
      asString(textStyle?.font) ??
      asString(config?.axisY?.labelFont) ??
      FALLBACK_LABEL_FONT,
  };
}

function asString(value: unknown): string | undefined {
  return typeof value === "string" && value ? value : undefined;
}

function createLabelMark(
  layer: DataLabelLayer,
  index: number,
  style: TextStyle,
): TextMark {
  const text = layer.test
    ? `(${layer.test}) ? (${layer.text}) : ''`
    : layer.text;
  const insideTest = layer.insideColor && placedInsideTest(layer.anchor);

  return {
    type: "text",
    name: dataLabelMarkName(index),
    from: { data: layer.mark },
    // Hover targets sit underneath; a label must not swallow their pointer events.
    interactive: false,
    // Above the halo marks, which have to be defined after the labels they outline.
    zindex: 1,
    encode: {
      update: {
        text: { signal: `(${text}) === '' ? '' : ${paddedText(text)}` },
        // Here `datum` is the labeled item.
        fill: { signal: fillExpression(layer.color, style, "datum") },
        font: { value: style.font },
        fontSize: { value: LABEL_FONT_SIZE },
      },
    },
    transform: [
      {
        type: "label",
        // The transform rasterizes the avoided marks at this size, and a zero-sized
        // canvas throws; a chart can briefly have no height while its container lays out.
        size: { signal: "[max(1, width), max(1, height)]" },
        anchor: layer.anchor,
        offset: layer.offset ?? [0],
        // Labels stay within the plot: text past its edge would be cut off by the canvas.
        padding: 0,
        ...(layer.avoidMarks?.length && { avoidMarks: layer.avoidMarks }),
        // The transform sorts the label items, whose `datum` is the labeled item.
        ...(layer.priority && {
          sort: {
            field: `datum.${layer.priority.field}`,
            order: layer.priority.order,
          },
        }),
      },
      // The transform hides a label it cannot place by zeroing its opacity and clearing its
      // position, which leaves the text at the plot's origin with its default baseline:
      // above the plot, where its bounds would make `autosize: fit` shrink the chart.
      // Hanging it below the origin keeps a hidden label inside the plot.
      {
        type: "formula",
        as: "baseline",
        expr: "datum.opacity ? datum.baseline : 'top'",
      },
      // In these formulas `datum` is the label, and `datum.datum` the labeled item.
      ...(insideTest
        ? [
            {
              type: "formula" as const,
              as: "fill",
              expr: `${insideTest} ? ${fillExpression(layer.insideColor, style, "datum.datum")} : ${fillExpression(layer.color, style, "datum.datum")}`,
            },
          ]
        : []),
    ],
  };
}

/**
 * Vega expression that pads the label text `text` (an expression) with a space on either side.
 * The transform lets labels touch each other and the edges of the mark they sit in; the
 * spaces count toward the text's width, which gives neighbors a gap and a label inside a
 * mark a margin. Vega trims a text mark's whitespace, so a word joiner guards each space.
 */
function paddedText(text: string): string {
  return `${quote(WORD_JOINER + " ")} + (${text}) + ${quote(" " + WORD_JOINER)}`;
}

/**
 * An outline behind the labels of the layer at `index`: the same text at the same
 * positions, stroked instead of filled. A text mark draws its stroke over its fill,
 * so the outline has to be a mark of its own underneath.
 */
function createHaloMark(
  color: string,
  index: number,
  style: TextStyle,
): TextMark {
  return {
    type: "text",
    name: `${dataLabelMarkName(index)}_halo`,
    from: { data: dataLabelMarkName(index) },
    interactive: false,
    encode: {
      update: {
        // Empty for a hidden label, so it adds nothing to the chart's bounds.
        text: { signal: "datum.opacity ? datum.text : ''" },
        x: { field: "x" },
        y: { field: "y" },
        align: { field: "align" },
        baseline: { field: "baseline" },
        font: { value: style.font },
        fontSize: { value: LABEL_FONT_SIZE },
        fill: { value: "transparent" },
        stroke: { value: color },
        strokeWidth: { value: HALO_WIDTH },
        strokeJoin: { value: "round" },
      },
    },
  };
}

/**
 * Vega expression that is true for a label the transform placed inside its item.
 * The transform aligns a label away from the edge it sits at: a label outside the right
 * edge is left-aligned, one inside it right-aligned; likewise for the baseline.
 */
function placedInsideTest(anchors: LabelAnchor[]): string | undefined {
  const [anchor] = anchors;
  if (anchors.some((other) => other !== anchor)) return undefined;
  if (anchor === "left" || anchor === "right") {
    return `datum.align === '${anchor}'`;
  }
  if (anchor === "top" || anchor === "bottom") {
    return `datum.baseline === '${anchor}'`;
  }
  return undefined;
}

/** Vega expression for a label's color, where `item` is the expression for the labeled item. */
function fillExpression(
  color: DataLabelColor | undefined,
  style: TextStyle,
  item: string,
): string {
  if (color === undefined) return quote(style.color);
  if (typeof color === "string") return quote(color);
  if ("item" in color) return `${item}.${color.item}`;
  const threshold = color.threshold ?? DEFAULT_CONTRAST_THRESHOLD;
  return `cssLuminance(${item}.${color.contrast}) > ${threshold} ? ${quote(color.dark)} : ${quote(color.light)}`;
}

const luminanceByColor = new Map<string, number>();
let colorProbe: CanvasRenderingContext2D | null | undefined;

/**
 * Relative luminance (WCAG, 0 to 1) of any CSS color; NaN when it cannot be told.
 *
 * Vega's own `luminance` only reads the color syntaxes d3-color knows, and the chart
 * palette is written in newer ones such as `hsl(163deg 50% 45%)` and `oklch(...)`.
 * So the browser parses the color here: it is painted on a one-pixel canvas and read back.
 */
export function cssLuminance(color: unknown): number {
  if (typeof color !== "string") return NaN;
  const known = luminanceByColor.get(color);
  if (known !== undefined) return known;

  if (colorProbe === undefined) {
    colorProbe =
      typeof document === "undefined"
        ? null
        : document
            .createElement("canvas")
            .getContext("2d", { willReadFrequently: true });
  }
  let luminance = NaN;
  if (colorProbe) {
    // An invalid color leaves the transparent fill in place, which reads back as no color.
    colorProbe.clearRect(0, 0, 1, 1);
    colorProbe.fillStyle = "rgba(0, 0, 0, 0)";
    colorProbe.fillStyle = color;
    colorProbe.fillRect(0, 0, 1, 1);
    const [red, green, blue, alpha] = colorProbe.getImageData(0, 0, 1, 1).data;
    if (alpha > 0) {
      const [r, g, b] = [red, green, blue].map((channel) => {
        const c = channel / 255;
        return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      });
      luminance = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    }
  }
  luminanceByColor.set(color, luminance);
  return luminance;
}

// Available to every chart's expressions. The name cannot clash with a measure formatter:
// those are all prefixed (see `sanitizeFieldName`).
expressionFunction("cssLuminance", cssLuminance);

/** A Vega expression string literal for `value`. */
export function quote(value: string): string {
  return JSON.stringify(value);
}
