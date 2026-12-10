import { V1TimeGrain } from "@rilldata/web-common/runtime-client/gen/index.schemas";
import type { TimeUnit } from "vega-lite/types_unstable/timeunit.js";

// Multiples such as TIME_GRAIN_10_MINUTE have no Vega time unit; their values are already bucketed by the query.
export const timeGrainToVegaTimeUnitMap: Record<
  V1TimeGrain,
  TimeUnit | undefined
> = {
  [V1TimeGrain.TIME_GRAIN_5_MINUTE]: undefined,
  [V1TimeGrain.TIME_GRAIN_10_MINUTE]: undefined,
  [V1TimeGrain.TIME_GRAIN_15_MINUTE]: undefined,
  [V1TimeGrain.TIME_GRAIN_30_MINUTE]: undefined,
  [V1TimeGrain.TIME_GRAIN_2_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_3_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_4_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_6_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_8_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_12_HOUR]: undefined,
  [V1TimeGrain.TIME_GRAIN_MILLISECOND]: "yearmonthdatehoursminutesseconds",
  [V1TimeGrain.TIME_GRAIN_SECOND]: "yearmonthdatehoursminutesseconds",
  [V1TimeGrain.TIME_GRAIN_MINUTE]: "yearmonthdatehoursminutes",
  [V1TimeGrain.TIME_GRAIN_HOUR]: "yearmonthdatehours",
  [V1TimeGrain.TIME_GRAIN_DAY]: "yearmonthdate",
  [V1TimeGrain.TIME_GRAIN_WEEK]: "yearweek",
  [V1TimeGrain.TIME_GRAIN_MONTH]: "yearmonth",
  [V1TimeGrain.TIME_GRAIN_QUARTER]: "yearquarter",
  [V1TimeGrain.TIME_GRAIN_YEAR]: "year",
  [V1TimeGrain.TIME_GRAIN_UNSPECIFIED]: "yearmonthdate",
};

export function sanitizeValueForVega(value: unknown) {
  if (typeof value === "string") {
    // Escape field-path syntax so Vega treats arbitrary values as flat field names.
    return value.replace(
      /[!@#$%^&*()+=\-[\]\\"';,./{}|:<>?~]/g,
      (match) => `\\${match}`,
    );
  } else {
    return String(value);
  }
}

export function sanitizeTitleForVegaTooltip(value: unknown) {
  // Tooltip titles are compiled into Vega expressions, so keep labels single-line and unescaped.
  return String(value).replace(/\s+/g, " ").trim();
}

const VEGA_STRING_ESCAPES: Record<string, string> = {
  "\\": "\\\\",
  "'": "\\'",
  "\n": "\\n",
  "\r": "\\r",
  "\u2028": "\\u2028",
  "\u2029": "\\u2029",
};

/**
 * Escapes text for a single-quoted string literal in a Vega expression,
 * as in `datum['${escapeVegaString(field)}']` or `'${escapeVegaString(label)}'`
 * inside a `labelExpr`, `calculate`, `filter` or `test`.
 * Field names and labels come from metrics views and authored specs, including ad hoc measures:
 * unescaped, a quote ends the literal and the rest of the text runs as expression code,
 * and a line break makes the expression fail to parse.
 * Use `sanitizeValueForVega` for Vega-Lite `field` references instead; it escapes field-path syntax, not line breaks.
 */
export function escapeVegaString(value: string): string {
  return value.replace(
    /[\\'\n\r\u2028\u2029]/g,
    (char) => VEGA_STRING_ESCAPES[char],
  );
}

/** The characters Vega-Lite leaves unescaped when it quotes a title inside an expression. */
const UNQUOTED_TITLE_CHARS = /[\\\n\r\u2028\u2029]/;

/** The guide that draws each channel's title as text; it keeps the title unescaped. */
const TITLE_GUIDES: Record<string, "axis" | "legend" | "header"> = {
  x: "axis",
  y: "axis",
  color: "legend",
  fill: "legend",
  stroke: "legend",
  size: "legend",
  shape: "legend",
  opacity: "legend",
  fillOpacity: "legend",
  strokeOpacity: "legend",
  strokeWidth: "legend",
  strokeDash: "legend",
  angle: "legend",
  row: "header",
  column: "header",
  facet: "header",
};

/**
 * Vega-Lite compiles encoding titles into Vega expressions and escapes only `"` there:
 * as the keys of tooltips (an explicit `tooltip` channel, or every channel when a mark sets `tooltip: true`)
 * and in each mark's ARIA description. A backslash or line break in a title (a measure's display name,
 * a field name, or a dimension value in a multi-value tooltip) then escapes the closing quote or breaks the expression.
 *
 * Titles are escaped the rest of the way, so each evaluates to the original text.
 * Channels whose title is also drawn by an axis, legend or header keep the original text on that guide.
 * A channel without a title is left to Vega-Lite's default (such as `Sum of <field>`) unless quoting
 * that default would break the expression; it is then given that default explicitly, escaped.
 * Returns a copy of the spec; inline data and non-plain objects are shared, not copied.
 */
export function escapeVegaLiteTitles<T>(spec: T): T {
  if (Array.isArray(spec)) return spec.map(escapeVegaLiteTitles) as T;
  if (!isPlainObject(spec)) return spec;
  return Object.fromEntries(
    Object.entries(spec).map(([key, value]) => {
      if (key === "tooltip") return [key, escapeTooltipTitles(value)];
      if (key === "encoding" && isPlainObject(value)) {
        return [key, escapeEncodingTitles(value)];
      }
      if (key === "data" || key === "datasets") return [key, value];
      return [key, escapeVegaLiteTitles(value)];
    }),
  ) as T;
}

/** Escapes the backslashes and line breaks of a title Vega-Lite will place inside `"…"`. */
function escapeVegaLiteTitle(title: string): string {
  return title.replace(
    /[\\\n\r\u2028\u2029]/g,
    (char) => VEGA_STRING_ESCAPES[char],
  );
}

function escapeEncodingTitles(
  encoding: Record<string, unknown>,
): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(encoding).map(([channel, def]) => {
      if (channel === "tooltip") return [channel, escapeTooltipTitles(def)];
      return [channel, escapeChannelTitle(channel, def)];
    }),
  );
}

