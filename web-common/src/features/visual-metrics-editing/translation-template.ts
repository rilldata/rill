/**
 * Helpers for translatable fields, such as a dimension's `display_name`, whose YAML value can call the `t` template function:
 * `display_name: '{{ t "adtech_avg_bid_floor" "Avg Bid Floor" }}'`.
 * The runtime resolves `t` to the message for the viewer's locale, falling back to its default argument, or to the key if there is none.
 * See runtime/parser/template_translations.go.
 */

// A Go template string literal: double-quoted with escapes, or a backquoted raw string.
const STRING_LITERAL = String.raw`"(?:[^"\\]|\\.)*"|\x60[^\x60]*\x60`;

// A call to the "t" function with string literal arguments, such as `{{ t "key" "Default" }}`.
const T_CALL = String.raw`\{\{\s*t\s+(${STRING_LITERAL})(?:\s+(${STRING_LITERAL}))?\s*\}\}`;

const T_CALL_GLOBAL_REGEX = new RegExp(T_CALL, "g");
const SINGLE_T_CALL_REGEX = new RegExp(`^\\s*${T_CALL}\\s*$`);

export type Translation = {
  key: string;
  defaultValue?: string;
};

/** Whether a field's raw value uses templating, and so may be translated. */
export function isTemplated(value: string | undefined): boolean {
  return !!value?.includes("{{");
}

/**
 * Parses a raw value that is exactly one `t` call, such as `{{ t "key" "Default" }}`.
 * Returns undefined for other values, including ones that mix `t` calls with other text.
 */
export function parseTranslation(value: string): Translation | undefined {
  const match = SINGLE_T_CALL_REGEX.exec(value);
  if (!match) return undefined;
  const key = unquote(match[1]);
  if (key === undefined) return undefined;
  if (match[2] === undefined) return { key };
  const defaultValue = unquote(match[2]);
  if (defaultValue === undefined) return undefined;
  return { key, defaultValue };
}

/** Builds the raw value of a translated field, the inverse of parseTranslation. */
export function buildTranslation({ key, defaultValue }: Translation): string {
  if (defaultValue === undefined) return `{{ t ${quote(key)} }}`;
  return `{{ t ${quote(key)} ${quote(defaultValue)} }}`;
}

/**
 * Resolves the `t` calls in a raw value with their defaults, which is what viewers without a translation for their locale see.
 * Returns the value as is if it doesn't use templating,
 * or undefined if it uses templating beyond `t` calls with string literal arguments.
 */
export function resolveTranslationDefaults(value: string): string | undefined {
  if (!isTemplated(value)) return value;
  let unresolvable = false;
  const resolved = value.replace(
    T_CALL_GLOBAL_REGEX,
    (_, rawKey: string, rawDefault: string | undefined) => {
      const res = unquote(rawDefault ?? rawKey);
      if (res === undefined) unresolvable = true;
      return res ?? "";
    },
  );
  if (unresolvable || isTemplated(resolved)) return undefined;
  return resolved;
}

/** The text to show for a translatable field in the editor: its resolved default, or the raw value if it can't be resolved. */
export function defaultText(value: string): string {
  return resolveTranslationDefaults(value) ?? value;
}

function unquote(literal: string): string | undefined {
  if (literal.startsWith("`")) return literal.slice(1, -1);
  try {
    // Go's escape sequences in double-quoted strings are a superset of JSON's; the common ones are the same.
    return JSON.parse(literal) as string;
  } catch {
    return undefined;
  }
}

function quote(s: string): string {
  // The JSON escapes are valid Go string literal escapes
  return JSON.stringify(s);
}
