import {
  escapeVegaLiteTitles,
  sanitizeFieldName,
  sanitizeValueForVega,
} from "@rilldata/web-common/components/vega/util";
import { TEST_GENERATORS } from "flint-chart/test-data";
import * as vega from "vega";
import { expressionInterpreter } from "vega-interpreter";
import { compile } from "vega-lite";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { stubCanvasContext } from "../../components/charts/cartesian/test-fixtures";
import gallery from "../examples/flint-charts-index.json";
import { compileFlintSpec, type FlintChartSpec } from "./compile";
import { FieldAliases } from "./field-aliases";
import type { FlintFields, FlintSemanticType } from "./semantic-types";

/**
 * Flint writes field names into Vega expressions as `datum.<name>`, `datum['<name>']` or
 * `datum[<JSON>]`, and Vega-Lite turns titles into tooltip keys and ARIA descriptions.
 * Field names come from metrics views and custom SQL, so every chart type in the gallery is compiled
 * from Flint's own examples with each field renamed to text that breaks out of one of those forms,
 * then run in Vega. The chart must compute exactly what it computes with the plain names.
 *
 * Names with `.`, `[` or `]` are left out: Flint hands names to Vega-Lite as field paths,
 * which read those characters as nested access (an existing limitation, not an injection).
 */
const HOSTILE_NAMES: Record<string, (name: string) => string> = {
  "an unquoted call": (name) => `${name} + length(sequence(0, 3))`,
  "a single quote": (name) => `${name}' + length(sequence(0, 3)) + '${name}`,
  "a backslash before a double quote": (name) =>
    `${name} \\" + length(sequence(0, 3)) + "`,
  "a line break": (name) => `${name}\nnext`,
};

type FlintExample = {
  chartType: string;
  data: Record<string, unknown>[];
  metadata: Record<string, { type: string; semanticType: string }>;
  encodingMap: Record<string, { fieldID: string } | { fieldID: string }[]>;
  chartProperties?: Record<string, unknown>;
};

/** One of Flint's examples per gallery chart type, plus the heatmap with its value labels. */
function examples(): [string, FlintExample][] {
  const chartTypes = new Set(gallery.examples.map((entry) => entry.chartType));
  const picked = new Map<string, FlintExample>();
  for (const generate of Object.values(TEST_GENERATORS)) {
    let generated: FlintExample[] = [];
    try {
      generated = (generate as () => FlintExample[])();
    } catch {
      continue;
    }
    for (const example of generated) {
      if (chartTypes.has(example.chartType) && !picked.has(example.chartType)) {
        picked.set(example.chartType, example);
      }
    }
  }
  const heatmap = picked.get("Heatmap");
  const cases = [...picked.entries()];
  if (heatmap) {
    cases.push([
      "Heatmap with value labels",
      {
        ...heatmap,
        chartProperties: { ...heatmap.chartProperties, showTextLabels: true },
      },
    ]);
  }
  return cases;
}

/**
 * The example with every field renamed, as the component's query would return it, and with or
 * without display names derived from the new names (a metrics view has them; custom SQL may not).
 */
function renamed(
  example: FlintExample,
  rename: (name: string) => string,
  withDisplayNames: boolean,
) {
  const names = Object.keys(example.metadata);
  const to = new Map(names.map((name) => [name, rename(name)]));
  const field = (name: string) => to.get(name) ?? name;
  const encodings: FlintChartSpec["encodings"] = {};
  for (const [channel, encoding] of Object.entries(example.encodingMap)) {
    encodings[channel] = Array.isArray(encoding)
      ? encoding.map((entry) => ({ field: field(entry.fieldID) }))
      : { field: field(encoding.fieldID) };
  }
  const fields: FlintFields = {
    semantic_types: Object.fromEntries(
      names.map((name) => [
        field(name),
        example.metadata[name].semanticType as FlintSemanticType,
      ]),
    ),
    field_display_names: withDisplayNames
      ? Object.fromEntries(
          names.map((name) => [field(name), `Label ${field(name)}`]),
        )
      : {},
  };
  seedRandom();
  return {
    to,
    result: compileFlintSpec({
      spec: {
        chartType: example.chartType,
        encodings,
        chartProperties: example.chartProperties,
      },
      rows: example.data.map((row) =>
        Object.fromEntries(
          Object.entries(row).map(([key, value]) => [field(key), value]),
        ),
      ),
      fields,
      size: { width: 400, height: 300 },
      measureFields: names
        .filter((name) => example.metadata[name].type === "number")
        .map(field),
    }),
  };
}

