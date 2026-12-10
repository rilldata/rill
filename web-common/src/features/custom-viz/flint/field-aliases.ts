import {
  escapeVegaString,
  sanitizeFieldName,
  sanitizeValueForVega,
  vegaLiteDefaultTitle,
} from "@rilldata/web-common/components/vega/util";
import type { RawEncodingValue } from "flint-chart/core";
import type { FlintFields } from "./semantic-types";

/**
 * Field names reach Vega code in forms that only an identifier survives. Flint writes them into
 * expressions as `datum.<name>` (a heatmap's label color test), `datum['<name>']` (waterfall,
 * candlestick) and `datum[<JSON>]` (bullet, bar table), and Vega-Lite's tooltip for a discrete
 * field writes `datum["<field>"]` without escaping. A field named `value + length(sequence(0, 3))`
 * makes the heatmap's test call `length`, and one with a `"` does the same in any Flint tooltip.
 *
 * So Flint, and Rill's steps after it, are handed an identifier alias for every other field name:
 *   - a rendered chart keeps the aliases wherever Vega reads a field (expressions, field
 *     references, output names and the data's keys), and shows the original names only as text:
 *     titles, labels and warnings. Measures keep the formatter registered for their original name.
 *   - an ejected chart, which the author edits against the query's own columns, gets the original
 *     names back: quoted with `escapeVegaString` in expressions and as Vega-Lite field paths in field references.
 */

const PLAIN_IDENTIFIER = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** Spec properties whose string values are Vega expressions. */
const EXPRESSION_KEYS = new Set([
  "calculate",
  "filter",
  "test",
  "expr",
  "labelExpr",
  "signal",
  "update",
]);

/** Spec properties whose string values are Vega-Lite field paths. */
const FIELD_PATH_KEYS = new Set([
  "field",
  "fields",
  "fold",
  "groupby",
  "pivot",
  "density",
  "regression",
  "loess",
  "quantile",
  "on",
  "impute",
  "key",
  "lookup",
  "flatten",
  "extent",
  "stack",
]);

/** Spec properties whose string values name a field a transform writes. */
const OUTPUT_NAME_KEYS = new Set(["as"]);

/** Channel definitions whose title Vega-Lite would otherwise derive from the field. */
const CHANNEL_DEFINITION_PARENTS = new Set(["encoding", "facet"]);

export class FieldAliases {
  private readonly aliasOf = new Map<string, string>();
  private readonly nameOf = new Map<string, string>();
  private readonly pattern: RegExp;

  constructor(names: Iterable<string>) {
    const all = [...new Set(names)];
    // The prefix must not occur in any name, so an alias found in a string is always one of ours.
    // It starts with a letter: Flint, and Rill's steps after it, take a field starting with `__`
    // for one of Flint's working columns, and leave it out of tooltips and series order.
    let prefix = "rillfield_";
    while (all.some((name) => name.includes(prefix))) prefix = `x${prefix}`;
    for (const name of all) {
      if (PLAIN_IDENTIFIER.test(name)) continue;
      // The trailing `__` keeps `<prefix>1__` from matching inside `<prefix>10__`.
      const alias = `${prefix}${this.aliasOf.size}__`;
      this.aliasOf.set(name, alias);
      this.nameOf.set(alias, name);
    }
    this.pattern = new RegExp(`${prefix}\\d+__`, "g");
  }

  get isEmpty(): boolean {
    return this.aliasOf.size === 0;
  }

  /** The name Flint is handed for a field. */
  alias(name: string): string {
    return this.aliasOf.get(name) ?? name;
  }

  aliasKeys<T>(record: Record<string, T>): Record<string, T> {
    if (this.isEmpty) return record;
    return Object.fromEntries(
      Object.entries(record).map(([key, value]) => [this.alias(key), value]),
    );
  }

