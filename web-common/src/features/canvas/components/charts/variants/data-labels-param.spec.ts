// The component registry has to load first: it and the chart variants import each other.
import "@rilldata/web-common/features/canvas/components/util";
import {
  MetricsViewSpecDimensionType,
  type V1MetricsViewSpec,
} from "@rilldata/web-common/runtime-client";
import { describe, expect, it } from "vitest";
import { CartesianChartComponent } from "./CartesianChart";
import { ComboChartComponent } from "./ComboChart";
import { HeatmapChartComponent } from "./HeatmapChart";

const metricsView: V1MetricsViewSpec = {
  timeDimension: "created_at",
  measures: [{ name: "revenue" }, { name: "orders" }],
  dimensions: [
    {
      name: "country",
      type: MetricsViewSpecDimensionType.DIMENSION_TYPE_CATEGORICAL,
    },
    {
      name: "channel",
      type: MetricsViewSpecDimensionType.DIMENSION_TYPE_CATEGORICAL,
    },
  ],
};

describe("data labels on charts added in the visual editor", () => {
  it("are off until the author turns them on", () => {
    // One spec serves every cartesian type: bar, line, area and the stacked bars.
    for (const component of [
      CartesianChartComponent,
      ComboChartComponent,
      HeatmapChartComponent,
    ]) {
      expect(
        component.newComponentSpec("sales", metricsView),
      ).not.toHaveProperty("show_data_labels");
    }
  });

  it("can be switched per chart in the inspector", () => {
    for (const component of [CartesianChartComponent, ComboChartComponent]) {
      expect(component.chartInputParams.show_data_labels).toMatchObject({
        type: "boolean",
      });
    }
  });
});
