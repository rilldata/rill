import {
  escapeVegaString,
  sanitizeValueForVega,
} from "@rilldata/web-common/components/vega/util";
import type {
  ChartDataResult,
  ColorMapping,
} from "@rilldata/web-common/features/components/charts/types";
import { resolveCSSVariable } from "@rilldata/web-common/features/components/charts/util";
import { COMPARISON_COLORS } from "@rilldata/web-common/features/dashboards/config";
import type { VisualizationSpec } from "svelte-vega";
import type { ColorDef, Field } from "vega-lite/types_unstable/channeldef.js";
import type { LayerSpec } from "vega-lite/types_unstable/spec/layer.js";
import type { UnitSpec } from "vega-lite/types_unstable/spec/unit.js";
import {
  buildHoverRuleLayer,
  createConfigWithLegend,
  createDefaultTooltipEncoding,
  createMultiLayerBaseSpec,
  createPositionEncoding,
} from "../builder";
import type { ComboChartSpec } from "./ComboChartProvider";

/** A combo chart draws its lines heavier than Rill's default line, where the theme sets no width. */
const COMBO_LINE_WIDTH = 2;

function getColorForField(
  encoding: "y1" | "y2",
  label: string,
  config: ComboChartSpec,
): string {
  const colorMapping = config.color?.colorMapping;

  if (colorMapping) {
    const mapping = colorMapping?.find?.((m) => m.value === label);
    if (mapping) {
      return mapping.color;
    }
  }

  // Use qualitative palette colors for the two measures
  if (encoding === "y1") return COMPARISON_COLORS[0];
  if (encoding === "y2") return COMPARISON_COLORS[1];

  // Fallback to qualitative palette color 3
  return COMPARISON_COLORS[2];
}