function escapeTooltipTitles(tooltip: unknown): unknown {
  if (Array.isArray(tooltip)) return tooltip.map(escapeTooltipTitles);
  if (!isPlainObject(tooltip) || !("title" in tooltip)) return tooltip;
  const { title } = tooltip;
  return {
    ...tooltip,
    title: Array.isArray(title)
      ? title.map(escapeTitleText)
      : escapeTitleText(title),
  };
}

function escapeChannelTitle(channel: string, def: unknown): unknown {
  if (!isPlainObject(def)) return def;
  let title = def.title;
  if (title === undefined) {
    if (typeof def.field !== "string") return def;
    // Vega-Lite's default title usually survives its own quoting, and keeps its wording.
    const defaultTitle = vegaLiteDefaultTitle(def);
    if (!breaksVegaLiteQuotes(defaultTitle)) return def;
    title = defaultTitle;
  }
  const parts = Array.isArray(title) ? title : [title];
  if (
    !parts.some(
      (part) => typeof part === "string" && UNQUOTED_TITLE_CHARS.test(part),
    )
  ) {
    return def;
  }

  const escaped: Record<string, unknown> = {
    ...def,
    title: Array.isArray(title)
      ? title.map(escapeTitleText)
      : escapeTitleText(title),
  };
  const guide = TITLE_GUIDES[channel];
  const guideDef = guide ? def[guide] : null;
  if (guide && guideDef !== null) {
    const shown = isPlainObject(guideDef) ? guideDef : {};
    if (shown.title === undefined) escaped[guide] = { ...shown, title };
  }
  return escaped;
}

/** Vega-Lite's single-unit time parts, in the order its default titles list them. */
const TIME_UNIT_PARTS = [
  "year",
  "quarter",
  "month",
  "week",
  "day",
  "dayofyear",
  "date",
  "hours",
  "minutes",
  "seconds",
  "milliseconds",
];

