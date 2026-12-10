import {
  sanitizeFieldName,
  sanitizeValueForVega,
} from "@rilldata/web-common/components/vega/util";
import type { DataLabelLayer } from "@rilldata/web-common/components/vega/data-labels";
import { SortOrderField } from "@rilldata/web-common/features/components/charts/comparison-builder";
import type { TooltipValue } from "@rilldata/web-common/features/components/charts/types";
import { ComparisonDeltaPreviousSuffix } from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry";
import type { VisualizationSpec } from "svelte-vega";
import type {
  Field,
  NumericMarkPropDef,
  OffsetDef,
} from "vega-lite/types_unstable/channeldef.js";
import type { Encoding } from "vega-lite/types_unstable/encoding.js";
import type { LayerSpec } from "vega-lite/types_unstable/spec/layer.js";
import type { UnitSpec } from "vega-lite/types_unstable/spec/unit.js";
import type { Transform } from "vega-lite/types_unstable/transform.js";
import {
  buildHoverPointOverlay,
  buildHoverRuleLayer,
  createColorEncoding,
  createConfigWithLegend,
  createMultiLayerBaseSpec,
  createPositionEncoding,
} from "../builder";
import {
  areaBandLabels,
  BAR_LABEL_LAYER,
  barEndLabels,
  barSegmentLabels,
  chartBackground,
  compiledLineMarkNames,
  compiledMarkName,
  drawnXExtent,
  FENCE_LABEL_LAYERS,
  formatOneOfMeasures,
  labelFenceLayers,
  labelPointLayer,
  LINE_LABEL_LAYER,
  linePointLabels,
  POINT_LABEL_LAYER,
  rowValue,
  segmentShare,
  withDataLabels,
} from "../data-labels";
import type { ChartDataResult } from "../types";
import type { CartesianChartSpec } from "./CartesianChartProvider";
import {
  isHorizontal,
  toVerticalSpec,
  transposeCartesianSpec,
} from "./orientation";

