import { sanitizeValueForVega } from "@rilldata/web-common/components/vega/util";
import type { ChartDataResult } from "@rilldata/web-common/features/components/charts";
import {
  buildHoverPointOverlay,
  buildHoverRuleLayer,
  createCartesianMultiValueTooltipChannel,
  createColorEncoding,
  createConfigWithLegend,
  createDefaultTooltipEncoding,
  createMultiLayerBaseSpec,
  createPositionEncoding,
  createStackOverride,
} from "@rilldata/web-common/features/components/charts/builder";
import {
  areaBandLabels,
  areaTopLabels,
  chartBackground,
  compiledLineMarkNames,
  compiledMarkName,
  drawnXExtent,
  FENCE_LABEL_LAYERS,
  formatMeasure,
  labelFenceLayers,
  labelPointLayer,
  LINE_LABEL_LAYER,
  POINT_LABEL_LAYER,
  rowValue,
  withDataLabels,
} from "@rilldata/web-common/features/components/charts/data-labels";
import type { VisualizationSpec } from "svelte-vega";
import type { Field } from "vega-lite/types_unstable/channeldef.js";
import type { LayerSpec } from "vega-lite/types_unstable/spec/layer.js";
import type { UnitSpec } from "vega-lite/types_unstable/spec/unit.js";
import type { CartesianChartSpec } from "../CartesianChartProvider";
import { toVerticalSpec } from "../orientation";

export function generateVLAreaChartSpec(
  chartConfig: CartesianChartSpec,
  data: ChartDataResult,
): VisualizationSpec {
  // Area charts are always drawn with the dimension on x. The reconciler
  // rejects a measure on x for them; reading the fields by role here keeps
  // the builder consistent with the provider, which queries the same way.
  const config = toVerticalSpec(chartConfig);

  const spec = createMultiLayerBaseSpec();
  const vegaConfig = createConfigWithLegend(config, config.color);

  const colorField =
    typeof config.color === "object" ? config.color.field : undefined;
  const sanitizedXField = sanitizeValueForVega(config.x?.field);
  const yField = config.y?.field;
  const sanitizedYField = sanitizeValueForVega(yField);

  const defaultTooltipChannel = createDefaultTooltipEncoding(
    [config.x, config.y, config.color],
    data,
  );
  const multiValueTooltipChannel = createCartesianMultiValueTooltipChannel(
    { x: config.x, colorField, yField },
    data,
  );

  const xEncoding = createPositionEncoding(config.x, data, "x", vegaConfig);
  xEncoding.scale = { ...(xEncoding.scale ?? {}), padding: 8 };
  spec.encoding = { x: xEncoding };

  const colorEncoding = createColorEncoding(config.color, data);
  const labeledField = config.show_data_labels ? yField : undefined;

  const inner: UnitSpec<Field>[] = [
    { mark: "area" },
    {
      ...(labeledField && { name: LINE_LABEL_LAYER }),
      mark: { type: "line", opacity: 0.5 },
    },
    buildHoverPointOverlay(),
    ...(labeledField
      ? [labelPointLayer(POINT_LABEL_LAYER, colorEncoding)]
      : []),
  ];

  const layers: Array<LayerSpec<Field> | UnitSpec<Field>> = [
    {
      encoding: {
        y: {
          ...createPositionEncoding(config.y, data, "y"),
          stack: "zero",
          ...createStackOverride(config.y, colorField),
        },
        color: colorEncoding,
      },
      layer: inner,
    },
    buildHoverRuleLayer({
      xField: config.x?.field,
      domainValues: data.domainValues,
      defaultTooltip: defaultTooltipChannel,
      multiValueTooltipChannel,
      xSort: config.x?.sort,
      primaryColor: data.theme.primary,
      isDarkMode: data.isDarkMode,
      isInteractive: config.isInteractive,
      pivot:
        sanitizedXField &&
        sanitizedYField &&
        colorField &&
        multiValueTooltipChannel?.length
          ? {
              field: sanitizeValueForVega(colorField),
              value: sanitizedYField,
              groupby: [sanitizedXField],
            }
          : undefined,
    }),
  ];

  // Labels of a stacked area sit inside its bands; see `labelFenceLayers`.
  const ends =
    labeledField && colorField
      ? drawnXExtent(config.x, [labeledField], data)
      : undefined;
  if (ends && config.x) {
    layers.push(
      ...labelFenceLayers(
        config.x.field,
        ends,
        chartBackground(data.isDarkMode),
      ),
    );
  }

  spec.layer = layers;

  const result: VisualizationSpec = {
    ...spec,
    ...(vegaConfig && { config: vegaConfig }),
    ...(config.isInteractive && sanitizedXField
      ? { usermeta: { brushTemporalField: sanitizedXField } }
      : {}),
  };
  if (!labeledField) return result;

  const label = {
    mark: compiledMarkName(POINT_LABEL_LAYER),
    text: formatMeasure(labeledField, rowValue(labeledField)),
    temporal: config.x?.type === "temporal",
  };
  // The lines trace the edges of the bands, so avoiding them keeps a label inside its band.
  const lineMarks = compiledLineMarkNames(LINE_LABEL_LAYER);
  return withDataLabels(result, [
    colorField
      ? areaBandLabels({
          ...label,
          avoidMarks: [
            ...lineMarks,
            ...FENCE_LABEL_LAYERS.map(compiledMarkName),
          ],
          isDarkMode: data.isDarkMode,
        })
      : areaTopLabels({ ...label, avoidMarks: lineMarks }),
  ]);
}
