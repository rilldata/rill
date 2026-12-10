import { BaseCanvasComponent } from "@rilldata/web-common/features/canvas/components/BaseCanvasComponent";
import { CANVAS_CHART_CONFIG } from "@rilldata/web-common/features/canvas/components/charts";
import {
  CanvasChartTypeToTDDChartType,
  getLinkStateForTimeDimensionDetail,
} from "@rilldata/web-common/features/canvas/components/charts/util";
import {
  getCommonOptions,
  createComponent,
  getFilterOptions,
} from "@rilldata/web-common/features/canvas/components/util";
import type {
  AllKeys,
  ComponentInputParam,
  InputParams,
} from "@rilldata/web-common/features/canvas/inspector/types";
import type { CanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
import { transformChartSpecToPivotState } from "@rilldata/web-common/features/components/charts/explore-transformer";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import type { TimeAndFilterStore } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { DashboardState_ActivePage } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import type {
  V1Expression,
  V1MetricsViewSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";
import { ephemeralSpecsToDefs } from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import {
  derived,
  get,
  writable,
  type Readable,
  type Writable,
} from "svelte/store";
import { canvasExactRequestNames, chartMeasureNames } from "../exact-measures";
import type {
  ChartDataQuery,
  ChartDomainValues,
  ChartFieldsMap,
  ChartType,
  CommonChartProperties,
  FieldConfig,
} from "../../../components/charts/types";
import {
  rowColFromPath,
  type CanvasEntity,
  type ComponentPath,
} from "../../stores/canvas-entity";
import {
  getItemPropertiesExcept,
  positionKeyPrefix,
  rowsPathOfComponent,
} from "../../layout-util";
import { getTextSizeOption } from "../../text-size";
import type {
  ComponentCommonProperties,
  ComponentFilterProperties,
  ComponentTextProperties,
} from "../types";
import Chart from "./CanvasChart.svelte";

import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

// Base interface for all chart configurations
export type BaseChartConfig = ComponentFilterProperties &
  ComponentCommonProperties &
  ComponentTextProperties &
  CommonChartProperties;

export abstract class BaseChart<
  TConfig extends BaseChartConfig,
> extends BaseCanvasComponent<TConfig> {
  minSize = { width: 4, height: 4 };
  defaultSize = { width: 6, height: 4 };
  resetParams = [];
  componentFilters: V1Expression | undefined;
  type: ChartType;
  chartType: Writable<ChartType>;
  component = Chart;
  // The spec the chart's queries are built from: the YAML spec plus
  // `exact_measures`, the measures to request exactly given the chart's own
  // exact selection (the chart is its own surface). Chart providers are
  // constructed with this store instead of `specStore`.
  querySpecStore: Readable<TConfig>;

  constructor(resource: V1Resource, parent: CanvasEntity, path: ComponentPath) {
    const baseSpec: BaseChartConfig = {
      metrics_view: "",
      title: "",
      description: "",
    };
    super(resource, parent, path, baseSpec as TConfig);

    this.type = (resource.component?.state?.validSpec?.renderer ??
      (parent.allowUnvalidatedSpec
        ? resource.component?.spec?.renderer
        : undefined)) as ChartType;
    this.chartType = writable(this.type);
    this.querySpecStore = derived(
      [this.viewSpecStore, parent.exactMeasures, parent.specStore],
      ([spec]) => this.withExactMeasures(spec),
    );
  }

  private withExactMeasures(spec: TConfig): TConfig {
    const exactMeasures = canvasExactRequestNames(
      chartMeasureNames(
        CANVAS_CHART_CONFIG[this.type]?.component.chartInputParams,
        spec,
      ),
      this.parent.currentExactMeasures(this.id),
    );
    return exactMeasures.length
      ? { ...spec, exact_measures: exactMeasures }
      : spec;
  }

  isValid(spec: TConfig): boolean {
    return typeof spec.metrics_view === "string";
  }

  protected supportsComparison(): boolean {
    return false;
  }

  inputParams(): InputParams<TConfig> {
    return {
      options: {
        metrics_view: { type: "metrics", label: m.canvas_metrics_view_label() },
        // Managed through the measure selectors' create/edit dialog.
        adhoc_measures: {
          type: "adhoc_measures",
          optional: true,
          showInUI: false,
        },
        tooltip: {
          type: "tooltip",
          label: m.canvas_tooltip_label(),
          showInUI: false,
        },
        vl_config: { type: "config", showInUI: false },
        ...this.getChartSpecificOptions(),
        ...getCommonOptions(),
        text_size: getTextSizeOption(),
      },
      filter: getFilterOptions(this.supportsComparison()),
    };
  }

  abstract getChartSpecificOptions(): Record<
    AllKeys<TConfig>,
    ComponentInputParam
  >;

  abstract createChartDataQuery(
    ctx: CanvasStore,
    timeAndFilterStore: Readable<TimeAndFilterStore>,
    visible: Readable<boolean>,
  ): ChartDataQuery;

  abstract chartTitle(fields: ChartFieldsMap): string;

  getChartDomainValues(): ChartDomainValues {
    // Default implementation returns empty metadata
    // Subclasses can override to provide specific metadata
    return {};
  }

  protected getDefaultFieldConfig(): Partial<FieldConfig> {
    return {
      showAxisTitle: true,
      zeroBasedOrigin: true,
      showNull: false,
    };
  }

  getExploreTransformerProperties(): Partial<ExploreState> {
    // The spec as viewers see it, with their field controls applied.
    const spec = get(this.viewSpecStore);

    const timeGrain = get(this.timeAndFilterStore)?.timeGrain;
    const tddLink = getLinkStateForTimeDimensionDetail(spec, this.type);

    const comparisonChartTypes: ChartType[] = [
      "bar_chart",
      "line_chart",
      "stacked_bar",
      "stacked_bar_normalized",
    ];
    const passComparison = comparisonChartTypes.includes(this.type);

    return {
      whereFilter: this.componentFilters,
      ephemeralMeasures: ephemeralSpecsToDefs(spec.adhoc_measures),
      ...(passComparison ? {} : { showTimeComparison: false }),
      activePage: tddLink.canLink
        ? DashboardState_ActivePage.TIME_DIMENSIONAL_DETAIL
        : DashboardState_ActivePage.PIVOT,
      pivot: transformChartSpecToPivotState(spec, timeGrain),
      ...(tddLink.canLink &&
        tddLink.measureName && {
          tdd: {
            expandedMeasureName: tddLink.measureName,
            pinIndex: 0,
            chartType: CanvasChartTypeToTDDChartType[this.type],
          },
        }),
      ...(tddLink.dimensionName && {
        selectedComparisonDimension: tddLink.dimensionName,
      }),
    };
  }

  updateChartType(
    key: ChartType,
    metricsViewSpec: V1MetricsViewSpec | undefined,
  ) {
    if (!this.parent.fileArtifact) return;

    const currentSpec = this.specForChartTypeSwitch(get(this.specStore), key);
    const parentPath = this.pathInYAML.slice(0, -1);

    const parseDocumentStore = this.parent.parsedContent;
    const parsedDocument = get(parseDocumentStore);
    const { updateEditorContent } = this.parent.fileArtifact;

    const newSpecForKey = CANVAS_CHART_CONFIG[key].component.newComponentSpec(
      currentSpec.metrics_view,
      metricsViewSpec,
    );

    const commonProps = this.extractCommonProperties(
      currentSpec,
      this.type,
      key,
    );
    const mergedSpec = {
      ...newSpecForKey,
      ...commonProps,
    };

    const { row, col } = rowColFromPath(this.pathInYAML);
    const newResource = this.parent.createOptimisticResource({
      type: key,
      row,
      column: col,
      metricsViewName: currentSpec.metrics_view,
      metricsViewSpec,
      spec: mergedSpec,
      namePrefix: positionKeyPrefix(rowsPathOfComponent(this.pathInYAML)),
    });

    const newComponent = createComponent(newResource, this.parent, [
      ...parentPath,
      key,
    ] as ComponentPath);

    this.parent.componentsStore.set(newComponent.id, newComponent);
    this.parent.setSelectedComponent(newComponent.id);
    this.parent._rows.refresh();

    // Keep the item's other properties, such as its width and `if` condition
    const itemProperties = getItemPropertiesExcept(
      parsedDocument,
      parentPath,
      this.pathInYAML.at(-1),
    );

    parsedDocument.setIn(parentPath, { [key]: mergedSpec, ...itemProperties });

    updateEditorContent(parsedDocument.toString(), false, true);

    this.chartType.set(key);
  }

  /**
   * The spec that a switch to `targetType` copies its common properties from.
   * Subclasses override it when their spec has layouts the target cannot read.
   */
  protected specForChartTypeSwitch(
    spec: TConfig,
    // eslint-disable-next-line @typescript-eslint/no-unused-vars
    targetType: ChartType,
  ): TConfig {
    return spec;
  }

  private extractCommonProperties(
    spec: TConfig,
    sourceType: ChartType,
    targetType: ChartType,
  ): Partial<BaseChartConfig> {
    const {
      metrics_view,
      adhoc_measures,
      title,
      description,
      vl_config,
      text_size,
      time_filters,
      dimension_filters,
    } = spec;

    const sourceChartParams =
      CANVAS_CHART_CONFIG[sourceType].component.chartInputParams || {};
    const targetChartParams =
      CANVAS_CHART_CONFIG[targetType].component.chartInputParams || {};

    // Check for common keys and type match first. Params without a value in
    // the spec (e.g. UI-only params) are skipped so they never become keys.
    const commonProps = Object.keys(sourceChartParams).filter((key) => {
      const isKeyAndTypeMatch =
        targetChartParams?.[key]?.type === sourceChartParams[key]?.type;
      const isFieldTypeMatch =
        targetChartParams?.[key]?.meta?.chartFieldInput?.type ===
        sourceChartParams[key]?.meta?.chartFieldInput?.type;
      return isKeyAndTypeMatch && isFieldTypeMatch && spec[key] !== undefined;
    });

    const commonPropsObject = commonProps.reduce(
      (acc, key) => {
        acc[key] = spec[key];
        return acc;
      },
      {} as Record<string, unknown>,
    );

    return {
      metrics_view,
      ...(adhoc_measures ? { adhoc_measures } : {}),
      title,
      description,
      vl_config,
      ...(text_size ? { text_size } : {}),
      time_filters,
      dimension_filters,
      ...commonPropsObject,
    };
  }
}