export function generateVLComboChartSpec(
  config: ComboChartSpec,
  data: ChartDataResult,
): VisualizationSpec {
  const measureField = "Measure";
  const valueField = "value";

  const spec = createMultiLayerBaseSpec();
  // The line width is set in the chart's config rather than on the marks, so that a widget's
  // `vl_config` can still set it. The chart's lines are its only `line` marks.
  const vegaConfig = createConfigWithLegend(
    config,
    config.color,
    data.chartTheme,
    {
      line: { strokeWidth: data.chartTheme?.line?.width ?? COMBO_LINE_WIDTH },
    },
  );

  const y1MarkType = config.y1?.mark || "bar";
  const y2MarkType = config.y2?.mark || "line";

  const defaultTooltipChannel = createDefaultTooltipEncoding(
    [config.x, config.y1, config.y2],
    data,
  );

  const measures: string[] = [];
  const measureDisplayNames: Record<string, string> = {};
  const colorMapping: ColorMapping = [];

  if (config.y1?.field) {
    measures.push(config.y1.field);
    measureDisplayNames[config.y1.field] =
      data.fields[config.y1.field]?.displayName || config.y1.field;
    colorMapping.push({
      value: config.y1.field,
      color: getColorForField(
        "y1",
        measureDisplayNames[config.y1.field],
        config,
      ),
    });
  }
  if (config.y2?.field) {
    measures.push(config.y2.field);
    measureDisplayNames[config.y2.field] =
      data.fields[config.y2.field]?.displayName || config.y2.field;
    colorMapping.push({
      value: config.y2.field,
      color: getColorForField(
        "y2",
        measureDisplayNames[config.y2.field],
        config,
      ),
    });
  }

  // Transform data to long format for legend
  spec.transform = [
    {
      fold: measures.map((measure) => sanitizeValueForVega(measure)),
      as: [measureField, valueField],
    },
  ];

  spec.height = "container";
  spec.encoding = {
    x: createPositionEncoding(config.x, data, "x", vegaConfig),
  };

  const layers: Array<LayerSpec<Field> | UnitSpec<Field>> = [];

  // Add hover rule layer
  layers.push(
    buildHoverRuleLayer({
      xField: config.x?.field,
      domainValues: data.domainValues,
      isBarMark: y1MarkType === "bar" || y2MarkType === "bar",
      defaultTooltip: defaultTooltipChannel,
      xSort: config.x?.sort,
      primaryColor: data.theme.primary,
      isDarkMode: data.isDarkMode,
      xBand: config.x?.type === "temporal" ? 0.5 : undefined,
    }),
  );

  const legend = {
    labelExpr:
      Object.entries(measureDisplayNames)
        .map(
          ([key, value]) =>
            `datum.value === '${escapeVegaString(key)}' ? '${escapeVegaString(value)}' : `,
        )
        .join("") + "datum.value",
  };

  const baseColorEncoding: ColorDef<Field> = {
    field: measureField,
    type: "nominal",
    // Only apply legend if orientation is not "none"
    ...(config.color?.legendOrientation !== "none" && { legend }),
    scale: {
      domain: colorMapping.map((m) => m.value),
      // Resolve CSS variables for canvas rendering
      range: colorMapping.map((m) => resolveCSSVariable(m.color)),
      type: "ordinal",
    },
  };

  const dataLayers: Array<UnitSpec<Field>> = [];

  if (config.y1?.field) {
    const y1Layer: UnitSpec<Field> = {
      transform: [
        {
          filter: `datum['${measureField}'] === '${escapeVegaString(config.y1.field)}'`,
        },
      ],
      mark: {
        type: y1MarkType,
        clip: true,
        ...(y1MarkType === "bar" && { width: { band: 0.9 } }),
        ...(y1MarkType === "line" && {
          point: true,
          interpolate: "monotone",
        }),
      },
      encoding: {
        ...(y1MarkType === "line" &&
          config.x?.type === "temporal" && {
            x: {
              ...createPositionEncoding(config.x, data, "x"),
              bandPosition: 0.5,
            },
          }),
        y: {
          ...createPositionEncoding(config.y1, data, "y"),
          field: valueField,
          axis: {
            ...createPositionEncoding(config.y1, data, "y").axis,
            orient: "left",
          },
          ...(y1MarkType === "bar" &&
            unstackedBars(createPositionEncoding(config.y1, data, "y"))),
        },
        color: baseColorEncoding,
      },
    };
    dataLayers.push(y1Layer);
  }

  if (config.y2?.field) {
    const y2Layer: UnitSpec<Field> = {
      transform: [
        {
          filter: `datum['${measureField}'] === '${escapeVegaString(config.y2.field)}'`,
        },
      ],
      mark: {
        type: y2MarkType,
        clip: true,
        ...(y2MarkType === "bar" && { width: { band: 0.9 } }),
        ...(y2MarkType === "line" && {
          point: true,
          interpolate: "monotone",
        }),
      },
      encoding: {
        ...(y2MarkType === "line" &&
          config.x?.type === "temporal" && {
            x: {
              ...createPositionEncoding(config.x, data, "x"),
              bandPosition: 0.5,
            },
          }),
        y: {
          ...createPositionEncoding(config.y2, data, "y"),
          field: valueField,
          axis: {
            ...createPositionEncoding(config.y2, data, "y").axis,
            orient: "right",
          },
          ...(y2MarkType === "bar" &&
            unstackedBars(createPositionEncoding(config.y2, data, "y"))),
        },
        color: baseColorEncoding,
      },
    };
    dataLayers.push(y2Layer);
  }

  // Sort layers so bar layers come first, then line layers (ensuring lines are on top)
  dataLayers.sort((unitA, unitB) => {
    const aMarkType =
      typeof unitA.mark === "string" ? unitA.mark : unitA.mark?.type || "bar";
    const bMarkType =
      typeof unitB.mark === "string" ? unitB.mark : unitB.mark?.type || "bar";

    // Bar layers should come before line layers
    if (aMarkType === "bar" && bMarkType === "line") return -1;
    if (aMarkType === "line" && bMarkType === "bar") return 1;
    return 0;
  });

  // Add sorted data layers to the main layers array
  layers.push(...dataLayers);

  spec.layer = layers;

  // Add dual axis resolution
  spec.resolve = {
    scale: { y: "independent" },
    axis: { y: "independent" },
  };

  return {
    ...spec,
    ...(vegaConfig && { config: vegaConfig }),
  };
}

/**
 * Each layer of a combo chart draws one measure, but its color names the measure field, which
 * Vega-Lite stacks bars by. A bar is drawn on its own instead, from the zero its stack of one gave
 * the axis, so that a theme's corner radius rounds it (see `generateSpec`).
 */
function unstackedBars(position: { scale?: object | null }) {
  return { stack: null, scale: { ...position.scale, zero: true } };
}
