import type {
  V1CanvasItem,
  V1Resource,
} from "@rilldata/web-common/runtime-client";
import { get, readable, writable, type Writable } from "svelte/store";
import { describe, expect, it, vi } from "vitest";
import { parseDocument } from "yaml";
import { createInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import type { AppliedControl } from "../controls/controls";
import type { CanvasEntity, ComponentPath } from "../stores/canvas-entity";
import type { KPIGridComponent } from "./kpi-grid";
import type { LeaderboardComponent } from "./leaderboard";
import {
  COMPONENT_CLASS_MAP,
  createComponent,
  getComponentInstanceType,
} from "./util";

// The components build their own metrics views provider and time filter manager,
// which would subscribe to runtime queries; stub them with the parts the constructors touch.
vi.mock(
  "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts",
  () => ({
    MetricsViewsProvider: vi.fn(function () {
      return { setMetricsViewNames: vi.fn(), cleanup: vi.fn() };
    }),
  }),
);
vi.mock(
  "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts",
  async (importOriginal) => ({
    ...(await importOriginal<object>()),
    TimeFilterManager: vi.fn(function () {
      return {
        storeSync: { on: vi.fn(() => () => {}), setUrlParams: vi.fn() },
        getTimeControlStore: () => writable({}),
        cleanup: vi.fn(),
      };
    }),
  }),
);

function resource(
  renderer: string,
  rendererProperties: Record<string, unknown> = {},
  params: { name: string; type: string }[] = [],
): V1Resource {
  return {
    component: {
      state: {
        validSpec: { renderer, rendererProperties, params },
      },
    },
  } as V1Resource;
}

const externalItem = {
  component: "standalone",
  definedInCanvas: false,
} as V1CanvasItem;

describe("getComponentInstanceType", () => {
  it("keeps non-chart standalone components on their existing renderer", () => {
    expect(getComponentInstanceType(resource("markdown"), externalItem)).toBe(
      "markdown",
    );
  });

  it("keeps legacy Vega custom charts on the multi-query renderer", () => {
    expect(
      getComponentInstanceType(
        resource("custom_chart", { vega_spec: "{}", metrics_sql: ["a", "b"] }),
        externalItem,
      ),
    ).toBe("custom_chart");
  });

  it("routes Flint custom charts through the component reference wrapper", () => {
    expect(
      getComponentInstanceType(
        resource("custom_chart", { spec: { chartType: "Bar Chart" } }),
        externalItem,
      ),
    ).toBe("component_ref");
  });

  it("routes parameterized custom charts through the component reference wrapper", () => {
    expect(
      getComponentInstanceType(
        resource("custom_chart", { vega_spec: "{}" }, [
          { name: "metrics_view", type: "metrics_view" },
        ]),
        externalItem,
      ),
    ).toBe("component_ref");
  });
});

// A canvas entity with only the state the component constructors touch.
// Every store is a real store: `derived` rejects a falsy input when it is built.
// `controls` holds the viewer controls in effect for every component,
// and `textSize` is the canvas's `text_size`.
function viewerCanvasEntity(
  controls: Writable<AppliedControl[]> = writable([]),
  textSize?: string,
): CanvasEntity {
  const store = () => writable(undefined);
  const localExpressionFilters = {
    setParamForMetricsView: vi.fn(),
  };
  return {
    allowUnvalidatedSpec: false,
    client: {},
    specStore: store(),
    exactMeasures: store(),
    exportMode: writable(false),
    textSize: writable(textSize),
    currentExactMeasures: () => [],
    controls: {
      forPath: () => controls,
      unsetForPath: () => readable([]),
      enabled: readable(true),
    },
    metricsView: {
      getMetricsViewFromName: () => writable({ metricsView: undefined }),
      getTimeDimensionForMetricView: () => readable(undefined),
    },
    dashboardProvider: { yamlConfigProvider: {} },
    timeFilterManager: {},
    expressionFilterManager: {
      createLocalFilterStore: () => localExpressionFilters,
      getExprStoreForMetricsView: () => store(),
    },
  } as unknown as CanvasEntity;
}

describe("createComponent", () => {
  const path: ComponentPath = ["rows", 0, "items", 0, "table"];

  // The runtime clears a component's valid spec when its spec fails validation
  // (a dropped measure, an errored metrics view) but keeps the spec itself, and
  // a viewer is not served that unvalidated spec.
  it.each([
    { renderer: "table" as const, defaults: { metrics_view: "", columns: [] } },
    {
      renderer: "pivot" as const,
      defaults: {
        metrics_view: "",
        measures: [],
        row_dimensions: [],
        col_dimensions: [],
      },
    },
  ])(
    "builds a $renderer whose spec failed validation so it can render its error state",
    ({ renderer, defaults }) => {
      const invalid = {
        meta: { name: { name: "table_1" } },
        component: {
          spec: {
            renderer,
            rendererProperties: { metrics_view: "mv", columns: ["gone"] },
          },
        },
      } as V1Resource;

      const component = createComponent(invalid, viewerCanvasEntity(), path);

      expect(component).toBeInstanceOf(COMPONENT_CLASS_MAP[renderer]);
      expect(component.type).toBe(renderer);
      expect(get(component.specStore)).toEqual(defaults);
      component.destroy();
    },
  );

  it("builds the class of the valid spec's renderer when the YAML names another", () => {
    const changed = {
      meta: { name: { name: "chart_1" } },
      component: {
        state: {
          validSpec: {
            renderer: "bar_chart",
            rendererProperties: { metrics_view: "mv" },
          },
        },
        spec: {
          renderer: "table",
          rendererProperties: { metrics_view: "mv", columns: [] },
        },
      },
    } as V1Resource;

    const component = createComponent(changed, viewerCanvasEntity(), path);

    expect(component).toBeInstanceOf(COMPONENT_CLASS_MAP.bar_chart);
    expect(component.type).toBe("bar_chart");
    component.destroy();
  });

  it("scales a component's text by its own `text_size`, else by the canvas's", () => {
    const table = (text_size?: string) =>
      ({
        meta: { name: { name: "table_1" } },
        component: {
          state: {
            validSpec: {
              renderer: "table",
              rendererProperties: {
                metrics_view: "mv",
                columns: ["country"],
                ...(text_size && { text_size }),
              },
            },
          },
        },
      }) as V1Resource;
    const largeCanvas = viewerCanvasEntity(undefined, "large");

    const inheriting = createComponent(table(), largeCanvas, path);
    const overriding = createComponent(table("small"), largeCanvas, path);
    const standard = createComponent(table(), viewerCanvasEntity(), path);

    expect(get(inheriting.textScale)).toBe(1.25);
    expect(get(overriding.textScale)).toBe(0.875);
    expect(get(standard.textScale)).toBe(1);

    // The canvas's size changing, as when its YAML is edited, reaches the
    // components that follow it and not the one with its own.
    largeCanvas.textSize.set("xlarge");
    expect(get(inheriting.textScale)).toBe(1.5);
    expect(get(overriding.textScale)).toBe(0.875);

    [inheriting, overriding, standard].forEach((c) => c.destroy());
  });
});

describe("components whose measures viewers pick", () => {
  const path: ComponentPath = ["rows", 0, "items", 0, "leaderboard"];

  // The widget's own field picker for its `measures`, with the viewer's pick.
  function picked(...measures: string[]): AppliedControl {
    return {
      control: {
        name: "measures",
        kind: "property",
        target: "measures",
        multiple: true,
        options: ["revenue", "profit"],
      },
      level: "item",
      scope: ["widget"],
      path: ["rows", 0, "items", 0],
      urlKey: "c.widget.measures",
      targetKey: "property:measures",
      values: measures,
    };
  }

  it("sorts a leaderboard by the measure viewers picked, and links to Explore with it", () => {
    const controls = writable<AppliedControl[]>([]);
    const component = createComponent(
      resource("leaderboard", {
        metrics_view: "mv",
        measures: ["revenue"],
        dimensions: ["publisher"],
      }),
      viewerCanvasEntity(controls),
      path,
    ) as unknown as LeaderboardComponent;
    expect(get(component.leaderboardState).leaderboardSortByMeasureName).toBe(
      "revenue",
    );

    controls.set([picked("profit")]);

    // The query now asks for profit, so sorting by revenue would fail.
    expect(get(component.leaderboardState).leaderboardSortByMeasureName).toBe(
      "profit",
    );
    expect(component.getExploreTransformerProperties()).toMatchObject({
      visibleMeasures: ["profit"],
      leaderboardSortByMeasureName: "profit",
      leaderboardMeasureNames: ["profit"],
    });
    // The YAML spec, which the editor writes to, is untouched.
    expect(get(component.specStore).measures).toEqual(["revenue"]);
    component.destroy();
  });

  it("links a KPI grid to Explore with the measure viewers picked", () => {
    const controls = writable<AppliedControl[]>([picked("profit")]);
    const component = createComponent(
      resource("kpi_grid", { metrics_view: "mv", measures: ["revenue"] }),
      viewerCanvasEntity(controls),
      ["rows", 0, "items", 0, "kpi_grid"],
    ) as unknown as KPIGridComponent;

    expect(component.getExploreTransformerProperties()).toMatchObject({
      visibleMeasures: ["profit"],
      leaderboardSortByMeasureName: "profit",
    });
    component.destroy();
  });

  it("keeps the field picker in step with an edit of the widget's measures", async () => {
    const yaml = `rows:
  - items:
      - name: widget
        controls:
          - property: measures
            options: [revenue, profit]
            multiple: true
        kpi_grid:
          metrics_view: mv
          measures: [revenue]
`;
    const parsedContent = writable(parseDocument(yaml));
    const forget = vi.fn();
    const controls = writable<AppliedControl[]>([picked("profit")]);
    const component = createComponent(
      resource("kpi_grid", { metrics_view: "mv", measures: ["revenue"] }),
      {
        ...viewerCanvasEntity(controls),
        parsedContent,
        fileArtifact: {
          updateEditorContent: (content: string) =>
            parsedContent.set(parseDocument(content)),
          saveLocalContent: () => Promise.resolve(true),
        },
        controls: {
          forPath: () => controls,
          unsetForPath: () => readable([]),
          enabled: readable(true),
          forget,
        },
      } as unknown as CanvasEntity,
      ["rows", 0, "items", 0, "kpi_grid"],
    ) as unknown as KPIGridComponent;
    const widget = () =>
      (
        get(parsedContent).toJSON() as {
          rows: {
            items: {
              controls: { options: string[] }[];
              kpi_grid: { measures: string[] };
            }[];
          }[];
        }
      ).rows[0].items[0];

    // An edit that leaves the measures alone keeps the viewer's pick.
    await component.updateProperty("comparison", ["delta"]);
    expect(forget).toHaveBeenLastCalledWith([]);

    await component.updateProperty("measures", ["revenue", "margin"]);
    expect(widget().kpi_grid.measures).toEqual(["revenue", "margin"]);
    // Viewers start from what the widget shows, so the control offers it.
    expect(widget().controls[0].options).toEqual([
      "revenue",
      "profit",
      "margin",
    ]);
    // What a viewer picked before the edit would hide the new default.
    expect(forget).toHaveBeenLastCalledWith(["c.widget.measures"]);
    component.destroy();
  });
});

describe("click to filter", () => {
  const domainControl: AppliedControl = {
    control: {
      name: "domain",
      kind: "filter",
      target: "domain",
      multiple: true,
    },
    level: "container",
    scope: ["story"],
    path: ["rows", 0],
    urlKey: "c.story.domain",
    targetKey: "filter:domain",
    values: null,
    filter: {
      expr: createInExpression("domain", ["msn.com"]),
      inList: false,
    },
  };

  function widget(controls: AppliedControl[]) {
    const set = vi.fn();
    const filterBar = vi.fn();
    const entity = viewerCanvasEntity(writable(controls));
    const component = createComponent(
      resource("leaderboard", {
        metrics_view: "mv",
        measures: ["revenue"],
        dimensions: ["domain"],
      }),
      {
        ...entity,
        controls: {
          ...entity.controls,
          set,
          stateOf: (c: AppliedControl) => ({
            values: c.values,
            filter: c.filter,
          }),
        },
        expressionFilterManager: {
          ...entity.expressionFilterManager,
          dimensionFilterAction: filterBar,
        },
      } as unknown as CanvasEntity,
      ["rows", 0, "rows", 0, "items", 0, "leaderboard"],
    ) as unknown as LeaderboardComponent;
    return { component, set, filterBar };
  }

  it("changes the filter control in effect on the dimension, not the filter bar", () => {
    const { component, set, filterBar } = widget([domainControl]);
    component.dimensionFilterAction("domain", (manager) =>
      manager.toggleValue("yahoo.com", false),
    );
    expect(filterBar).not.toHaveBeenCalled();
    expect(set).toHaveBeenCalledWith(domainControl, {
      values: null,
      filter: {
        expr: createInExpression("domain", ["msn.com", "yahoo.com"]),
        inList: false,
      },
    });

    // Clicking the last value again clears the control.
    set.mockClear();
    const { component: one, set: setOne } = widget([
      {
        ...domainControl,
        filter: {
          expr: createInExpression("domain", ["yahoo.com"]),
          inList: false,
        },
      },
    ]);
    one.dimensionFilterAction("domain", (manager) =>
      manager.toggleValue("yahoo.com", false),
    );
    expect(setOne).toHaveBeenCalledWith(expect.anything(), {
      values: null,
      filter: undefined,
    });
    component.destroy();
    one.destroy();
  });

  it("changes the widget's own control, from the container's filter while its own isn't set", () => {
    const own: AppliedControl = {
      ...domainControl,
      level: "item",
      scope: ["leaderboard"],
      urlKey: "c.leaderboard.domain",
      filter: undefined,
    };
    const { component, set } = widget([own, domainControl]);
    component.dimensionFilterAction("domain", (manager) =>
      manager.toggleValue("yahoo.com", false),
    );
    expect(set).toHaveBeenCalledWith(own, {
      values: null,
      filter: {
        expr: createInExpression("domain", ["msn.com", "yahoo.com"]),
        inList: false,
      },
    });
    component.destroy();
  });

  it("ignores a value outside the control's options, which would empty the widget", () => {
    const { component, set } = widget([
      {
        ...domainControl,
        control: { ...domainControl.control, options: ["msn.com"] },
        filter: undefined,
      },
    ]);
    component.dimensionFilterAction("domain", (manager) =>
      manager.toggleValue("yahoo.com", false),
    );
    expect(set).not.toHaveBeenCalled();
    component.dimensionFilterAction("domain", (manager) =>
      manager.toggleValue("msn.com", false),
    );
    expect(set).toHaveBeenCalledTimes(1);
    component.destroy();
  });

  it("changes the filter bar for a dimension no control owns", () => {
    const { component, set, filterBar } = widget([domainControl]);
    const toggle = (manager: {
      toggleValue: (v: string, e: boolean) => void;
    }) => manager.toggleValue("Acme", false);
    component.dimensionFilterAction("publisher", toggle, "leaderboard");
    expect(set).not.toHaveBeenCalled();
    expect(filterBar).toHaveBeenCalledWith("publisher", toggle, "leaderboard");
    component.destroy();
  });
});