/**
 * The title Vega-Lite gives a field definition that has none, as its default `verbalTitleFormatter`
 * writes it: `Count of Records`, `<field> (binned)`, `<field> (year-month)`, `Sum of <field>`, or the field.
 * A spec that sets `config.fieldTitle` or `config.countTitle` gets different defaults from Vega-Lite.
 */
export function vegaLiteDefaultTitle(def: {
  field?: unknown;
  aggregate?: unknown;
  bin?: unknown;
  timeUnit?: unknown;
}): string {
  const field = typeof def.field === "string" ? def.field : "";
  const { aggregate, bin, timeUnit } = def;
  if (aggregate === "count") return "Count of Records";
  if (bin === true || (isPlainObject(bin) && !bin.binned)) {
    return `${field} (binned)`;
  }
  if (timeUnit) {
    const unit =
      typeof timeUnit === "string"
        ? timeUnit
        : isPlainObject(timeUnit) && !timeUnit.binned
          ? timeUnit.unit
          : undefined;
    if (typeof unit !== "string" || unit.startsWith("binned")) return field;
    const parts = TIME_UNIT_PARTS.filter((part) =>
      containsTimeUnit(unit, part),
    );
    return parts.length ? `${field} (${parts.join("-")})` : field;
  }
  if (isPlainObject(aggregate)) {
    if (typeof aggregate.argmax === "string") {
      return `${field} for max ${aggregate.argmax}`;
    }
    if (typeof aggregate.argmin === "string") {
      return `${field} for min ${aggregate.argmin}`;
    }
  }
  if (typeof aggregate === "string") {
    return `${aggregate.charAt(0).toUpperCase()}${aggregate.slice(1)} of ${field}`;
  }
  return field;
}

/** Vega-Lite's `containsTimeUnit`: whether a time unit such as `utcyearmonth` includes a part. */
function containsTimeUnit(unit: string, part: string): boolean {
  const index = unit.indexOf(part);
  if (index < 0) return false;
  if (index > 0 && part === "seconds" && unit.charAt(index - 1) === "i") {
    return false;
  }
  if (
    unit.length > index + 3 &&
    part === "day" &&
    unit.charAt(index + 3) === "o"
  ) {
    return false;
  }
  if (index > 0 && part === "year" && unit.charAt(index - 1) === "f") {
    return false;
  }
  return true;
}

/**
 * Whether a title breaks the `"…"` key Vega-Lite writes it into, escaping only `"`:
 * an odd backslash before a quote or at the end leaves the quote unescaped,
 * a line break or a malformed `\u`/`\x` escape fails to parse.
 * A backslash before any other character is a harmless escape, such as the `\.` of a field path.
 */
function breaksVegaLiteQuotes(title: string): boolean {
  const quoted = title.replaceAll('"', '\\"');
  for (let index = 0; index < quoted.length; index++) {
    const char = quoted[index];
    if (char === '"' || /[\n\r\u2028\u2029]/.test(char)) return true;
    if (char !== "\\") continue;
    const escape = quoted.slice(index + 1);
    if (!escape) return true;
    if (escape[0] === "u" && !/^u[0-9a-fA-F]{4}/.test(escape)) return true;
    if (escape[0] === "x" && !/^x[0-9a-fA-F]{2}/.test(escape)) return true;
    index += 1;
  }
  return false;
}

function escapeTitleText(title: unknown): unknown {
  return typeof title === "string" ? escapeVegaLiteTitle(title) : title;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== "object") return false;
  const prototype = Object.getPrototypeOf(value) as unknown;
  return prototype === Object.prototype || prototype === null;
}

export function sanitizeValuesForSpec(values: unknown[]) {
  return values.map((value) => sanitizeValueForVega(value));
}

export function sanitizeFieldName(fieldName: string) {
  const sanitizedFieldName = Array.from(fieldName)
    .map((char) => {
      if (/[a-zA-Z0-9_$]/.test(char)) return char;
      return `_u${char.codePointAt(0)?.toString(16) ?? "0"}_`;
    })
    .join("");

  /**
   * Vega-Lite compiles custom formatType values as expression function calls.
   * Keep this value to a JavaScript/Vega identifier-safe subset so measure
   * names with spaces or operators can still be used as formatter names.
   */
  return `rill_${sanitizedFieldName || "field"}`;
}
