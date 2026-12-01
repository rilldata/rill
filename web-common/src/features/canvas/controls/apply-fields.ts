import { ControlKind, type AppliedControl } from "./controls";

/**
 * Applies property controls to a component's spec: the fields viewers picked replace the fields
 * of the property the control names. The result is the spec viewers see; the YAML spec is never
 * modified.
 */

/** The fields a component's spec sets at a property's path: the names in a list, or the one field. */
export function propertyFields(spec: unknown, path: string): string[] {
  let value: unknown = spec;
  for (const key of path.split(".")) {
    value =
      value && typeof value === "object" && !Array.isArray(value)
        ? (value as Record<string, unknown>)[key]
        : undefined;
  }
  const list = Array.isArray(value) ? (value as unknown[]) : [value];
  return list
    .map((entry) =>
      entry && typeof entry === "object" && !Array.isArray(entry)
        ? (entry as Record<string, unknown>).name
        : entry,
    )
    .filter((name): name is string => typeof name === "string" && !!name);
}

function setPath(
  spec: Record<string, unknown>,
  path: string[],
  value: unknown,
): Record<string, unknown> {
  const [head, ...rest] = path;
  if (rest.length === 0) return { ...spec, [head]: value };
  const child = spec[head];
  return {
    ...spec,
    [head]: setPath(
      child && typeof child === "object" && !Array.isArray(child)
        ? (child as Record<string, unknown>)
        : {},
      rest,
      value,
    ),
  };
}

/**
 * The component's spec with its property controls applied. A control on its default changes
 * nothing. In a list, a field the spec has an entry with settings for (a column's label or
 * width, say) keeps that entry, and a field viewers add comes without settings.
 */
export function applyPropertyControls<T>(
  spec: T,
  controls: AppliedControl[],
): T {
  if (!spec) return spec;
  let result = spec as Record<string, unknown>;
  for (const { control, values } of controls) {
    if (control.kind !== ControlKind.Property || !control.target || !values) {
      continue;
    }
    const path = control.target.split(".");
    result = setPath(
      result,
      path,
      control.multiple ? withEntries(spec, path, values) : values[0],
    );
  }
  return result as T;
}

/** The picked fields of a list, each as the entry the spec's list holds for it, if it holds one. */
function withEntries(
  spec: unknown,
  path: string[],
  fields: string[],
): unknown[] {
  let list: unknown = spec;
  for (const key of path) {
    list =
      list && typeof list === "object" && !Array.isArray(list)
        ? (list as Record<string, unknown>)[key]
        : undefined;
  }
  const entries = new Map<string, unknown>();
  for (const entry of Array.isArray(list) ? (list as unknown[]) : []) {
    if (entry && typeof entry === "object" && !Array.isArray(entry)) {
      const { name } = entry as Record<string, unknown>;
      if (typeof name === "string") entries.set(name, entry);
    }
  }
  return fields.map((field) => entries.get(field) ?? field);
}
