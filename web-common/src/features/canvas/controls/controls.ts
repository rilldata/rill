import { getFiltersFromText } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-search-text-utils";
import {
  createInExpression,
  isSubqueryExpression,
  maybeConvertEqualityToInExpressions,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters";
import { DateTimeUnitToV1TimeGrain } from "@rilldata/web-common/lib/time/new-grains";
import {
  V1Operation,
  type V1CanvasControl,
  type V1CanvasRow,
  type V1CanvasSpec,
  type V1Expression,
  type V1MetricsViewSpec,
  type V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import type { DateTimeUnit } from "luxon";

/**
 * Viewer controls of a canvas: which controls apply to which item, and how their values are
 * stored in the URL. A control is declared on an item, a container or a tab. A property control
 * lets viewers pick the fields of one property of its item; a filter or time control applies to
 * its item, or to every item in its container or tab.
 *
 * One rule decides what a widget shows when the same thing is set at several levels: the nearest
 * level that sets it wins. A widget's own control replaces its container's or tab's, and a
 * control that is set replaces what the filter bar sets for the same dimension, time range or
 * grain. A control that isn't set leaves the widgets on what they would show without it.
 */

export const ControlKind = {
  Property: "property",
  Filter: "filter",
  TimeRange: "time_range",
  TimeGrain: "time_grain",
} as const;

/** URL params that hold control values start with this prefix. */
export const CONTROL_URL_PREFIX = "c.";

export type ControlLevel = "container" | "tab" | "item";

export interface ResolvedControl {
  control: V1CanvasControl;
  level: ControlLevel;
  /** Names of the level the control is declared on: [item], [container] or [tab group, tab]. */
  scope: string[];
  /** The YAML path of that level, e.g. ["rows", 2] for a container. */
  path: (string | number)[];
  /** The control's URL param, e.g. `c.deep_dive.publisher`. */
  urlKey: string;
  /** What the control changes. An item's own control wins over one of its container or tab with the same target. */
  targetKey: string;
}

/** A filter control's condition on its dimension, as the filter chip holds it. */
export interface ControlFilter {
  /** One condition on the control's dimension: IN, NIN, LIKE or NLIKE. */
  expr: V1Expression;
  /** Whether the values were given as a pasted list, which the chip shows in its "In list" mode. */
  inList: boolean;
}

/** What a control is set to. */
export interface ControlState {
  /**
   * The fields or the time setting picked through a property or time control. Null while it
   * isn't set: the widgets keep what their YAML says or what they inherit.
   */
  values: string[] | null;
  /** A filter control's condition. Undefined while it isn't set: the widgets follow the filter bar. */
  filter?: ControlFilter;
}

/** A control in effect for an item, with what it is set to. */
export interface AppliedControl extends ResolvedControl, ControlState {
  /**
   * For a property control: the fields the item's YAML sets there, which viewers see and start
   * from while the control is on its default.
   */
  shownValues?: string[];
}

/** Encodes one segment of a control's URL key, so a "." in a name isn't read as a separator. */
export function encodeControlKeyPart(name: string): string {
  return encodeURIComponent(name).replace(/\./g, "%2E");
}

export function controlUrlKey(scope: string[], controlName: string): string {
  return (
    CONTROL_URL_PREFIX +
    [...scope, controlName].map(encodeControlKeyPart).join(".")
  );
}

function resolve(
  control: V1CanvasControl,
  level: ControlLevel,
  scope: string[],
  path: (string | number)[],
  singleSelect: ReadonlySet<string>,
): ResolvedControl {
  return {
    control: followSingleSelect(control, singleSelect),
    level,
    scope,
    path,
    urlKey: controlUrlKey(scope, control.name ?? ""),
    targetKey: `${control.kind}:${control.target ?? ""}`,
  };
}

function resolveAll(
  controls: V1CanvasControl[] | undefined,
  level: ControlLevel,
  scope: string[],
  path: (string | number)[],
  singleSelect: ReadonlySet<string>,
): ResolvedControl[] {
  return (controls ?? []).map((c) =>
    resolve(c, level, scope, path, singleSelect),
  );
}

/**
 * A filter control on a dimension the canvas lists under `filters.single_select` holds one value,
 * whatever its own `multiple` says, so it follows that setting as the filter bar does. Its default
 * keeps the last value, as the filter bar chip narrows a filter.
 *
 * A control that holds one value includes it, so a default the control excludes is dropped:
 * including it would show the opposite. The runtime reports such a control as invalid.
 */
function followSingleSelect(
  control: V1CanvasControl,
  singleSelect: ReadonlySet<string>,
): V1CanvasControl {
  if (control.kind !== ControlKind.Filter || !control.multiple) return control;
  if (!singleSelect.has(control.target ?? "")) return control;
  return {
    ...control,
    multiple: false,
    exclude: false,
    default: control.exclude ? [] : control.default?.slice(-1),
  };
}

/** Every control declared anywhere on the canvas. */
export function collectControls(
  spec: V1CanvasSpec | undefined,
): ResolvedControl[] {
  if (!spec) return [];
  const singleSelect = new Set(spec.singleSelectFilters ?? []);
  const res: ResolvedControl[] = [];
  const addItems = (
    rows: V1CanvasRow[] | undefined,
    rowsPath: (string | number)[],
  ) => {
    (rows ?? []).forEach((row, r) => {
      (row.items ?? []).forEach((item, i) => {
        if (!item.name) return;
        res.push(
          ...resolveAll(
            item.controls,
            "item",
            [item.name],
            [...rowsPath, r, "items", i],
            singleSelect,
          ),
        );
      });
    });
  };
  (spec.rows ?? []).forEach((row, r) => {
    const { tabGroup, container } = row;
    (tabGroup?.tabs ?? []).forEach((tab, t) => {
      const path = ["rows", r, "tabs", t];
      res.push(
        ...resolveAll(
          tab.controls,
          "tab",
          [tabGroup?.name ?? "", tab.name ?? ""],
          path,
          singleSelect,
        ),
      );
      addItems(tab.rows, [...path, "rows"]);
    });
    if (container) {
      res.push(
        ...resolveAll(
          container.controls,
          "container",
          [container.name ?? ""],
          ["rows", r],
          singleSelect,
        ),
      );
      addItems(container.rows, ["rows", r, "rows"]);
    }
  });
  addItems(spec.rows, ["rows"]);
  return res;
}

/**
 * The controls of the item at the given YAML path
 * (e.g. ["rows", 2, "tabs", 0, "rows", 1, "items", 0, "bar_chart"]): its own, then those of its
 * container or tab. Its `ignore_controls` drops enclosing controls (never its own). An enclosing
 * control with the same target as one of the item's own stays, since it applies while the item's
 * own isn't set; see controlsInEffect.
 */
export function controlsForPath(
  spec: V1CanvasSpec | undefined,
  path: (string | number)[],
): ResolvedControl[] {
  if (!spec || path[0] !== "rows") return [];
  const singleSelect = new Set(spec.singleSelectFilters ?? []);
  const block = spec.rows?.[Number(path[1])];

  // The item's row, and the controls of the container or tab around it.
  let row: V1CanvasRow | undefined;
  let enclosing: ResolvedControl[] = [];
  let i = 2;
  if (path[2] === "tabs") {
    const group = block?.tabGroup;
    const tab = group?.tabs?.[Number(path[3])];
    row = tab?.rows?.[Number(path[5])];
    enclosing = resolveAll(
      tab?.controls,
      "tab",
      [group?.name ?? "", tab?.name ?? ""],
      path.slice(0, 4),
      singleSelect,
    );
    i = 6;
  } else if (path[2] === "rows") {
    const container = block?.container;
    row = container?.rows?.[Number(path[3])];
    enclosing = resolveAll(
      container?.controls,
      "container",
      [container?.name ?? ""],
      path.slice(0, 2),
      singleSelect,
    );
    i = 4;
  } else {
    row = block;
  }
  const item = path[i] === "items" ? row?.items?.[Number(path[i + 1])] : null;
  if (!item) return [];

  const own = item.name
    ? resolveAll(
        item.controls,
        "item",
        [item.name],
        path.slice(0, i + 2),
        singleSelect,
      )
    : [];
  if (item.ignoreAllControls) return own;
  const ignored = new Set(item.ignoreControls ?? []);
  return [
    ...own,
    ...enclosing.filter((c) => !ignored.has(c.control.name ?? "")),
  ];
}

/** Whether a control is set, to its default or by a viewer. One that isn't changes nothing. */
export function isControlSet(control: AppliedControl): boolean {
  return control.values !== null || !!control.filter;
}

/**
 * An item's controls (see controlsForPath) without those a nearer control overrides: an
 * enclosing control drops out while the item's own control with the same target is set. The
 * item's own controls always stay, since its control bar shows them.
 */
export function controlsInEffect(controls: AppliedControl[]): AppliedControl[] {
  return controls.filter(
    (control, i) =>
      !controls
        .slice(0, i)
        .some(
          (nearer) =>
            nearer.targetKey === control.targetKey && isControlSet(nearer),
        ),
  );
}

/** What a control is set to when the URL doesn't set it. */
export function defaultControlState(control: V1CanvasControl): ControlState {
  const def = control.default ?? [];
  if (control.kind === ControlKind.Filter) {
    return {
      values: null,
      filter: def.length
        ? {
            expr: createInExpression(
              control.target ?? "",
              def,
              !!control.exclude && !!control.multiple,
            ),
            inList: false,
          }
        : undefined,
    };
  }
  // A property control's default is the fields its item sets.
  return {
    values: control.kind !== ControlKind.Property && def.length ? def : null,
  };
}

/**
 * Parses a control's URL value. A missing param (null) means the default. A filter control's
 * value is its condition in the filter bar's syntax, e.g. `publisher IN ('Acme','Globex')`, and
 * an empty param means the viewer cleared it. The other kinds hold comma-separated values, each
 * URI-encoded. A value the control doesn't allow is invalid, and the default applies instead.
 */
export function parseControlValue(
  control: V1CanvasControl,
  raw: string | null,
): ControlState & { valid: boolean } {
  const fallback = defaultControlState(control);
  if (raw === null) return { ...fallback, valid: true };

  if (control.kind === ControlKind.Filter) {
    if (raw === "") return { values: null, valid: true };
    const filter = parseControlFilter(control, raw);
    return filter
      ? { values: null, filter, valid: true }
      : { ...fallback, valid: false };
  }

  let values: string[];
  try {
    values = raw.split(",").map((v) => decodeURIComponent(v));
  } catch {
    return { ...fallback, valid: false };
  }
  const options = control.options ?? [];
  const allowed =
    !!raw &&
    (options.length === 0 || values.every((v) => options.includes(v))) &&
    (control.multiple || values.length === 1);
  return allowed ? { values, valid: true } : { ...fallback, valid: false };
}

/**
 * A filter control's condition from its URL value: one IN, NIN, LIKE or NLIKE condition on the
 * control's dimension. A control that holds one value takes a single included value, and keeps
 * the last of several, as a filter bar chip does once its dimension is single-select.
 */
function parseControlFilter(
  control: V1CanvasControl,
  raw: string,
): ControlFilter | undefined {
  const { expr, dimensionsWithInlistFilter } = getFiltersFromText(raw);
  const conditions = expr.cond?.exprs ?? [];
  if (expr.cond?.op !== V1Operation.OPERATION_AND || conditions.length !== 1) {
    return undefined;
  }
  const condition = maybeConvertEqualityToInExpressions(conditions[0]);
  const [field, ...operands] = condition.cond?.exprs ?? [];
  const dimension = control.target;
  if (
    !dimension ||
    field?.ident !== dimension ||
    !operands.length ||
    isSubqueryExpression(condition)
  ) {
    return undefined;
  }

  const op = condition.cond?.op;
  if (!control.multiple) {
    if (op !== V1Operation.OPERATION_IN) return undefined;
    const last = operands[operands.length - 1];
    return { expr: createInExpression(dimension, [last.val]), inList: false };
  }
  switch (op) {
    case V1Operation.OPERATION_IN:
    case V1Operation.OPERATION_NIN:
      return {
        expr: condition,
        inList: dimensionsWithInlistFilter.includes(dimension),
      };
    case V1Operation.OPERATION_LIKE:
    case V1Operation.OPERATION_NLIKE:
      return { expr: condition, inList: false };
    default:
      return undefined;
  }
}

export type FieldPickerDisplay = "buttons" | "dropdown";

/**
 * How viewers pick a field: the control's `display`, or buttons for up to four options and a
 * dropdown for more. A picker of several fields is a dropdown with a checkbox per field.
 */
export function fieldPickerDisplay(
  control: Pick<V1CanvasControl, "display" | "multiple" | "options">,
): FieldPickerDisplay {
  if (control.multiple) return "dropdown";
  if (control.display === "buttons" || control.display === "dropdown") {
    return control.display;
  }
  return (control.options?.length ?? 0) <= 4 ? "buttons" : "dropdown";
}

/** The URL value for what a control is set to, or undefined when that is its default and the param is omitted. */
export function serializeControlValue(
  control: V1CanvasControl,
  state: ControlState,
): string | undefined {
  const def = defaultControlState(control);
  if (control.kind === ControlKind.Filter) {
    // An empty value says the viewer cleared a control whose default isn't empty.
    const raw = filterParam(state.filter);
    return raw === filterParam(def.filter) ? undefined : raw;
  }
  const { values } = state;
  if (values === null || values.join("\n") === def.values?.join("\n")) {
    return undefined;
  }
  return values.map((v) => encodeURIComponent(v)).join(",");
}

function filterParam(filter: ControlFilter | undefined): string {
  if (!filter) return "";
  const dimension = filter.expr.cond?.exprs?.[0]?.ident ?? "";
  return convertExpressionToFilterParam(
    filter.expr,
    filter.inList ? [dimension] : [],
  );
}

/** The controls declared on a container ([name]) or a tab ([tab group, tab]). */
export function controlsForScope(
  controls: AppliedControl[],
  scope: string[],
): AppliedControl[] {
  const key = JSON.stringify(scope);
  return controls.filter(
    (c) => c.level !== "item" && JSON.stringify(c.scope) === key,
  );
}

/**
 * The grains among a time grain control's options that the metrics views offer, as the filter
 * bar's grain picker does: their `time_grains`, or the grains at or above their smallest time
 * grain. All of them while the metrics views aren't known.
 */
export function offeredTimeGrains(
  grains: string[],
  available: V1TimeGrain[],
): string[] {
  if (!available.length) return grains;
  return grains.filter((grain) => {
    const v1Grain = DateTimeUnitToV1TimeGrain[grain as DateTimeUnit];
    return !!v1Grain && available.includes(v1Grain);
  });
}

/**
 * Whether a control changes widgets on a metrics view: a filter needs its dimension there, and
 * a time control a time dimension.
 */
export function controlAppliesTo(
  control: V1CanvasControl,
  metricsView: V1MetricsViewSpec | undefined,
): boolean {
  if (control.kind === ControlKind.Filter) {
    return !!metricsView?.dimensions?.some((d) => d.name === control.target);
  }
  return !!metricsView?.timeDimension;
}

/** Metrics views of widgets to which each resolved control actually applies. */
export function controlMetricsViews(
  components: { metricsViewName: string; controls: AppliedControl[] }[],
): Map<string, string[]> {
  const views = new Map<string, Set<string>>();
  for (const component of components) {
    if (!component.metricsViewName) continue;
    for (const control of component.controls) {
      if (!views.has(control.urlKey)) views.set(control.urlKey, new Set());
      views.get(control.urlKey)!.add(component.metricsViewName);
    }
  }
  return new Map([...views].map(([key, names]) => [key, [...names]]));
}
