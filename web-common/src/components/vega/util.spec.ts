import { describe, expect, it } from "vitest";
import { parseExpression } from "vega-expression";
import * as vega from "vega";
import { compile, type TopLevelSpec } from "vega-lite";
import {
  escapeVegaLiteTitles,
  sanitizeFieldName,
  vegaLiteDefaultTitle,
} from "./util";

describe("sanitizeFieldName", () => {
  it("keeps simple field names readable", () => {
    expect(sanitizeFieldName("total_sales")).toBe("rill_total_sales");
  });

  it("returns a valid Vega expression function name for measure names with operators", () => {
    const measureNames: [string, string][] = [
      ["Total Sample Revenue", "rill_Total_u20_Sample_u20_Revenue"],
      ["Sample Rate* Lift", "rill_Sample_u20_Rate_u2a__u20_Lift"],
      [
        "Share(%) | Variant A",
        "rill_Share_u28__u25__u29__u20__u7c__u20_Variant_u20_A",
      ],
      [
        "Share(%) | Baseline",
        "rill_Share_u28__u25__u29__u20__u7c__u20_Baseline",
      ],
      [
        "Avg Sample Value | Variant A",
        "rill_Avg_u20_Sample_u20_Value_u20__u7c__u20_Variant_u20_A",
      ],
      [
        "Avg Sample Value | Baseline",
        "rill_Avg_u20_Sample_u20_Value_u20__u7c__u20_Baseline",
      ],
      [
        "Success Rate | Variant A",
        "rill_Success_u20_Rate_u20__u7c__u20_Variant_u20_A",
      ],
      [
        "Success Rate | Baseline",
        "rill_Success_u20_Rate_u20__u7c__u20_Baseline",
      ],
      ["Success Rate | Delta", "rill_Success_u20_Rate_u20__u7c__u20_Delta"],
    ];

    for (const [measureName, expectedFormatType] of measureNames) {
      const formatType = sanitizeFieldName(measureName);

      expect(formatType).toBe(expectedFormatType);
      expect(() => parseExpression(`${formatType}(datum.value)`)).not.toThrow();
    }
  });
});