  /**
   * The fields' metadata under their aliases. With `nameAsDisplayName`, an aliased field without a
   * display name is labelled with its name rather than its alias, for labels Rill writes into the data.
   */
  aliasFields(
    fields: FlintFields,
    { nameAsDisplayName = false } = {},
  ): FlintFields {
    const displayNames = { ...this.aliasKeys(fields.field_display_names) };
    if (nameAsDisplayName) {
      for (const [name, alias] of this.aliasOf) displayNames[alias] ??= name;
    }
    return {
      semantic_types: this.aliasKeys(fields.semantic_types),
      field_display_names: displayNames,
    };
  }

  aliasEncodings(
    encodings: Record<string, RawEncodingValue>,
  ): Record<string, RawEncodingValue> {
    const aliasOne = (value: unknown): unknown => {
      if (typeof value === "string") return this.alias(value);
      if (!value || typeof value !== "object") return value;
      const encoding = value as Record<string, unknown>;
      return {
        ...encoding,
        ...(typeof encoding.field === "string" && {
          field: this.alias(encoding.field),
        }),
        ...(typeof encoding.sortBy === "string" && {
          sortBy: this.alias(encoding.sortBy),
        }),
      };
    };
    return Object.fromEntries(
      Object.entries(encodings).map(([channel, value]) => [
        channel,
        (Array.isArray(value)
          ? value.map(aliasOne)
          : aliasOne(value)) as RawEncodingValue,
      ]),
    );
  }

  /**
   * Shows the original names in a spec that is rendered: in titles, labels and other text, and as
   * the measure formatters registered for them. Every place Vega reads a field keeps its alias.
   */
  restoreLabels<T>(node: T): T {
    if (this.isEmpty) return node;
    return this.walk(node, (text, key, parent) => {
      if (isFieldCode(key, parent)) return text;
      if (key === "formatType") return this.restoreFormatter(text);
      return this.restoreText(text);
    }) as T;
  }

  /**
   * Puts the original names back everywhere, for a spec the author edits against the query's own
   * columns: quoted in expressions, escaped as field paths in field references, and as they are
   * in output names and text.
   */
  restoreAll<T>(node: T): T {
    if (this.isEmpty) return node;
    return this.walk(
      node,
      (text, key, parent) => {
        if (key && EXPRESSION_KEYS.has(key)) {
          return this.restoreExpression(text);
        }
        if (isFieldCode(key, parent) && !OUTPUT_NAME_KEYS.has(key ?? "")) {
          return sanitizeValueForVega(this.restoreText(text));
        }
        if (key === "formatType") return this.restoreFormatter(text);
        return this.restoreText(text);
      },
      true,
    ) as T;
  }

  /** Restores names in text that Vega does not read as a field, such as a title or a warning. */
  restoreText(text: string): string {
    return text.replace(
      this.pattern,
      (alias) => this.nameOf.get(alias) ?? alias,
    );
  }

  private walk(
    node: unknown,
    restore: (
      text: string,
      key: string | undefined,
      parent: Record<string, unknown> | undefined,
    ) => string,
    restoreKeys = false,
    key?: string,
    parent?: Record<string, unknown>,
  ): unknown {
    if (typeof node === "string") {
      return this.contains(node) ? restore(node, key, parent) : node;
    }
    if (Array.isArray(node)) {
      return node.map((entry) =>
        this.walk(entry, restore, restoreKeys, key, parent),
      );
    }
    if (!node || typeof node !== "object") return node;
    const record = node as Record<string, unknown>;
    // Rendered data stays keyed by alias, the names its field references read.
    if (!restoreKeys && (key === "data" || key === "datasets")) return node;
    const restored = Object.fromEntries(
      Object.entries(record).map(([childKey, value]) => [
        restoreKeys ? this.restoreText(childKey) : childKey,
        this.walk(value, restore, restoreKeys, childKey, record),
      ]),
    );
    if (!restoreKeys && key && CHANNEL_DEFINITION_PARENTS.has(key)) {
      this.titleChannels(record, restored);
    }
    return restored;
  }