/**
 * Jittered charts draw random offsets, in Flint and in Vega, and a longer field name changes how
 * many draws come before them; a constant draw keeps the offsets comparable.
 */
function seedRandom() {
  vi.spyOn(Math, "random").mockReturnValue(0.5);
  setVegaRandom(() => 0.5);
}

/** Vega exports `setRandom` (from vega-statistics), but its type declarations leave it out. */
const setVegaRandom = (
  vega as unknown as { setRandom: (random: () => number) => void }
).setRandom;

/** What a chart computes, independent of its layout: data, mark colors and text, and tooltips. */
async function run(spec: unknown, interpreter: boolean) {
  seedRandom();
  const errors: string[] = [];
  // VegaLiteRenderer escapes titles before Vega-Lite compiles them.
  const compiled = compile(escapeVegaLiteTitles(spec) as never).spec;
  const view = new vega.View(
    vega.parse(compiled, undefined, { ast: interpreter }),
    {
      renderer: "none",
      ...(interpreter && { expr: expressionInterpreter }),
    },
  ).logger(
    vega.logger(vega.Error, "error", (_method, _level, args) => {
      errors.push(String(Array.from(args as ArrayLike<unknown>)[0]));
    }),
  );
  await view.runAsync();

  const marks: string[] = [];
  const visit = (node: Record<string, unknown>) => {
    if (node.marktype && node.role === "mark") {
      for (const item of (node.items as Record<string, unknown>[]) ?? []) {
        marks.push(
          JSON.stringify([
            node.marktype,
            item.fill,
            item.stroke,
            item.opacity,
            item.text,
            item.tooltip,
          ]),
        );
      }
    }
    for (const child of (node.items as Record<string, unknown>[]) ?? []) {
      visit(child);
    }
  };
  visit(
    (view.scenegraph() as unknown as { root: Record<string, unknown> }).root,
  );
  // A rendered chart keys its rows by field alias (see FieldAliases), so rows compare by their values.
  const data = (compiled.data ?? []).map(({ name }) =>
    JSON.stringify(
      (view.data(name) as Record<string, unknown>[]).map((row) =>
        Object.values(row),
      ),
    ),
  );
  view.finalize();
  return { errors, state: [...data, ...marks.sort()] };
}

/** Writes the plain names back into a run's state so it can be compared with the plain run. */
function withPlainNames(state: string[], to: Map<string, string>): string[] {
  return state.map((entry) => {
    let plain = entry;
    for (const [name, hostile] of to) {
      plain = plain
        .split(JSON.stringify(hostile).slice(1, -1))
        .join(name)
        .split(hostile)
        .join(name);
    }
    return plain;
  });
}

describe("Flint charts with hostile field names", () => {
  beforeAll(() => stubCanvasContext());
  afterEach(() => {
    vi.restoreAllMocks();
    setVegaRandom(Math.random);
  });

  const formatters = new Set<string>();
  beforeAll(() => {
    // The app registers a formatter per measure (see FlintChartRenderer); these return the raw value.
    for (const [, example] of examples()) {
      for (const rename of [
        (name: string) => name,
        ...Object.values(HOSTILE_NAMES),
      ]) {
        for (const name of Object.keys(example.metadata)) {
          const formatter = sanitizeFieldName(rename(name));
          if (formatters.has(formatter)) continue;
          formatters.add(formatter);
          vega.expressionFunction(formatter, (value: unknown) => String(value));
        }
      }
    }
  });

  describe.each([
    { mode: "the expression compiler", interpreter: false },
    { mode: "the expression interpreter", interpreter: true },
  ])("under $mode", ({ interpreter }) => {
    it.each(examples())("%s", async (_label, example) => {
      for (const withDisplayNames of [false, true]) {
        const plain = renamed(example, (name) => name, withDisplayNames);
        expect(plain.result.error).toBeNull();
        const expected = await run(plain.result.spec, interpreter);
        expect(expected.errors).toEqual([]);

        for (const [name, rename] of Object.entries(HOSTILE_NAMES)) {
          const description = `${name}${withDisplayNames ? ", with display names" : ""}`;
          const { result, to } = renamed(example, rename, withDisplayNames);
          expect(result.error, description).toBeNull();
          const actual = await run(result.spec, interpreter);
          expect(actual.errors, description).toEqual([]);
          expect(withPlainNames(actual.state, to), description).toEqual(
            expected.state,
          );
        }
      }
    });
  });
});