describe("escapeVegaLiteTitles", () => {
  const title = `C:\\new "share"\nline`;
  const escaped = `C:\\\\new "share"\\nline`;

  it("escapes tooltip titles in every layer", () => {
    const spec = {
      encoding: {
        tooltip: [{ field: "a", title }, { field: "b" }],
      },
      layer: [
        { encoding: { tooltip: { field: "c", title: [title, "plain"] } } },
        { mark: { type: "bar", tooltip: { content: "data" } } },
      ],
    };

    expect(escapeVegaLiteTitles(spec)).toEqual({
      encoding: {
        tooltip: [{ field: "a", title: escaped }, { field: "b" }],
      },
      layer: [
        { encoding: { tooltip: { field: "c", title: [escaped, "plain"] } } },
        { mark: { type: "bar", tooltip: { content: "data" } } },
      ],
    });
  });

  it("escapes channel titles and keeps the original on the axis, legend or header", () => {
    // Vega-Lite also quotes these titles in automatic tooltips and ARIA descriptions.
    const spec = {
      encoding: {
        x: { field: "a", title },
        y: { field: "b", title, axis: { title: null } },
        color: { field: "c", title, legend: { orient: "top" } },
        row: { field: "d", title },
        size: { field: "e", title: "Plain title" },
        x2: { field: "f", title },
      },
    };

    expect(escapeVegaLiteTitles(spec).encoding).toEqual({
      x: { field: "a", title: escaped, axis: { title } },
      y: { field: "b", title: escaped, axis: { title: null } },
      color: {
        field: "c",
        title: escaped,
        legend: { orient: "top", title },
      },
      row: { field: "d", title: escaped, header: { title } },
      size: { field: "e", title: "Plain title" },
      x2: { field: "f", title: escaped },
    });
  });

  it("leaves an untitled channel to Vega-Lite when its default title survives quoting", () => {
    // Authors escape dots to read flat columns; `\.` is a harmless escape in Vega-Lite's keys.
    const spec = {
      mark: { type: "bar", tooltip: true },
      encoding: {
        x: { field: "order\\.date", timeUnit: "yearmonth", type: "ordinal" },
        y: { field: "revenue\\.usd", aggregate: "sum", type: "quantitative" },
      },
    } as const;
    const axisTitles = (input: unknown) =>
      (compile(input as TopLevelSpec).spec.axes ?? [])
        .map((axis) => axis.title)
        .filter(Boolean);

    expect(escapeVegaLiteTitles(spec).encoding).toEqual(spec.encoding);
    expect(axisTitles(escapeVegaLiteTitles(spec))).toEqual(axisTitles(spec));
    expect(axisTitles(spec)).toEqual([
      "order\\.date (year-month)",
      "Sum of revenue\\.usd",
    ]);
  });

  it("gives an untitled channel Vega-Lite's default title, escaped, when quoting would break it", async () => {
    const spec = {
      data: { values: [{ "revenue\nusd": 3, 'q"': "East" }] },
      mark: { type: "bar", tooltip: true },
      encoding: {
        y: { field: "revenue\nusd", aggregate: "sum", type: "quantitative" },
        // The field path `q\"` names the column `q"`; Vega-Lite's default title is the path.
        x: { field: 'q\\"', type: "nominal" },
      },
    };

    const escaped = escapeVegaLiteTitles(spec);
    expect(escaped.encoding.y).toEqual({
      ...spec.encoding.y,
      title: "Sum of revenue\\nusd",
      axis: { title: "Sum of revenue\nusd" },
    });
    expect(escaped.encoding.x).toEqual({
      ...spec.encoding.x,
      title: 'q\\\\"',
      axis: { title: 'q\\"' },
    });

    const view = new vega.View(
      vega.parse(compile(escaped as TopLevelSpec).spec),
      { renderer: "none" },
    );
    await view.runAsync();
    const keys = new Set<string>();
    const visit = (node: Record<string, unknown>) => {
      if (node.tooltip && typeof node.tooltip === "object") {
        Object.keys(node.tooltip).forEach((key) => keys.add(key));
      }
      for (const child of (node.items as Record<string, unknown>[]) ?? []) {
        visit(child);
      }
    };
    visit(
      (view.scenegraph() as unknown as { root: Record<string, unknown> }).root,
    );
    expect([...keys].sort()).toEqual(["Sum of revenue\nusd", 'q\\"']);
  });

  it.each<[Parameters<typeof vegaLiteDefaultTitle>[0]]>([
    [{ field: "a", aggregate: "count" }],
    [{ field: "a", aggregate: "mean" }],
    [{ field: "a", aggregate: { argmax: "b" } }],
    [{ field: "a", bin: true }],
    [{ field: "a", bin: { maxbins: 5 } }],
    [{ field: "a", timeUnit: "yearmonth" }],
    [{ field: "a", timeUnit: "utcyearmonthdate" }],
    [{ field: "a", timeUnit: "dayofyear" }],
    [{ field: "a", timeUnit: "hoursminutessecondsmilliseconds" }],
    [{ field: "a", timeUnit: { unit: "yearquarter" } }],
    [{ field: "a" }],
  ])("matches the default title Vega-Lite gives %j", (def) => {
    const type = def.timeUnit
      ? "temporal"
      : def.aggregate || def.bin
        ? "quantitative"
        : "nominal";
    const compiled = compile({
      data: { values: [] },
      mark: "point",
      encoding: { x: { ...def, type } },
    } as TopLevelSpec).spec;
    const title = compiled.axes?.find((axis) => axis.title)?.title;
    expect(vegaLiteDefaultTitle(def)).toBe(title);
  });

  it("returns a copy and shares inline data", () => {
    const values = [{ title: "\\" }];
    const tooltip = [{ field: "a", title: "\\" }];
    const spec = { data: { values }, encoding: { tooltip } };

    const result = escapeVegaLiteTitles(spec);
    expect(result.data.values).toBe(values);
    expect(result.encoding.tooltip[0].title).toBe("\\\\");
    expect(tooltip[0].title).toBe("\\");
  });

  it("evaluates to the original title once Vega-Lite quotes it", () => {
    // Vega-Lite writes each title as `"<title>"` with only `"` escaped (compile/mark/encode/tooltip.ts).
    const key = escapeVegaLiteTitles({ tooltip: { title } }).tooltip.title;
    const literal = `"${key.replaceAll('"', '\\"')}"`;
    expect(parseExpression(literal)).toMatchObject({ value: title });
  });
});
