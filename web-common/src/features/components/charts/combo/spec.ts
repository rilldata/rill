import { sanitizeValueForVega } from "@rilldata/web-common/components/vega/util";
import type {
  ChartDataResult,
  ColorMapping,
} from "@rilldata/web-common/features/components/charts/types";
import { resolveCSSVariable } from "@rilldata/web-common/features/components/charts/util";
import { COMPARISON_COLORS } from "@rilldata/web-common/features/dashboards/config";
import {
  dataLabelMarkName,
  type DataLabelLayer,
} from "@rilldata/web-common/components/vega/data-labels";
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
import {
  barEndLabels,
  chartBackground,
  compiledLineMarkNames,
  compiledMarkName,
  formatMeasure,
  labelPointLayer,
  linePointLabels,
  rowValue,
  withDataLabels,
} from "../data-labels";
import type { ComboChartSpec } from "./ComboChartProvider";

// Area of the point markers Vega-Lite draws on a line with `point: true`.
const LINE_POINT_SIZE = 30;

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
  const vegaConfig = createConfigWithLegend(config, config.color);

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
        .map(([key, value]) => `datum.value === '${key}' ? '${value}' : `)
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
  // The measure each data layer draws, for formatting its data labels.
  const layerMeasures = new Map<UnitSpec<Field>, string>();

  if (config.y1?.field) {
    const y1Layer: UnitSpec<Field> = {
      transform: [
        {
          filter: `datum['${measureField}'] === '${config.y1.field}'`,
        },
      ],
      mark: {
        type: y1MarkType,
        clip: true,
        ...(y1MarkType === "bar" && { width: { band: 0.9 } }),
        ...(y1MarkType === "line" && {
          point: true,
          strokeWidth: 2,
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
        },
        color: baseColorEncoding,
      },
    };
    dataLayers.push(y1Layer);
    layerMeasures.set(y1Layer, config.y1.field);
  }

  if (config.y2?.field) {
    const y2Layer: UnitSpec<Field> = {
      transform: [
        {
          filter: `datum['${measureField}'] === '${config.y2.field}'`,
        },
      ],
      mark: {
        type: y2MarkType,
        clip: true,
        ...(y2MarkType === "bar" && { width: { band: 0.9 } }),
        ...(y2MarkType === "line" && {
          point: true,
          strokeWidth: 2,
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
        },
        color: baseColorEncoding,
      },
    };
    dataLayers.push(y2Layer);
    layerMeasures.set(y2Layer, config.y2.field);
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

  // Data labels: bars are labeled at their end and lines at their points.
  const dataLabels: DataLabelLayer[] = [];
  if (config.show_data_labels) {
    const series = dataLayers.map((unit, index) => {
      const isBar =
        (typeof unit.mark === "string" ? unit.mark : unit.mark?.type) === "bar";
      const name = `rill_combo_${index}`;
      return {
        unit,
        isBar,
        name,
        pointsName: `${name}_points`,
        measure: layerMeasures.get(unit) ?? "",
        marks: isBar ? [compiledMarkName(name)] : compiledLineMarkNames(name),
      };
    });

    for (const { unit, isBar, name, pointsName } of series) {
      if (isBar) {
        layers.push({ ...unit, name });
        continue;
      }
      // A line is one item per series, so its labels attach to a point layer that
      // shares the line's filter and encodings.
      const { mark, ...shared } = unit;
      layers.push({
        ...shared,
        layer: [
          { name, mark },
          labelPointLayer(pointsName, baseColorEncoding, LINE_POINT_SIZE),
        ],
      });
    }

    const lineMarks = series
      .filter((current) => !current.isBar)
      .flatMap((current) => current.marks);
    // A line runs across the bars, so its labels cannot keep clear of them. They are
    // outlined in the background color instead, to read on a bar as well as beside it.
    for (const current of series) {
      const label = {
        text: formatMeasure(current.measure, rowValue(valueField)),
        // Clear of every line and of the labels placed before.
        avoidMarks: [
          ...lineMarks,
          ...dataLabels.map((_, index) => dataLabelMarkName(index)),
        ],
        temporal: config.x?.type === "temporal",
      };
      dataLabels.push(
        current.isBar
          ? barEndLabels({
              ...label,
              mark: current.marks[0],
              horizontal: false,
            })
          : linePointLabels({
              ...label,
              mark: compiledMarkName(current.pointsName),
              seriesColored: true,
              halo: chartBackground(data.isDarkMode),
            }),
      );
    }
  } else {
    // Add sorted data layers to the main layers array
    layers.push(...dataLayers);
  }

  spec.layer = layers;

  // Add dual axis resolution
  spec.resolve = {
    scale: { y: "independent" },
    axis: { y: "independent" },
  };

  return withDataLabels(
    {
      ...spec,
      ...(vegaConfig && { config: vegaConfig }),
    },
    dataLabels,
  );
}