describe("FieldAliases", () => {
  const aliases = new FieldAliases([
    "plain",
    "y + length(sequence(0, 3))",
    "it's",
  ]);
  const y = aliases.alias("y + length(sequence(0, 3))");
  const its = aliases.alias("it's");
  const spec = {
    data: { values: [{ [y]: 1, plain: 2 }] },
    transform: [
      { calculate: `datum.${y} * 2`, as: `${its}_double` },
      { filter: `datum['${y}_str'] == "${its}" || datum["${its}"] < 1` },
      // Flint's choropleth joins its rows to the map's features this way.
      {
        lookup: "id",
        from: {
          data: { values: [{ [y]: 1, geo_id: "a" }] },
          key: "geo_id",
          fields: [y, "plain"],
        },
      },
      { stack: y, groupby: [its], as: ["lo", "hi"] },
    ],
    encoding: {
      x: { field: y, type: "quantitative", formatType: `rill_${y}` },
      y: { field: its, title: `Share of ${its}` },
    },
  };

  it("aliases only names that are not identifiers", () => {
    expect(aliases.alias("plain")).toBe("plain");
    expect(y).toMatch(/^[A-Za-z_][A-Za-z0-9_]*$/);
    expect(its).not.toBe(y);
  });

  it("keeps aliases wherever a rendered chart reads a field, and shows names as text", () => {
    expect(aliases.restoreLabels(spec)).toEqual({
      ...spec,
      encoding: {
        x: {
          field: y,
          type: "quantitative",
          formatType: sanitizeFieldName("y + length(sequence(0, 3))"),
          title: "y + length(sequence(0, 3))",
        },
        y: { field: its, title: "Share of it's" },
      },
    });
  });

  it("quotes the names it restores for an ejected chart", () => {
    expect(aliases.restoreAll(spec)).toEqual({
      data: { values: [{ "y + length(sequence(0, 3))": 1, plain: 2 }] },
      transform: [
        {
          calculate: "datum['y + length(sequence(0, 3))'] * 2",
          as: "it's_double",
        },
        {
          filter:
            "datum['y + length(sequence(0, 3))_str'] == 'it\\'s' || datum['it\\'s'] < 1",
        },
        {
          lookup: "id",
          from: {
            data: {
              values: [{ "y + length(sequence(0, 3))": 1, geo_id: "a" }],
            },
            key: "geo_id",
            fields: [
              sanitizeValueForVega("y + length(sequence(0, 3))"),
              "plain",
            ],
          },
        },
        {
          stack: sanitizeValueForVega("y + length(sequence(0, 3))"),
          groupby: [sanitizeValueForVega("it's")],
          as: ["lo", "hi"],
        },
      ],
      encoding: {
        x: {
          field: sanitizeValueForVega("y + length(sequence(0, 3))"),
          type: "quantitative",
          formatType: sanitizeFieldName("y + length(sequence(0, 3))"),
        },
        y: { field: sanitizeValueForVega("it's"), title: "Share of it's" },
      },
    });
  });

  it("refuses an expression that uses a name as a bare identifier", () => {
    expect(() => aliases.restoreAll({ calculate: `${y} + 1` })).toThrow(
      "Cannot restore field names",
    );
  });

  it("never mistakes a field name for an alias", () => {
    const tricky = new FieldAliases(["rillfield_0__", "a b"]);
    const alias = tricky.alias("a b");
    expect(alias).not.toBe("rillfield_0__");
    expect(tricky.restoreText(alias)).toBe("a b");
    expect(tricky.restoreText("rillfield_0__")).toBe("rillfield_0__");
  });

  it("gives aliases a name Flint does not reserve for its working columns", () => {
    expect(new FieldAliases(["a b"]).alias("a b")).not.toMatch(/^__/);
    expect(new FieldAliases(["rillfield_0__", "a b"]).alias("a b")).not.toMatch(
      /^__/,
    );
  });
});