  /** Titles a channel of an aliased field with its name, which Vega-Lite would otherwise take from the alias. */
  private titleChannels(
    original: Record<string, unknown>,
    restored: Record<string, unknown>,
  ): void {
    for (const [channel, def] of Object.entries(original)) {
      const definitions = Array.isArray(def) ? def : [def];
      definitions.forEach((definition, index) => {
        if (!definition || typeof definition !== "object") return;
        const fieldDef = definition as Record<string, unknown>;
        const { field, title, aggregate } = fieldDef;
        if (title !== undefined || typeof field !== "string") return;
        // Vega-Lite titles a count "Count of Records" whatever its field.
        if (!this.contains(field) || aggregate === "count") return;
        const target = Array.isArray(restored[channel])
          ? (restored[channel] as Record<string, unknown>[])[index]
          : (restored[channel] as Record<string, unknown>);
        target.title = vegaLiteDefaultTitle({
          ...fieldDef,
          field: this.restoreText(field),
        });
      });
    }
  }

  /** A measure's formatter is registered under its original name (see `sanitizeFieldName`). */
  private restoreFormatter(formatType: string): string {
    for (const [alias, name] of this.nameOf) {
      if (formatType === sanitizeFieldName(alias)) {
        return sanitizeFieldName(name);
      }
    }
    return this.restoreText(formatType);
  }

  /**
   * Restores names in a Vega expression, as properties of `datum` and as string literals,
   * each quoted by `escapeVegaString`. An alias anywhere else would be an identifier
   * this module cannot quote, so the expression is refused rather than restored raw.
   */
  private restoreExpression(expression: string): string {
    let restored = "";
    let index = 0;
    while (index < expression.length) {
      const char = expression[index];
      if (char === "'" || char === '"') {
        const end = endOfStringLiteral(expression, index);
        const literal = expression.slice(index, end);
        restored += this.contains(literal)
          ? `'${escapeVegaString(this.restoreText(decodeStringLiteral(literal)))}'`
          : literal;
        index = end;
        continue;
      }
      const access = DATUM_PROPERTY.exec(expression.slice(index));
      if (
        access &&
        !IDENTIFIER_CHAR.test(expression[index - 1] ?? "") &&
        this.contains(access[1])
      ) {
        restored += `datum['${escapeVegaString(this.restoreText(access[1]))}']`;
        index += access[0].length;
        continue;
      }
      restored += char;
      index += 1;
    }
    if (this.contains(restored)) {
      throw new Error(
        `Cannot restore field names in the chart expression: ${restored}`,
      );
    }
    return restored;
  }

  private contains(text: string): boolean {
    this.pattern.lastIndex = 0;
    return this.pattern.test(text);
  }
}

/** Whether a string at this key is read by Vega as a field: a field path, or the name a transform writes. */
function isFieldCode(
  key: string | undefined,
  parent: Record<string, unknown> | undefined,
): boolean {
  if (!key) return false;
  if (EXPRESSION_KEYS.has(key)) return true;
  if (FIELD_PATH_KEYS.has(key) || OUTPUT_NAME_KEYS.has(key)) return true;
  // A pivot transform names the field holding its values `value`.
  return key === "value" && !!parent && "pivot" in parent;
}

const DATUM_PROPERTY = /^datum\s*\.\s*([A-Za-z_$][\w$]*)/;
const IDENTIFIER_CHAR = /[\w$.]/;

/** The index just past the string literal that opens at `start`. */
function endOfStringLiteral(expression: string, start: number): number {
  const quote = expression[start];
  let index = start + 1;
  while (index < expression.length && expression[index] !== quote) {
    index += expression[index] === "\\" ? 2 : 1;
  }
  return Math.min(index + 1, expression.length);
}

const LITERAL_ESCAPES: Record<string, string> = {
  n: "\n",
  r: "\r",
  t: "\t",
  b: "\b",
  f: "\f",
  v: "\v",
};

/** The text of a quoted Vega string literal. */
function decodeStringLiteral(literal: string): string {
  return literal
    .slice(1, -1)
    .replace(
      /\\(u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[\s\S])/g,
      (_match, escape: string) => {
        if (escape.length > 1) {
          return String.fromCharCode(parseInt(escape.slice(1), 16));
        }
        return LITERAL_ESCAPES[escape] ?? escape;
      },
    );
}
