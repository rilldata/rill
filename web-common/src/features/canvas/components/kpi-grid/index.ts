import {
  ephemeralSpecsToDefs,
  type EphemeralMeasureSpec,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/canvas";
import { BaseCanvasComponent } from "@rilldata/web-common/features/canvas/components/BaseCanvasComponent";
import {
  getCommonOptions,
  getFilterOptions,
} from "@rilldata/web-common/features/canvas/components/util";
import type { InputParams } from "@rilldata/web-common/features/canvas/inspector/types";

import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { DashboardState_ActivePage } from "@rilldata/web-common/proto/gen/rill/ui/v1/dashboard_pb";
import type {
  V1MetricsViewSpec,
  V1Resource,
} from "@rilldata/web-common/runtime-client";
import { get } from "svelte/store";
import type { CanvasEntity, ComponentPath } from "../../stores/canvas-entity";
import { DEFAULT_KPI_SIZE, KPI_SIZES, type KPISize } from "../kpi";
import type {
  CanvasComponentType,
  ComponentCommonProperties,
  ComponentComparisonOptions,
  ComponentFilterProperties,
} from "../types";
import KPIGrid from "./KPIGrid.svelte";

export { default as KPIGrid } from "./KPIGrid.svelte";

import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

export const defaultComparisonOptions: ComponentComparisonOptions[] = [
  "delta",
  "percent_change",
];

// Per-measure comparison target persisted in the canvas YAML. A list (not a
// map) mirrors how per-measure config is expressed elsewhere in canvas. A
// measure listed here ignores the time comparison toggle.
export interface KPIMeasureComparisonSpec {
  measure: string;
  compare_to: string;
}

// Labels of the Size switcher's options.
// They are functions, so each label is read when the inspector opens.
const KPI_SIZE_LABELS: Record<KPISize, () => string> = {
  small: () => m.canvas_size_small_option(),
  medium: () => m.canvas_size_medium_option(),
  large: () => m.canvas_size_large_option(),
  xlarge: () => m.canvas_size_xlarge_option(),
};

export interface KPIGridSpec
  extends ComponentCommonProperties,
    ComponentFilterProperties {
  metrics_view: string;
  measures: string[];
  // Ad-hoc measures derived from existing measures via an arithmetic expression.
  adhoc_measures?: EphemeralMeasureSpec[];
  // Defaults to "bottom"
  sparkline?: "none" | "bottom" | "right";
  // Size preset of the KPI cards. Defaults to "medium"
  size?: KPISize;
  // Defaults to false if undefined;
  hide_time_range?: boolean;
  // Defaults to "delta" and "percent_change"
  comparison?: ComponentComparisonOptions[];
  measure_comparisons?: KPIMeasureComparisonSpec[];
}

export class KPIGridComponent extends BaseCanvasComponent<KPIGridSpec> {
  minSize = { width: 2, height: 2 };
  defaultSize = { width: 6, height: 4 };
  resetParams = ["measures", "adhoc_measures", "measure_comparisons"];
  type: CanvasComponentType = "kpi_grid";
  component = KPIGrid;

  constructor(resource: V1Resource, parent: CanvasEntity, path: ComponentPath) {
    const defaultSpec: KPIGridSpec = {
      metrics_view: "",
      measures: [],
      comparison: defaultComparisonOptions,
    };
    super(resource, parent, path, defaultSpec);
  }

  isValid(spec: KPIGridSpec): boolean {
    return typeof spec.metrics_view === "string";
  }

  getExploreTransformerProperties(): Partial<ExploreState> {
    // The spec as viewers see it, with their field controls applied.
    const spec = get(this.viewSpecStore);
    return {
      visibleMeasures: spec.measures,
      ephemeralMeasures: ephemeralSpecsToDefs(spec.adhoc_measures),
      activePage: DashboardState_ActivePage.DEFAULT,
      allMeasuresVisible: false,
      leaderboardSortByMeasureName: spec.measures[0],
    };
  }

  inputParams(): InputParams<KPIGridSpec> {
    const hasTimeSeries = this.localTimeFilterManager.hasTimeSeries;

    const timeSeriesOptions: InputParams<KPIGridSpec>["options"] = {
      sparkline: {
        type: "sparkline",
        optional: true,
        label: m.canvas_sparkline_label(),
      },
      hide_time_range: {
        type: "boolean",
        optional: true,
        label: m.canvas_time_range_display_label(),
        meta: { invertBoolean: true },
      },
      comparison: {
        type: "comparison_options",
        label: m.canvas_comparison_values_label(),
      },
    };
    const inputParams: InputParams<KPIGridSpec> = {
      options: {
        metrics_view: { type: "metrics", label: m.canvas_metrics_view_label() },
        measures: {
          type: "multi_fields",
          meta: { allowedTypes: ["measure"] },
          label: m.canvas_measures_label(),
        },
        adhoc_measures: {
          type: "adhoc_measures",
          label: m.canvas_ephemeral_measures_label(),
          optional: true,
          // Managed through the measures selector's create/edit dialog.
          showInUI: false,
        },
        ...(hasTimeSeries ? timeSeriesOptions : {}),
        size: {
          type: "switcher_tab",
          optional: true,
          label: m.canvas_size_label(),
          meta: {
            default: DEFAULT_KPI_SIZE,
            omitDefault: true,
            options: KPI_SIZES.map((size) => ({
              label: KPI_SIZE_LABELS[size](),
              value: size,
            })),
          },
        },
        ...getCommonOptions(),
      },
      filter: getFilterOptions(),
    };

    return inputParams;
  }

  static newComponentSpec(
    metricsViewName: string,
    metricsViewSpec: V1MetricsViewSpec | undefined,
  ): KPIGridSpec {
    const measures = metricsViewSpec?.measures || [];
    const measureNames = measures.map((m) => m.name as string).slice(0, 4);
    return {
      metrics_view: metricsViewName,
      measures: measureNames,
      comparison: defaultComparisonOptions,
    };
  }
}
