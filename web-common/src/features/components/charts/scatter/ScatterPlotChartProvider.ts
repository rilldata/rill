import type { EphemeralMeasureSpec } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import type {
  ChartDataQuery,
  ChartDomainValues,
  ChartFieldsMap,
  FieldConfig,
} from "@rilldata/web-common/features/components/charts/types";
import { isFieldConfig } from "@rilldata/web-common/features/components/charts/util";
import { mergeFilters } from "@rilldata/web-common/features/dashboards/pivot/pivot-merge-filters";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import type {
  V1Expression,
  V1MetricsViewAggregationDimension,
  V1MetricsViewAggregationMeasure,
} from "@rilldata/web-common/runtime-client";
import { getQueryServiceMetricsViewAggregationQueryOptions } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { createQuery, keepPreviousData } from "@tanstack/svelte-query";
import {
  derived,
  get,
  readable,
  writable,
  type Readable,
  type Writable,
} from "svelte/store";
import {
  canQueryWithTimeRange,
  combineChartDataQuery,
  getFilterWithNullHandling,
} from "../query-util";
import { withEphemeralMeasures } from "../ephemeral-measures";
import { NewestQuery } from "../newest-query";

export type ScatterPlotChartSpec = {
  metrics_view: string;
  // Ad-hoc measures derived from existing measures via an arithmetic
  // expression; measure fields may name them.
  adhoc_measures?: EphemeralMeasureSpec[];
  x?: FieldConfig<"quantitative" | "time">;
  y?: FieldConfig<"quantitative" | "time">;
  dimension?: FieldConfig<"nominal">;
  size?: FieldConfig<"quantitative">;
  color?: FieldConfig<"nominal"> | string;
};

const DEFAULT_SPLIT_LIMIT = 10;

export class ScatterPlotChartProvider {
  private spec: Readable<ScatterPlotChartSpec>;
  defaultSplitLimit = DEFAULT_SPLIT_LIMIT;

  customColorValues: string[] = [];

  combinedWhere: Writable<V1Expression | undefined> = writable(undefined);
  private readonly newestQuery = new NewestQuery();

  constructor(spec: Readable<ScatterPlotChartSpec>) {
    this.spec = spec;
  }

