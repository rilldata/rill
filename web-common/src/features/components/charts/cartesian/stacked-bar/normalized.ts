import {
  escapeVegaString,
  sanitizeValueForVega,
} from "@rilldata/web-common/components/vega/util";
import type { ChartDataResult } from "@rilldata/web-common/features/components/charts";
import {
  buildHoverRuleLayer,
  centerGroupedBars,
  createCartesianMultiValueTooltipChannel,
  createColorEncoding,
  createConfigWithLegend,
  createDefaultTooltipEncoding,
  createEncoding,
  createMultiLayerBaseSpec,
  createPositionEncoding,
} from "@rilldata/web-common/features/components/charts/builder";
import {
  createComparisonOpacityEncoding,
  createComparisonTransforms,
  createComparisonXOffsetEncoding,
  MeasureKeyField,
} from "@rilldata/web-common/features/components/charts/comparison-builder";
import {
  BAR_LABEL_LAYER,
  barSegmentLabels,
  compiledMarkName,
  isCurrentPeriod,
  segmentShare,
  withDataLabels,
} from "@rilldata/web-common/features/components/charts/data-labels";
import type { TooltipValue } from "@rilldata/web-common/features/components/charts/types";
import type { VisualizationSpec } from "svelte-vega";
import type { Field } from "vega-lite/types_unstable/channeldef.js";
import type { LayerSpec } from "vega-lite/types_unstable/spec/layer.js";
import type { UnitSpec } from "vega-lite/types_unstable/spec/unit.js";
import type { Transform } from "vega-lite/types_unstable/transform.js";
import type { CartesianChartSpec } from "../CartesianChartProvider";
import {
  isHorizontal,
  toVerticalSpec,
  transposeCartesianSpec,
} from "../orientation";
import { createVegaTransformPivotConfig } from "../util";

export function generateVLStackedBarNormalizedSpec(
  chartConfig: CartesianChartSpec,
  data: ChartDataResult,
): VisualizationSpec {
  // The spec is built for the vertical layout and transposed at the end when
  // the measure sits on x.
  const horizontal = isHorizontal(chartConfig);
  const config = toVerticalSpec(chartConfig);

  const spec = createMultiLayerBaseSpec();
  const baseEncoding = createEncoding(config, data);
  const vegaConfig = createConfigWithLegend(config, config.color);

  const colorField =
    typeof config.color === "object" ? config.color.field : undefined;
  const sanitizedXField = sanitizeValueForVega(config.x?.field);
  const yField = config.y?.field;
  const sanitizedYField = sanitizeValueForVega(yField);

  // Check if comparison mode is enabled
  const hasComparison = data.hasComparison;

  if (baseEncoding.y && yField) {
    baseEncoding.y = {
      ...baseEncoding.y,
      stack: "normalize",
      scale: {
        zero: false,
        // Add padding at the end of the measure axis for hover space since normalized charts go to 100%
        domainMax: 1.1,
      },
      axis: {
        ...(!config.y?.showAxisTitle && { title: null }),
        format: ".0%",
      },
    };

    // Add a transform to calculate the percentage
    // When in comparison mode, include the measure_key in groupby
    // so each period (current vs comparison) totals to 100% independently
    const groupbyFields = config.x?.field ? [sanitizedXField] : [];
    if (hasComparison) {
      groupbyFields.push(MeasureKeyField);
    }

    const percentageTransforms: Transform[] = [
      {
        joinaggregate: [
          {
            op: "sum",
            field: sanitizedYField,
            as: "total",
          },
        ],
        groupby: groupbyFields,
      },
      {
        calculate: `datum['${escapeVegaString(yField)}'] / datum.total`,
        as: "percentage",
      },
    ];

    // Apply comparison transforms if needed
    if (hasComparison && colorField) {
      const comparisonTransforms = createComparisonTransforms(
        config.x?.field,
        config.y?.field,
        colorField,
      );
      spec.transform = [...comparisonTransforms, ...percentageTransforms];
    } else if (hasComparison) {
      const comparisonTransforms = createComparisonTransforms(
        config.x?.field,
        config.y?.field,
      );
      spec.transform = [...comparisonTransforms, ...percentageTransforms];
    } else {
      spec.transform = percentageTransforms;
    }

    // Add percentage to tooltip
    const tooltipValues = createDefaultTooltipEncoding(
      [config.x, config.y, config.color],
      data,
    );
    baseEncoding.tooltip = tooltipValues
      .map((t: TooltipValue) => {
        if (t.field === sanitizedYField) {
          return [
            {
              ...t,
            },
            {
              ...t,
              title: `${t.title} (%)`,
              field: "percentage",
              formatType: undefined,
              format: ".1%",
            },
          ];
        }
        return t;
      })
      .flat();
  }

  const multiValueTooltipChannel = createCartesianMultiValueTooltipChannel(
    { x: config.x, colorField, yField },
    data,
  );

  // Axis label layout depends on the channel the axis ends up on.
  spec.encoding = {
    x: {
      ...createPositionEncoding(
        config.x,
        data,
        horizontal ? "y" : "x",
        vegaConfig,
      ),
      bandPosition: 0,
    },
  };

  const hoverRuleLayer = buildHoverRuleLayer({
    xField: config.x?.field,
    domainValues: data.domainValues,
    isBarMark: true,
    defaultTooltip: baseEncoding.tooltip as TooltipValue[],
    multiValueTooltipChannel,
    xSort: config.x?.sort,
    primaryColor: data.theme.primary,
    isDarkMode: data.isDarkMode,
    pivot: createVegaTransformPivotConfig(
      sanitizedXField,
      sanitizedYField,
      colorField,
      !!hasComparison,
      !!multiValueTooltipChannel?.length,
    ),
  });

  const barLayer: UnitSpec<Field> = {
    mark: { type: "bar", clip: true, width: { band: 0.9 } },
    encoding: {
      y: baseEncoding.y,
      color: createColorEncoding(config.color, data),
      tooltip: baseEncoding.tooltip,
    },
  };

  if (hasComparison && colorField) {
    // Comparison mode for stacked bars: use transforms with color dimension
    barLayer.encoding!.xOffset = createComparisonXOffsetEncoding();
    barLayer.encoding!.opacity = createComparisonOpacityEncoding(yField);
  } else if (hasComparison) {
    barLayer.encoding!.xOffset = createComparisonXOffsetEncoding();
    barLayer.encoding!.opacity = createComparisonOpacityEncoding(yField);
  }

  // Named so that data labels can attach to the compiled bars.
  const labeledField = config.show_data_labels ? yField : undefined;
  if (labeledField) barLayer.name = BAR_LABEL_LAYER;

  const layers: Array<LayerSpec<Field> | UnitSpec<Field>> = [
    hoverRuleLayer,
    centerGroupedBars(barLayer, vegaConfig),
  ];

  spec.layer = layers;

  const result: VisualizationSpec = {
    ...spec,
    ...(vegaConfig && { config: vegaConfig }),
  };

  const oriented = horizontal ? transposeCartesianSpec(result) : result;
  if (!labeledField) return oriented;

  return withDataLabels(oriented, [
    barSegmentLabels({
      mark: compiledMarkName(BAR_LABEL_LAYER),
      // A normalized bar shows shares, so its labels do too.
      text: segmentShare(horizontal),
      test: hasComparison ? isCurrentPeriod(labeledField) : undefined,
    }),
  ]);
}
