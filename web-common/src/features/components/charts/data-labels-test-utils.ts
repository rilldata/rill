import { applyDataLabels } from "@rilldata/web-common/components/vega/data-labels";
import type { VisualizationSpec } from "svelte-vega";
import * as vega from "vega";
import { compile, type TopLevelSpec } from "vega-lite";

export interface RenderedLabel {
  text: string;
  x: number;
  y: number;
  align: string;
  baseline: string;
  fill: string;
}

/**
 * Gives jsdom's canvas a 2D context that draws nothing and reports six pixels per character.
 * Vega's `label` transform rasterizes the marks it must avoid; with this context that raster
 * stays empty, so every label is placed at its first anchor. That is enough to check what a
 * chart labels and where; whether labels collide is a property of real pixels.
 */
export function stubCanvas2D() {
  const context = new Proxy(
    {},
    {
      get(_target, property) {
        if (property === "measureText") {
          return (text: string) => ({ width: text.length * 6 });
        }
        if (property === "getImageData") {
          return (_x: number, _y: number, width: number, height: number) => ({
            data: new Uint8ClampedArray(width * height * 4),
          });
        }
        return () => undefined;
      },
      set: () => true,
    },
  );
  Object.defineProperty(HTMLCanvasElement.prototype, "getContext", {
    configurable: true,
    value: () => context,
  });
}

/** Size of the plot `renderDataLabels` lays charts out in. */
export const PLOT_WIDTH = 900;
export const PLOT_HEIGHT = 400;

/**
 * Compiles a chart spec the way the renderer does (Vega-Lite compile, then the data label
 * patch), runs it headless over `rows`, and returns the labels it draws.
 * `formatters` are the measure formatter functions a chart registers, by function name.
 *
 * Without a renderer Vega estimates text at most of an em per character, far wider than
 * a browser draws it, and a label that does not fit is not drawn. Keep test labels short.
 */
export async function renderDataLabels(
  spec: VisualizationSpec,
  rows: Record<string, unknown>[],
  formatters: Record<string, (value: number) => string> = {},
  height = PLOT_HEIGHT,
): Promise<RenderedLabel[]> {
  stubCanvas2D();
  for (const [name, fn] of Object.entries(formatters)) {
    vega.expressionFunction(name, fn);
  }

  const compiled = compile(
    { ...spec, width: PLOT_WIDTH, height } as TopLevelSpec,
    // As in the app's chart config: measure formatters are custom format types.
    { config: { customFormatTypes: true } },
  ).spec;
  const view = new vega.View(vega.parse(applyDataLabels(compiled)), {
    renderer: "none",
  });
  view.data("metrics-view", rows);
  await view.runAsync();

  const labels: RenderedLabel[] = [];
  // The scenegraph's root group is not part of Vega's typings.
  const scenegraph = view.scenegraph() as unknown as { root: SceneNode };
  collectLabels(scenegraph.root, labels);
  view.finalize();
  return labels;
}

interface SceneNode {
  marktype?: string;
  name?: string;
  items?: SceneNode[];
  text?: string;
  opacity?: number;
  x?: number;
  y?: number;
  align?: string;
  baseline?: string;
  fill?: string;
}

function collectLabels(node: SceneNode, labels: RenderedLabel[]) {
  // `rill_data_labels_<n>`; a `_halo` mark repeats the labels it outlines.
  if (
    node.marktype === "text" &&
    /^rill_data_labels_\d+$/.test(node.name ?? "")
  ) {
    for (const item of node.items ?? []) {
      // The transform hides a label by zeroing its opacity; an empty text is a row without one.
      if (!item.opacity || !item.text) continue;
      labels.push({
        // Labels are padded with a guarded space on either side to keep them apart.
        text: item.text.replace(/\u2060/g, "").trim(),
        x: item.x ?? NaN,
        y: item.y ?? NaN,
        align: item.align ?? "",
        baseline: item.baseline ?? "",
        fill: item.fill ?? "",
      });
    }
    return;
  }
  for (const child of node.items ?? []) collectLabels(child, labels);
}
