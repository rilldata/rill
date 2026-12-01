import { DEFAULT_NOMINAL_LIMIT } from "@rilldata/web-common/features/components/charts/cartesian/CartesianChartProvider";
import { ControlKind, type AppliedControl } from "./controls";

/**
 * Applies property controls to a component's spec: the fields viewers picked replace the fields
 * of the property the control names. The result is the spec viewers see; the YAML spec is never
 * modified.
 */

/** The fields a component's spec sets at a property's path: the names in a list, or the one field. */
export function propertyFields(spec: unknown, path: string): string[] {
  const value = valueAt(spec, path.split("."));
  const list = Array.isArray(value) ? (value as unknown[]) : [value];
  return list
    .map((entry) =>
      entry && typeof entry === "object" && !Array.isArray(entry)
        ? (entry as Record<string, unknown>).name
        : entry,
    )
    .filter((name): name is string => typeof name === "string" && !!name);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function valueAt(spec: unknown, path: string[]): unknown {
  let value = spec;
  for (const key of path) value = isRecord(value) ? value[key] : undefined;
  return value;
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
    [head]: setPath(isRecord(child) ? child : {}, rest, value),
  };
}

/**
 * The component's spec with its property controls applied. A control on its default changes
 * nothing. In a list, a field the spec has an entry with settings for (a column's label or
 * width, say) keeps that entry, and a field viewers add comes without settings. A chart axis
 * takes the type of the field picked for it, given the metrics view's time dimension.
 */
export function applyPropertyControls<T>(
  spec: T,
  controls: AppliedControl[],
  timeDimension?: string,
): T {
  if (!spec) return spec;
  let result = spec as Record<string, unknown>;
  for (const { control, values } of controls) {
    if (control.kind !== ControlKind.Property || !control.target || !values) {
      continue;
    }
    const path = control.target.split(".");
    const axisPath = path.slice(0, -1);
    const axis = valueAt(result, axisPath);
    if (control.multiple) {
      result = setPath(result, path, withEntries(spec, path, values));
    } else if (
      axisPath.length &&
      path[path.length - 1] === "field" &&
      isRecord(axis) &&
      typeof axis.type === "string"
    ) {
      result = setPath(
        result,
        axisPath,
        withAxisField(axis, values[0], timeDimension),
      );
    } else {
      result = setPath(result, path, values[0]);
    }
  }
  return result as T;
}

/**
 * A chart axis with the picked field. As in the editor, an axis on the time dimension is
 * `temporal` and one on another dimension `nominal`; when the pick switches between the two,
 * the axis takes the new type and drops its sort, which was made for the other kind. A time
 * axis has no limit of values to show, so a dimension picked for it shows as many as a new
 * chart's dimension axis does.
 */
function withAxisField(
  axis: Record<string, unknown>,
  field: string,
  timeDimension: string | undefined,
): Record<string, unknown> {
  const temporal = !!timeDimension && field === timeDimension;
  if (temporal === (axis.type === "temporal")) return { ...axis, field };
  const next: Record<string, unknown> = {
    ...axis,
    field,
    type: temporal ? "temporal" : "nominal",
  };
  delete next.sort;
  if (!temporal) next.limit ??= DEFAULT_NOMINAL_LIMIT;
  return next;
}

/** The picked fields of a list, each as the entry the spec's list holds for it, if it holds one. */
function withEntries(
  spec: unknown,
  path: string[],
  fields: string[],
): unknown[] {
  const list = valueAt(spec, path);
  const entries = new Map<string, unknown>();
  for (const entry of Array.isArray(list) ? (list as unknown[]) : []) {
    if (isRecord(entry) && typeof entry.name === "string") {
      entries.set(entry.name, entry);
    }
  }
  return fields.map((field) => entries.get(field) ?? field);
}
