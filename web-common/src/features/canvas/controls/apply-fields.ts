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

/** The component's spec with its property controls applied. A control on its default changes nothing. */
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
    result = setPath(
      result,
      control.target.split("."),
      control.multiple ? values : values[0],
    );
  }
  return result as T;
}