export function generateVLMultiMetricChartSpec(
  chartConfig: CartesianChartSpec,
  data: ChartDataResult,
  markType:
    | "grouped_bar"
    | "stacked_bar"
    | "stacked_bar_normalized"
    | "stacked_area"
    | "line" = "grouped_bar",
): VisualizationSpec {
  // The spec is built for the vertical layout and, for the bar variants,
  // transposed at the end when the measures sit on x.
  const horizontal =
    isHorizontal(chartConfig) &&
    (markType === "grouped_bar" ||
      markType === "stacked_bar" ||
      markType === "stacked_bar_normalized");
  const config = toVerticalSpec(chartConfig);

  const measureField = "Measure";
  const valueField = "value";
  const measureNormalizedField = "Measure_normalized";

  const spec = createMultiLayerBaseSpec();
  const vegaConfig = createConfigWithLegend(config, config.color);

  const measures = config.y?.fields || [];

  const measureDisplayNames: Record<string, string> = {};
  measures.forEach((measure) => {
    measureDisplayNames[measure] = data.fields[measure]?.displayName || measure;
  });

  // Check if comparison mode is enabled
  const hasComparison = data.hasComparison;

  // Build the list of fields to fold
  // In comparison mode, include both current and previous measures
  const fieldsToFold: string[] = [];
  if (hasComparison) {
    measures.forEach((measure) => {
      fieldsToFold.push(measure);
      fieldsToFold.push(measure + ComparisonDeltaPreviousSuffix);
    });
  } else {
    fieldsToFold.push(...measures);
  }

  const transforms: Transform[] = [
    {
      fold: fieldsToFold.map((field) => sanitizeValueForVega(field)),
      as: [measureField, valueField],
    },
  ];

  // Add comparison-specific transforms
  if (hasComparison) {
    // Create a normalized measure name field (without _prev suffix)
    transforms.push({
      calculate: `replace(datum['${measureField}'], '${ComparisonDeltaPreviousSuffix}', '')`,
      as: measureNormalizedField,
    });

    // Create a period field for stacked bar xOffset
    transforms.push({
      calculate: `indexof(datum['${measureField}'], '${ComparisonDeltaPreviousSuffix}') >= 0 ? 'comparison' : 'current'`,
      as: "period",
    });

    // Create a sort order field to ensure current appears before comparison using period
    transforms.push({
      calculate: `datum['period'] === 'comparison' ? 1 : 0`,
      as: SortOrderField,
    });
  }

  spec.transform = transforms;

  // Axis label layout depends on the channel the axis ends up on.
  spec.encoding = {
    x: {
      ...createPositionEncoding(config.x, data, horizontal ? "y" : "x"),
      bandPosition: 0,
    },
  };

  const xField = sanitizeValueForVega(config.x?.field);

  const legend = {
    labelExpr:
      Object.entries(measureDisplayNames)
        .map(([key, value]) => `datum.value === '${key}' ? '${value}' : `)
        .join("") + "datum.value",
  };

  // In comparison mode, use the normalized measure name for coloring
  // so both current and comparison bars have the same color per measure
  const colorField = hasComparison ? measureNormalizedField : measureField;

  const baseColorEncoding = {
    ...createColorEncoding(config.color, data),
    field: colorField,
    title: measureField,
    legend,
  };

  const opacityComparisonEncodingMeasure: NumericMarkPropDef<Field> = {
    condition: [
      {
        test: `indexof(datum['${measureField}'], '${ComparisonDeltaPreviousSuffix}') >= 0`,
        value: 0.4,
      },
    ],
    value: 1,
  };

  const opacityComparisonEncodingPeriod: NumericMarkPropDef<Field> = {
    condition: [
      {
        test: "datum.period === 'comparison'",
        value: 0.4,
      },
    ],
    value: 1,
  };

  if (typeof baseColorEncoding === "object" && "scale" in baseColorEncoding) {
    baseColorEncoding.scale!.domain = measures;
  }

  const baseYEncoding = {
    field: valueField,
    type: "quantitative" as const,
    title: "Value",
    axis: {
      ...(!config.y?.showAxisTitle && { title: null }),
    },
    scale: {
      ...(config.y?.zeroBasedOrigin !== true && { zero: false }),
      ...(config.y?.min !== undefined && { domainMin: config.y.min }),
      ...(config.y?.max !== undefined && { domainMax: config.y.max }),
    },
  };

  const sumYEncoding = {
    aggregate: "sum" as const,
    ...baseYEncoding,
  };

  const stackedYEncoding = {
    ...sumYEncoding,
    stack: "zero" as const,
  };

  const normalizedYEncoding = {
    ...baseYEncoding,
    stack: "normalize" as const,
    scale: {
      zero: false,
    },
    axis: {
      title: null,
      format: ".0%",
    },
  };

  // Build multi-value tooltip for hover rule
  let multiValueTooltipChannel: TooltipValue[] | undefined;
  if (config.x && measures.length > 0) {
    multiValueTooltipChannel = [
      {
        field: xField,
        title: data.fields[config.x.field]?.displayName || config.x.field,
        type: config.x?.type === "value" ? "nominal" : config.x.type,
        ...(config.x.type === "temporal" && { format: "%b %d, %Y %H:%M" }),
      },
    ];

    if (hasComparison) {
      measures.forEach((measure) => {
        // Current period value
        multiValueTooltipChannel!.push({
          field: sanitizeValueForVega(measure),
          title: measureDisplayNames[measure],
          type: "quantitative",
          formatType: sanitizeFieldName(measure),
        });

        // Comparison period value
        multiValueTooltipChannel!.push({
          field: sanitizeValueForVega(measure) + ComparisonDeltaPreviousSuffix,
          title: measureDisplayNames[measure] + ComparisonDeltaPreviousSuffix,
          type: "quantitative",
          formatType: sanitizeFieldName(measure),
        });
      });
    } else {
      measures.forEach((measure) => {
        multiValueTooltipChannel!.push({
          field: sanitizeValueForVega(measure),
          title: measureDisplayNames[measure],
          type: "quantitative",
          formatType: sanitizeFieldName(measure),
        });
      });
    }

    multiValueTooltipChannel = multiValueTooltipChannel.slice(0, 50);
  }

  const hoverRuleLayer = buildHoverRuleLayer({
    xField: config.x?.field,
    defaultTooltip: [],
    multiValueTooltipChannel,
    primaryColor: data.theme.primary,
    isDarkMode: data.isDarkMode,
    pivot:
      xField && measures.length && multiValueTooltipChannel?.length
        ? { field: measureField, value: valueField, groupby: [xField] }
        : undefined,
    isBarMark:
      markType === "stacked_bar" ||
      markType === "stacked_bar_normalized" ||
      markType === "grouped_bar",
  });

  const hoverPointLayer = buildHoverPointOverlay();

  // Data labels. Each row is one measure's value, so the label picks that measure's format.
  // The bar and area variants aggregate the folded rows, which renames `value` to `sum_value`
  // and keeps only the fields their encodings use.
  const showDataLabels = !!config.show_data_labels && measures.length > 0;
  const dataLabels: DataLabelLayer[] = [];
  const temporal = config.x?.type === "temporal";
  const labelText = (valueFieldName: string) =>
    formatOneOfMeasures(
      measures,
      rowValue(colorField),
      rowValue(valueFieldName),
    );
  // Previous-period marks are drawn faded and stay unlabeled.
  const isCurrentPeriodRow = hasComparison
    ? `${rowValue("period")} === 'current'`
    : undefined;
  const barMark = compiledMarkName(BAR_LABEL_LAYER);
  const pointMark = compiledMarkName(POINT_LABEL_LAYER);
  const lineMarks = compiledLineMarkNames(LINE_LABEL_LAYER);

  switch (markType) {
    case "line": {
      const lineLayerEncoding: Partial<Encoding<Field>> = {
        y: baseYEncoding,
        color: baseColorEncoding,
      };

      if (hasComparison) {
        lineLayerEncoding.detail = {
          field: measureField,
          type: "nominal",
        };
        lineLayerEncoding.opacity = opacityComparisonEncodingPeriod;
      }

      const layers: Array<LayerSpec<Field> | UnitSpec<Field>> = [
        {
          encoding: lineLayerEncoding,
          layer: [
            {
              ...(showDataLabels && { name: LINE_LABEL_LAYER }),
              mark: { type: "line", clip: true },
            },
            hoverPointLayer,
            ...(showDataLabels
              ? [labelPointLayer(POINT_LABEL_LAYER, baseColorEncoding)]
              : []),
          ],
        },
        hoverRuleLayer,
      ];
      spec.layer = layers;
      if (showDataLabels) {
        dataLabels.push(
          linePointLabels({
            mark: pointMark,
            text: labelText(valueField),
            test: isCurrentPeriodRow,
            avoidMarks: lineMarks,
            seriesColored: true,
            temporal,
          }),
        );
      }
      break;
    }
    case "stacked_area": {
      const layers: Array<LayerSpec<Field> | UnitSpec<Field>> = [
        {
          encoding: {
            y: stackedYEncoding,
            color: baseColorEncoding,
          },
          layer: [
            { mark: { type: "area", clip: true } },
            {
              ...(showDataLabels && { name: LINE_LABEL_LAYER }),
              mark: { type: "line", opacity: 0.5 },
            },
            hoverPointLayer,
            ...(showDataLabels
              ? [labelPointLayer(POINT_LABEL_LAYER, baseColorEncoding)]
              : []),
          ],
        },
        hoverRuleLayer,
      ];
      if (showDataLabels) {
        // Labels sit inside the bands; see `labelFenceLayers`.
        const ends = drawnXExtent(config.x, measures, data);
        if (ends && config.x) {
          layers.push(
            ...labelFenceLayers(
              config.x.field,
              ends,
              chartBackground(data.isDarkMode),
            ),
          );
        }
        dataLabels.push(
          areaBandLabels({
            mark: pointMark,
            text: labelText(`sum_${valueField}`),
            // The lines trace the edges of the bands, so avoiding them keeps a label inside its band.
            avoidMarks: [
              ...lineMarks,
              ...FENCE_LABEL_LAYERS.map(compiledMarkName),
            ],
            temporal,
            isDarkMode: data.isDarkMode,
          }),
        );
      }
      spec.layer = layers;
      break;
    }
    case "stacked_bar": {
      const stackedBarEncoding: Partial<Encoding<Field>> = {
        y: stackedYEncoding,
        color: baseColorEncoding,
      };

      if (hasComparison) {
        const xOffset: OffsetDef<Field> = {
          field: "period",
          sort: { field: SortOrderField },
        };
        stackedBarEncoding.xOffset = xOffset;
        stackedBarEncoding.opacity = opacityComparisonEncodingPeriod;
      }

      spec.layer = [
        hoverRuleLayer,
        {
          ...(showDataLabels && { name: BAR_LABEL_LAYER }),
          mark: { type: "bar", clip: true, width: { band: 0.9 } },
          encoding: stackedBarEncoding,
        },
      ];
      if (showDataLabels) {
        dataLabels.push(
          barSegmentLabels({
            mark: barMark,
            text: labelText(`sum_${valueField}`),
            test: isCurrentPeriodRow,
          }),
        );
      }
      break;
    }
    case "stacked_bar_normalized": {
      const normalizedBarEncoding: Partial<Encoding<Field>> = {
        y: normalizedYEncoding,
        color: baseColorEncoding,
      };

      if (hasComparison) {
        const xOffset: OffsetDef<Field> = {
          field: "period",
          sort: { field: SortOrderField },
        };
        normalizedBarEncoding.xOffset = xOffset;
        normalizedBarEncoding.opacity = opacityComparisonEncodingPeriod;
      }

      spec.layer = [
        hoverRuleLayer,
        {
          ...(showDataLabels && { name: BAR_LABEL_LAYER }),
          mark: { type: "bar", clip: true, width: { band: 0.9 } },
          encoding: normalizedBarEncoding,
        },
      ];
      if (showDataLabels) {
        dataLabels.push(
          barSegmentLabels({
            mark: barMark,
            // A normalized bar shows shares, so its labels do too.
            text: segmentShare(horizontal),
            test: isCurrentPeriodRow,
          }),
        );
      }
      break;
    }
    case "grouped_bar": {
      const barEncoding: Partial<Encoding<Field>> = {
        y: sumYEncoding,
        color: baseColorEncoding,
      };

      if (hasComparison) {
        const xOffset: OffsetDef<Field> = {
          field: measureField,
          sort: { field: SortOrderField },
        };
        barEncoding.xOffset = xOffset;
        barEncoding.opacity = opacityComparisonEncodingMeasure;
      } else {
        // Normal mode: group by measure only
        const xOffset: OffsetDef<Field> = { field: measureField };
        barEncoding.xOffset = xOffset;
      }

      spec.layer = [
        hoverRuleLayer,
        {
          ...(showDataLabels && { name: BAR_LABEL_LAYER }),
          mark: { type: "bar", clip: true, width: { band: 0.9 } },
          encoding: barEncoding,
        },
      ];
      if (showDataLabels) {
        dataLabels.push(
          barEndLabels({
            mark: barMark,
            text: labelText(`sum_${valueField}`),
            // The bars are grouped by the raw measure name, which carries the
            // previous-period suffix; the period field does not survive the aggregate.
            test: hasComparison
              ? `${rowValue(measureField)} === ${rowValue(measureNormalizedField)}`
              : undefined,
            horizontal,
            temporal,
          }),
        );
      }
      break;
    }
  }

  const result: VisualizationSpec = {
    ...spec,
    ...(vegaConfig && { config: vegaConfig }),
  };

  return withDataLabels(
    horizontal ? transposeCartesianSpec(result) : result,
    dataLabels,
  );
}