  createChartDataQuery(
    client: RuntimeClient,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
    visible?: Readable<boolean>,
  ): ChartDataQuery {
    const visibleStore = visible ?? readable(true);
    const config = get(this.spec);
    const isNewest = this.newestQuery.next();

    let measures: V1MetricsViewAggregationMeasure[] = [];
    const dimensions: V1MetricsViewAggregationDimension[] = [];

    if (config.x?.field) {
      if (config.x.type === "quantitative") {
        measures.push({ name: config.x.field });
      } else if (config.x.type === "temporal") {
        dimensions.push({ name: config.x.field });
      }
    }

    if (config.y?.field) {
      if (config.y.type === "quantitative") {
        measures.push({ name: config.y.field });
      } else if (config.y.type === "temporal") {
        dimensions.push({ name: config.y.field });
      }
    }

    if (config.size?.type === "quantitative" && config.size?.field) {
      measures.push({ name: config.size.field });
    }
    measures = withEphemeralMeasures(config, measures);

    if (config.dimension?.type === "nominal" && config.dimension?.field) {
      dimensions.push({ name: config.dimension.field });
    }

    let hasColorDimension = false;
    let colorDimensionName = "";
    let colorLimit: number | undefined;

    if (isFieldConfig(config.color) && config.color?.field) {
      colorDimensionName = config.color.field;
      colorLimit = config.color.limit ?? this.defaultSplitLimit;
      dimensions.push({ name: colorDimensionName });
      hasColorDimension = true;
    }

    const hasTemporalDimension =
      config.x?.type === "temporal" || config.y?.type === "temporal";

    const topNColorQueryOptionsStore = derived(
      [timeAndFilterStore, visibleStore],
      ([$timeAndFilterStore, $visible]) => {
        const { timeRange, where, hasTimeSeries } = $timeAndFilterStore;
        const enabled =
          $visible &&
          canQueryWithTimeRange(
            hasTimeSeries,
            timeRange,
            hasTemporalDimension,
          ) &&
          hasColorDimension &&
          !!colorDimensionName &&
          !!colorLimit;

        const topNWhere = getFilterWithNullHandling(
          where,
          isFieldConfig(config.color) ? config.color : undefined,
        );

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions: [{ name: colorDimensionName }],
            sort: config?.y?.field
              ? [{ name: config.y.field, desc: true }]
              : undefined,
            where: topNWhere,
            timeRange,
            limit: colorLimit?.toString(),
          },
          {
            query: {
              enabled,
            },
          },
        );
      },
    );

    const topNColorQuery = createQuery(topNColorQueryOptionsStore);

    const queryOptionsStore = derived(
      [timeAndFilterStore, topNColorQuery, visibleStore],
      ([$timeAndFilterStore, $topNColorQuery, $visible]) => {
        const { timeRange, where, timeGrain, hasTimeSeries } =
          $timeAndFilterStore;
        const topNColorData = $topNColorQuery?.data?.data;
        const enabled =
          $visible &&
          canQueryWithTimeRange(
            hasTimeSeries,
            timeRange,
            hasTemporalDimension,
          ) &&
          !!measures?.length &&
          !!dimensions?.length &&
          (hasColorDimension && colorDimensionName && colorLimit
            ? topNColorData !== undefined
            : true);

        let combinedWhere: V1Expression | undefined = getFilterWithNullHandling(
          where,
          config.dimension,
        );

        const topColorValues =
          topNColorData?.length && colorDimensionName
            ? topNColorData.map((d) => d[colorDimensionName] as string)
            : [];
        // Published once known: right away without a color field, and when the top values
        // arrive, even if there are none.
        const topNColorPending =
          hasColorDimension &&
          !!colorDimensionName &&
          !!colorLimit &&
          topNColorData === undefined;
        if (!topNColorPending && isNewest()) {
          this.customColorValues = topColorValues;
        }
        if (topColorValues.length > 0) {
          const filterForTopColorValues = createInExpression(
            colorDimensionName,
            topColorValues,
          );
          combinedWhere = mergeFilters(combinedWhere, filterForTopColorValues);
        }

        let finalDimensions = dimensions;
        if (timeGrain && hasTemporalDimension) {
          finalDimensions = dimensions.map((d) => {
            if (
              (config.x?.type === "temporal" && d.name === config.x.field) ||
              (config.y?.type === "temporal" && d.name === config.y.field)
            ) {
              return { ...d, timeGrain };
            }
            return d;
          });
        }

        if (isNewest()) this.combinedWhere.set(combinedWhere);

        return getQueryServiceMetricsViewAggregationQueryOptions(
          client,
          {
            metricsView: config.metrics_view,
            measures,
            dimensions: finalDimensions,
            where: combinedWhere,
            timeRange,
            fillMissing: hasTemporalDimension,
            limit: "9999",
          },
          {
            query: {
              enabled,
              placeholderData: keepPreviousData,
            },
          },
        );
      },
    );

    return combineChartDataQuery(
      createQuery(queryOptionsStore),
      [topNColorQuery],
      visibleStore,
    );
  }

  getChartDomainValues(): ChartDomainValues {
    const config = get(this.spec);
    const result: Record<string, string[] | undefined> = {};

    if (isFieldConfig(config.color)) {
      result[config.color.field] =
        this.customColorValues.length > 0
          ? [...this.customColorValues]
          : undefined;
    }

    return result;
  }

  chartTitle(fields: ChartFieldsMap): string {
    const config = get(this.spec);

    const { x, y, dimension, color, size } = config;
    const xLabel = x?.field ? fields[x.field]?.displayName || x.field : "";
    const yLabel = y?.field ? fields[y.field]?.displayName || y.field : "";

    const colorLabel =
      isFieldConfig(color) && color?.field
        ? fields[color.field]?.displayName || color.field
        : "";
    const sizeLabel =
      isFieldConfig(size) && size?.field
        ? fields[size.field]?.displayName || size.field
        : "";

    const dimensionLabel =
      isFieldConfig(dimension) && dimension?.field
        ? fields[dimension.field]?.displayName || dimension.field
        : "";

    let title = `${xLabel} vs ${yLabel}`;

    if (dimensionLabel) {
      title += ` for ${dimensionLabel}`;
    }

    if (colorLabel) {
      title += ` split by ${colorLabel}`;
    }

    if (sizeLabel) {
      title += ` sized by ${sizeLabel}`;
    }

    return title;
  }
}
