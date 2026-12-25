import { afterEach, describe, expect, it } from "vitest";
import {
  transitionDimensionEncodings,
  transitionMeasureEncodings,
} from "@visactor/vbi";
import type { VSeed } from "@visactor/vseed";
import {
  getFeaturedVbiChartTypes,
  getVbiChartCatalog,
  isChartTypeCompatibleWithFields,
} from "./chart-catalog";
import {
  compileVbiQueryToDuckDBSql,
  createInMemoryVbiContext,
  type InMemoryVbiContext,
} from "./connector";
import { createDefaultVbiDSLFromRows } from "./dsl";
import { buildVbiRenderSpec, resolveRendererKind } from "./render";

const AUCTION_ROWS = [
  {
    month: "2026-01",
    region: "North America",
    channel: "Search",
    revenue: 120000,
    impressions: 900000,
  },
  {
    month: "2026-01",
    region: "Europe",
    channel: "Social",
    revenue: 85000,
    impressions: 640000,
  },
  {
    month: "2026-02",
    region: "North America",
    channel: "Search",
    revenue: 145000,
    impressions: 1050000,
  },
  {
    month: "2026-02",
    region: "Europe",
    channel: "Social",
    revenue: 92000,
    impressions: 710000,
  },
];

describe("VBI DuckDB SQL compiler, InMemoryQueryAdapter, transitions, and VSeed spec building", () => {
  const activeContexts: InMemoryVbiContext[] = [];

  afterEach(async () => {
    while (activeContexts.length > 0) {
      const ctx = activeContexts.pop();
      if (ctx) await ctx.dispose();
    }
  });

  it("compiles nested AND/OR WHERE + HAVING into parameterized DuckDB SQL via @visactor/vquery", () => {
    const ctx = createInMemoryVbiContext({ rows: AUCTION_ROWS });
    activeContexts.push(ctx);

    const dsl = createDefaultVbiDSLFromRows(AUCTION_ROWS, {
      connectorId: ctx.connectorId,
      chartType: "columnParallel",
    });
    const builder = ctx.createBuilder(dsl);
    builder.whereFilter.add("region", (node) => {
      node.setOperator("in").setValue(["North America", "Europe"]);
    });
    builder.whereFilter.addGroup("or", (group) => {
      group.add("channel", (n) => n.setOperator("=").setValue("Search"));
      group.add("revenue", (n) => n.setOperator(">=").setValue(100000));
    });
    builder.havingFilter.add("revenue", (node) => {
      node.setAggregate({ func: "sum" }).setOperator(">=").setValue(90000);
    });

    const compiled = compileVbiQueryToDuckDBSql(builder, {
      table: "ad_bids_metrics",
      columns: ctx.getSchema(),
    });

    expect(compiled.sql.toLowerCase()).toContain("select");
    expect(compiled.sql).toContain("ad_bids_metrics");
    expect(compiled.sql.toLowerCase()).toContain("group by");
    expect(compiled.sql.toLowerCase()).toContain("where");
    expect(compiled.sql.toLowerCase()).toContain("having");
    expect(compiled.sql.toLowerCase()).toContain(" or ");
    expect(compiled.parameters).toContain("North America");
    expect(compiled.parameters).toContain("Search");
    expect(compiled.parameters).toContain(90000);
  });

  it("executes in-memory VQuery aggregations and builds valid VChart & PivotTable VSeed specs", async () => {
    const ctx = createInMemoryVbiContext({ rows: AUCTION_ROWS });
    activeContexts.push(ctx);

    const dsl = createDefaultVbiDSLFromRows(AUCTION_ROWS, {
      connectorId: ctx.connectorId,
      chartType: "columnParallel",
    });
    const builder = ctx.createBuilder(dsl);

    // 1) Cartesian Column chart -> VChart Canvas spec
    const columnSeed = (await builder.buildVSeed()) as VSeed;
    expect(resolveRendererKind(columnSeed)).toBe("chart");
    expect(Array.isArray(columnSeed.dataset)).toBe(true);
    expect(columnSeed.dataset.length).toBeGreaterThan(0);

    const lightSpec = buildVbiRenderSpec(columnSeed, {
      themeMode: "light",
      reducedMotion: true,
    });
    expect(lightSpec.kind).toBe("chart");
    expect(lightSpec.spec).toBeDefined();

    const darkSpec = buildVbiRenderSpec(columnSeed, {
      themeMode: "dark",
      reducedMotion: true,
    });
    expect(darkSpec.kind).toBe("chart");
    expect(darkSpec.seed.theme).toBe("dark");

    // 2) Switch to PivotTable via ChartTypeBuilder -> VTable Canvas spec
    builder.chartType.changeChartType("pivotTable");
    const pivotSeed = (await builder.buildVSeed()) as VSeed;
    expect(resolveRendererKind(pivotSeed)).toBe("pivotTable");

    const pivotRender = buildVbiRenderSpec(pivotSeed, {
      themeMode: "dark",
    });
    expect(pivotRender.kind).toBe("pivotTable");
    expect(pivotRender.spec).toBeDefined();

    // 3) Switch to Flat Table -> VTable ListTable spec
    builder.chartType.changeChartType("table");
    const tableSeed = (await builder.buildVSeed()) as VSeed;
    expect(resolveRendererKind(tableSeed)).toBe("list");
  });

  it("preserves encoding semantics across chart transitions and supports Yjs Undo/Redo", () => {
    const ctx = createInMemoryVbiContext({ rows: AUCTION_ROWS });
    activeContexts.push(ctx);

    const dsl = createDefaultVbiDSLFromRows(AUCTION_ROWS, {
      connectorId: ctx.connectorId,
      chartType: "columnParallel",
    });
    const builder = ctx.createBuilder(dsl);

    expect(builder.undoManager.canUndo()).toBe(false);

    // Transition vertical column -> horizontal bar (swaps xAxis/yAxis)
    const dimTransition = transitionDimensionEncodings(
      "columnParallel",
      "bar",
      [
        { id: "d1", encoding: "xAxis" },
        { id: "d2", encoding: "color" },
      ],
    );
    const measureTransition = transitionMeasureEncodings(
      "columnParallel",
      "bar",
      [{ id: "m1", encoding: "yAxis" }],
    );
    expect(dimTransition[0]).toBe("yAxis");
    expect(measureTransition[0]).toBe("xAxis");

    // Mutate via builder and verify Yjs UndoManager
    builder.chartType.changeChartType("dualAxis");
    expect(builder.chartType.getChartType()).toBe("dualAxis");
    expect(builder.undoManager.canUndo()).toBe(true);

    builder.chartType.changeChartType("pivotTable");
    expect(builder.chartType.getChartType()).toBe("pivotTable");

    expect(builder.undoManager.undo()).toBe(true);
    expect(builder.chartType.getChartType()).toBe("dualAxis");

    expect(builder.undoManager.undo()).toBe(true);
    expect(builder.chartType.getChartType()).toBe("columnParallel");

    expect(builder.undoManager.canRedo()).toBe(true);
    expect(builder.undoManager.redo()).toBe(true);
    expect(builder.chartType.getChartType()).toBe("dualAxis");
  });

  it("exposes all 36 VBI chart types and checks field channel compatibility", () => {
    const catalog = getVbiChartCatalog();
    expect(catalog.length).toBeGreaterThanOrEqual(36);
    expect(getFeaturedVbiChartTypes().length).toBeGreaterThanOrEqual(10);

    const dualAxisOk = isChartTypeCompatibleWithFields({
      fromChartType: "columnParallel",
      targetChartType: "dualAxis",
      dimensions: [{ id: "d1", encoding: "xAxis" }],
      measures: [
        { id: "m1", encoding: "yAxis" },
        { id: "m2", encoding: "yAxis" },
      ],
    });
    expect(dualAxisOk.compatible).toBe(true);

    const dualAxisMissing = isChartTypeCompatibleWithFields({
      fromChartType: "columnParallel",
      targetChartType: "dualAxis",
      dimensions: [{ id: "d1", encoding: "xAxis" }],
      measures: [{ id: "m1", encoding: "yAxis" }],
    });
    expect(dualAxisMissing.compatible).toBe(false);
    expect(dualAxisMissing.missingMeasures).toContain("secondaryYAxis");
  });
});
