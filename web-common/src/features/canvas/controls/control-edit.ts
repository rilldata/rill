import { bucketYamlRanges } from "@rilldata/web-common/features/dashboards/time-controls/new-time-controls";
import type {
  V1ExploreTimeRange,
  V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import type { Duration } from "luxon";
import { isSeq, type Document } from "yaml";
import type { ComponentInputParam } from "../inspector/types";
import type { YAMLPath } from "../layout-util";
import { defaultBlockName, setKeyBeforeContent } from "../stores/block-edit";
import { getValuesInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { V1Operation } from "@rilldata/web-common/runtime-client";
import { propertyFields } from "./apply-fields";
import {
  ControlKind,
  type AppliedControl,
  type FieldPickerDisplay,
} from "./controls";

/**
 * Edits of the `controls` lists in a canvas YAML document, for the visual editor.
 * A list lives on a level: a container (["rows", i]), a tab (["rows", i, "tabs", t]) or an
 * item ([..., "items", c]).
 */

/** The kinds of control the control dialog creates and edits. Field pickers are set on the field they pick. */
export type EditableControlKind =
  | typeof ControlKind.Filter
  | typeof ControlKind.TimeRange
  | typeof ControlKind.TimeGrain;

/** A filter or time control as the dialog's form holds it. */
export interface ControlDraft {
  kind: EditableControlKind;
  /** The dimension a filter control filters. Unused for time controls. */
  field: string;
  options: string[];
  default: string[];
  multiple: boolean;
  /** For a filter that takes several values: its default values are excluded instead of included. */
  exclude: boolean;
  label: string;
  /** The `name` the YAML sets, which the form keeps as it is. "" uses the default name. */
  name: string;
}

/** A widget property whose fields a property control lets viewers pick, e.g. a KPI grid's `measures`. */
export interface PropertyInput {
  /** The property's path in the widget's spec, e.g. `measures` or `y.field`. */
  target: string;
  /** Whether the property holds a list of fields. */
  multiple: boolean;
  /** The kinds of field the property holds. */
  allowed: ("measure" | "dimension")[];
}

/**
 * The property behind one of a widget's inspector inputs, if viewers can pick its fields: an
 * input for one measure or dimension, for a list of them, or for the field of a chart axis.
 */
export function propertyForInput(
  key: string,
  config: ComponentInputParam,
): PropertyInput | null {
  switch (config.type) {
    case "measure":
    case "dimension":
      return config.meta?.timeFieldsOnly
        ? null
        : { target: key, multiple: false, allowed: [config.type] };
    case "multi_fields":
    case "multi_fields_format": {
      const allowed = (config.meta?.allowedTypes ?? []).filter(
        (t): t is "measure" | "dimension" =>
          t === "measure" || t === "dimension",
      );
      return allowed.length ? { target: key, multiple: true, allowed } : null;
    }
    case "positional": {
      const type = config.meta?.chartFieldInput?.type;
      return type === "measure" || type === "dimension"
        ? { target: `${key}.field`, multiple: false, allowed: [type] }
        : null;
    }
    default:
      return null;
  }
}

export type ControlLevelKind = "item" | "tab" | "container";

/** A level that can hold controls for an item, with the path of its YAML map. */
export interface ControlLevelRef {
  kind: ControlLevelKind;
  path: YAMLPath;
  /** The level's name or, for a tab, its label. Empty for an unnamed item. */
  name: string;
}

export const TIME_GRAIN_OPTIONS = [
  "minute",
  "hour",
  "day",
  "week",
  "month",
  "quarter",
  "year",
];

/**
 * The time ranges the canvas's filter bar offers, written as its menu writes them: the canvas's
 * `time_ranges`, or the default ranges for the metrics views' smallest time grain.
 */
export function filterBarTimeRanges(
  timeRanges: V1ExploreTimeRange[],
  minTimeGrain: V1TimeGrain | undefined,
  maxQueryTimeRange?: Duration,
): string[] {
  const buckets = bucketYamlRanges(
    timeRanges,
    minTimeGrain,
    true,
    maxQueryTimeRange,
  );
  const ranges = [
    ...buckets.latest,
    ...buckets.periodToDate,
    ...buckets.previous,
    ...buckets.custom,
  ].map((r) => (r.asOfLabel ? r.toString() : r.interval.toString()));
  return buckets.allTime ? [...ranges, "inf"] : ranges;
}

// Keys of a control's YAML that the dialog's form owns. Other keys are kept.
const MANAGED_KEYS = [
  "filter",
  "time",
  "name",
  "label",
  "options",
  "default",
  "exclude",
  "multiple",
];

const NAME_REGEX = /^[a-zA-Z_][a-zA-Z0-9_]*$/;

type RawControl = Record<string, unknown>;

/** The controls declared on a level, as plain objects. */
export function readControls(
  doc: Document | undefined,
  path: YAMLPath,
): RawControl[] {
  const node = doc?.getIn([...path, "controls"]);
  if (!isSeq(node)) return [];
  const list: unknown = node.toJSON();
  return Array.isArray(list)
    ? list.map((c: unknown) => (isRecord(c) ? c : {}))
    : [];
}

/** The form values for a filter or time control's YAML, or null for a control the dialog can't edit. */
export function draftFromYAML(raw: RawControl): ControlDraft | null {
  let kind: EditableControlKind;
  let field = "";
  if (typeof raw.filter === "string") {
    kind = ControlKind.Filter;
    field = raw.filter;
  } else if (raw.time === "range") {
    kind = ControlKind.TimeRange;
  } else if (raw.time === "grain") {
    kind = ControlKind.TimeGrain;
  } else {
    return null;
  }
  return {
    kind,
    field,
    options: stringList(raw.options),
    default: stringList(raw.default),
    multiple: raw.multiple === true,
    exclude: raw.exclude === true,
    label: typeof raw.label === "string" ? raw.label : "",
    name: typeof raw.name === "string" ? raw.name : "",
  };
}

/** The YAML for a draft. Keys of `existing` that the form doesn't own are kept. */
export function controlToYAML(
  draft: ControlDraft,
  existing: RawControl = {},
): RawControl {
  const res: RawControl = {};
  if (draft.kind === ControlKind.TimeRange) res.time = "range";
  else if (draft.kind === ControlKind.TimeGrain) res.time = "grain";
  else res.filter = draft.field;

  if (draft.name) res.name = draft.name;
  if (draft.label) res.label = draft.label;
  if (draft.options.length) res.options = draft.options;

  const multiple = draft.kind === ControlKind.Filter && draft.multiple;
  // Defaults must be among the options, if there are any.
  const defaults = draft.default.filter(
    (d) => !draft.options.length || draft.options.includes(d),
  );
  if (defaults.length) {
    res.default = multiple ? defaults : defaults[0];
    if (multiple && draft.exclude) res.exclude = true;
  }
  if (multiple) res.multiple = true;

  for (const [key, value] of Object.entries(existing)) {
    if (!MANAGED_KEYS.includes(key)) res[key] = value;
  }
  return res;
}

/** The name a control has when its YAML doesn't set one. Mirrors parseCanvasControl in the runtime. */
export function defaultControlName(raw: RawControl): string {
  if (typeof raw.name === "string" && raw.name) return raw.name;
  if (raw.time === "range") return "time_range";
  if (raw.time === "grain") return "time_grain";
  if (typeof raw.property === "string") {
    return raw.property.replaceAll(".", "_");
  }
  return typeof raw.filter === "string" ? raw.filter : "";
}

/**
 * Adds a filter or time control to a level. Returns the control's index in the level's list.
 */
export function addControl(
  doc: Document,
  path: YAMLPath,
  draft: ControlDraft,
): number {
  return appendControl(doc, path, controlToYAML(draft));
}

/**
 * Appends a control to a level's list. An item gets a `name` if it has none, since its controls
 * are addressed by it. A container's first control turns its frame on, so viewers see which
 * widgets the control changes; the author can turn it off again.
 */
function appendControl(
  doc: Document,
  path: YAMLPath,
  control: RawControl,
): number {
  const controls = readControls(doc, path);
  if (isItemPath(path)) {
    ensureItemName(doc, path);
  } else if (
    !controls.length &&
    isSeq(doc.getIn([...path, "rows"])) &&
    !doc.hasIn([...path, "frame"])
  ) {
    setKeyBeforeContent(doc, path, "frame", true);
  }
  setKeyBeforeContent(
    doc,
    path,
    "controls",
    doc.createNode([...controls, withUniqueName(control, controls)]),
  );
  return controls.length;
}

/**
 * Saves the dialog's form: a new control on `to` (`from` undefined), an edit of the control at
 * `from`, or its move to another level. The widgets at `ignoring` opt out of the control.
 */
export function saveControl(
  doc: Document,
  from: { path: YAMLPath; index: number } | undefined,
  to: YAMLPath,
  draft: ControlDraft,
  ignoring: YAMLPath[],
): void {
  let index: number;
  if (!from) {
    index = addControl(doc, to, draft);
  } else if (from.path.join("/") === to.join("/")) {
    updateControl(doc, to, from.index, draft);
    index = from.index;
  } else {
    index = moveControlToLevel(doc, from.path, from.index, to, draft);
  }
  if (isItemPath(to)) return;
  const saved = readControls(doc, to)[index];
  if (saved) setControlFollowers(doc, to, defaultControlName(saved), ignoring);
}

/** Replaces the control at an index of a level's list with the draft. */
export function updateControl(
  doc: Document,
  path: YAMLPath,
  index: number,
  draft: ControlDraft,
): void {
  const controls = readControls(doc, path);
  if (!controls[index]) return;
  const others = controls.filter((_, i) => i !== index);
  // Only this control is rewritten, so the others keep how they are written.
  doc.setIn(
    [...path, "controls", index],
    doc.createNode(
      withUniqueName(controlToYAML(draft, controls[index]), others),
    ),
  );
}

/**
 * Removes the control at an index. The `controls` key goes with the last control, and the
 * level's widgets stop naming the control in their `ignore_controls`.
 */
export function removeControl(
  doc: Document,
  path: YAMLPath,
  index: number,
): void {
  const controls = readControls(doc, path);
  if (!controls[index]) return;
  const name = defaultControlName(controls[index]);
  // An item's own `ignore_controls` names controls of its container or tab, not its own.
  for (const { path: itemPath, item } of isItemPath(path)
    ? []
    : levelItems(doc, path)) {
    const ignored = item.ignore_controls;
    if (Array.isArray(ignored) && ignored.includes(name)) {
      setIgnoredControls(
        doc,
        itemPath,
        stringList(ignored).filter((n) => n !== name),
      );
    }
  }
  if (controls.length === 1) {
    doc.deleteIn([...path, "controls"]);
  } else {
    doc.deleteIn([...path, "controls", index]);
  }
}

/** Moves a control one place up (-1) or down (1) in its level's list, which is the order viewers see. */
export function moveControl(
  doc: Document,
  path: YAMLPath,
  index: number,
  direction: -1 | 1,
): void {
  const node = doc.getIn([...path, "controls"]);
  const to = index + direction;
  if (!isSeq(node) || !node.items[index] || !node.items[to]) return;
  const [moved] = node.items.splice(index, 1);
  node.items.splice(to, 0, moved);
}

/**
 * Moves a filter or time control to another level, e.g. from a chart to its container, keeping its settings.
 * Returns the control's index at its new level.
 */
export function moveControlToLevel(
  doc: Document,
  from: YAMLPath,
  index: number,
  to: YAMLPath,
  draft: ControlDraft,
): number {
  const existing = readControls(doc, from)[index] ?? {};
  // Remove first, so the control's name is free at the new level.
  removeControl(doc, from, index);
  return appendControl(doc, to, controlToYAML(draft, existing));
}

/**
 * The levels whose controls apply to the item at a path: the item itself, then its container
 * or tab if it is in one.
 */
export function controlLevelsForItem(
  doc: Document | undefined,
  itemPath: YAMLPath,
): ControlLevelRef[] {
  const text = (path: YAMLPath) => {
    const value: unknown = doc?.getIn(path);
    return typeof value === "string" ? value : "";
  };
  const levels: ControlLevelRef[] = [
    { kind: "item", path: itemPath, name: text([...itemPath, "name"]) },
  ];
  const blockPath = itemPath.slice(0, 2);
  if (itemPath[2] === "tabs") {
    const tabPath = itemPath.slice(0, 4);
    levels.push({
      kind: "tab",
      path: tabPath,
      name: text([...tabPath, "label"]) || text([...tabPath, "name"]),
    });
  } else if (itemPath[2] === "rows") {
    levels.push({
      kind: "container",
      path: blockPath,
      name:
        text([...blockPath, "name"]) ||
        defaultBlockName("container", Number(blockPath[1])),
    });
  }
  return levels;
}

/** A widget a control of a level can change. */
export interface LevelItem {
  path: YAMLPath;
  name: string;
  /** The title as the YAML has it, or the name if the widget has none. */
  title: string;
  /** False when the widget opts out of the control with `ignore_controls`. */
  follows: boolean;
  /** True when the widget has a control of its own for the same thing, which it uses instead. */
  hasOwn: boolean;
}

/**
 * The widgets a control declared on a level can change, in canvas order: the item itself, or the
 * items of the container or tab that `applies` accepts a component spec of, each with whether it
 * follows the control. `applies` decides per kind, e.g. a filter needs the dimension in the
 * spec's metrics view.
 */
export function listLevelItems(
  doc: Document | undefined,
  path: YAMLPath,
  kind: EditableControlKind,
  field: string,
  controlName: string,
  applies: (spec: Record<string, unknown>) => boolean,
): LevelItem[] {
  const [targetKey, target] = controlTargetEntry(kind, field);
  const res: LevelItem[] = [];
  for (const { path: itemPath, item } of levelItems(doc, path)) {
    const own = isItemPath(path);
    const entries = Object.entries(item).filter(
      ([key, value]) => key !== "controls" && isRecord(value),
    );
    const specs = entries.map(([, value]) => value as Record<string, unknown>);
    if (!specs.some(applies)) continue;
    const ignore = item.ignore_controls;
    const name =
      typeof item.name === "string" ? item.name : (entries[0]?.[0] ?? "");
    const title = specs.find((spec) => typeof spec.title === "string")
      ?.title as string | undefined;
    res.push({
      path: itemPath,
      name,
      title: title?.trim() || name,
      follows:
        own ||
        !(
          ignore === true ||
          (Array.isArray(ignore) && ignore.includes(controlName))
        ),
      hasOwn:
        !own &&
        Array.isArray(item.controls) &&
        item.controls.some((c) => isRecord(c) && c[targetKey] === target),
    });
  }
  return res;
}

/**
 * Sets which widgets of a container or tab follow one of its controls: the items at `ignoring`
 * name it in their `ignore_controls`, and the others stop naming it. A widget that ignored every
 * control with `ignore_controls: true` and now follows this one ignores the others by name.
 */
export function setControlFollowers(
  doc: Document,
  levelPath: YAMLPath,
  controlName: string,
  ignoring: YAMLPath[],
): void {
  const ignoringKeys = new Set(ignoring.map((path) => path.join("/")));
  const others = readControls(doc, levelPath)
    .map(defaultControlName)
    .filter((name) => name !== controlName);
  for (const { path, item } of levelItems(doc, levelPath)) {
    const ignores = ignoringKeys.has(path.join("/"));
    const current = item.ignore_controls;
    if (current === true && ignores) continue;
    const names = (current === true ? others : stringList(current)).filter(
      (name) => name !== controlName,
    );
    if (ignores) names.push(controlName);
    if (names.join("\n") !== stringList(current).join("\n")) {
      setIgnoredControls(doc, path, names);
    }
  }
}

/** Writes the names an item lists in `ignore_controls`. The key goes with the last name. */
function setIgnoredControls(
  doc: Document,
  itemPath: YAMLPath,
  names: string[],
): void {
  if (names.length) {
    setKeyBeforeContent(
      doc,
      itemPath,
      "ignore_controls",
      doc.createNode(names),
    );
  } else if (doc.hasIn([...itemPath, "ignore_controls"])) {
    doc.deleteIn([...itemPath, "ignore_controls"]);
  }
}

/** The items of a level with their YAML paths: the item itself, or the items of a container's or tab's rows. */
function levelItems(
  doc: Document | undefined,
  path: YAMLPath,
): { path: YAMLPath; item: Record<string, unknown> }[] {
  const level = toJSON(doc?.getIn(path));
  if (!isRecord(level)) return [];
  if (isItemPath(path)) return [{ path, item: level }];
  const rows: unknown[] = Array.isArray(level.rows) ? level.rows : [];
  return rows.flatMap((row, r) => {
    const items: unknown[] =
      isRecord(row) && Array.isArray(row.items) ? row.items : [];
    return items.flatMap((item, i) =>
      isRecord(item) ? [{ path: [...path, "rows", r, "items", i], item }] : [],
    );
  });
}

/**
 * A lookup of the level's controls by what they change: for a kind and field, the name of the
 * first other control on the level that changes the same thing, or "" if there is none.
 * Two such controls on one level compete and only the first applies, so the runtime rejects the
 * second; the dialog offers only the kinds, fields and levels that are free.
 * `exceptName` is the control being edited.
 */
export function takenOnLevel(
  doc: Document | undefined,
  path: YAMLPath,
  exceptName = "",
): (kind: EditableControlKind, field: string) => string {
  const names = new Map<string, string>();
  for (const c of readControls(doc, path)) {
    const name = defaultControlName(c);
    if (name === exceptName) continue;
    for (const key of ["time", "filter"]) {
      const target = `${key}:${String(c[key])}`;
      if (typeof c[key] === "string" && !names.has(target)) {
        names.set(target, name);
      }
    }
  }
  return (kind, field) =>
    names.get(controlTargetEntry(kind, field).join(":")) ?? "";
}

/** The YAML key and value that say what a control of this kind changes, e.g. `time: range`. */
function controlTargetEntry(
  kind: EditableControlKind,
  field: string,
): [string, string] {
  if (kind === ControlKind.TimeRange) return ["time", "range"];
  if (kind === ControlKind.TimeGrain) return ["time", "grain"];
  return ["filter", field];
}

/** The property control of an item for one of its properties, with its index in the item's list. */
export function readPropertyControl(
  doc: Document | undefined,
  itemPath: YAMLPath,
  target: string,
): { index: number; control: RawControl } | null {
  const controls = readControls(doc, itemPath);
  const index = controls.findIndex((c) => c.property === target);
  return index < 0 ? null : { index, control: controls[index] };
}

/**
 * Lets viewers pick the fields of an item's property among `options`, or changes what an
 * existing property control for it offers. The fields the property holds are always offered,
 * since they are what viewers start from. The item gets a `name` if it has none.
 */
export function setPropertyControl(
  doc: Document,
  itemPath: YAMLPath,
  property: PropertyInput,
  settings: { options: string[]; label?: string; display?: FieldPickerDisplay },
): void {
  const controls = readControls(doc, itemPath);
  const existing = readPropertyControl(doc, itemPath, property.target);
  const shown = propertyFields(itemSpec(doc, itemPath), property.target);
  const options = [...new Set([...settings.options, ...shown])];
  const label = settings.label ?? existing?.control.label;
  const display = settings.display ?? existing?.control.display;

  const control: RawControl = { property: property.target };
  for (const [key, value] of Object.entries(existing?.control ?? {})) {
    if (
      !["property", "label", "display", "options", "multiple"].includes(key)
    ) {
      control[key] = value;
    }
  }
  if (label) control.label = label;
  if (display && !property.multiple) control.display = display;
  control.options = options;
  if (property.multiple) control.multiple = true;

  if (existing) {
    controls[existing.index] = control;
    doc.setIn([...itemPath, "controls"], doc.createNode(controls));
  } else {
    appendControl(doc, itemPath, control);
  }
}

/** The fields an item's property holds in the document, which is where its field picker starts. */
export function readPropertyFields(
  doc: Document | undefined,
  itemPath: YAMLPath,
  target: string,
): string[] {
  return doc ? propertyFields(itemSpec(doc, itemPath), target) : [];
}

/**
 * Sets the fields an item's property holds: one field, or a list for a property that takes
 * several. Entries of a list that carry settings of their own (a column's format, say) keep them.
 */
export function setPropertyFields(
  doc: Document,
  itemPath: YAMLPath,
  target: string,
  multiple: boolean,
  fields: string[],
): void {
  const type = itemComponentKey(doc, itemPath);
  if (!type || !target || !fields.length) return;
  const propertyPath = [...itemPath, type, ...target.split(".")];
  if (!multiple) {
    doc.setIn(propertyPath, fields[0]);
    return;
  }
  const current = toJSON(doc.getIn(propertyPath));
  const entries = new Map(
    (Array.isArray(current) ? current : [])
      .filter(isRecord)
      .map((entry) => [entry.name, entry]),
  );
  doc.setIn(
    propertyPath,
    doc.createNode(fields.map((field) => entries.get(field) ?? field)),
  );
}

/**
 * For a list property whose fields viewers pick: sets the fields on offer, in the order viewers
 * see them, and which of them show at the start. The widget's list keeps the fields that show,
 * with their settings; a field that no longer shows loses its entry there.
 */
export function setPickedFields(
  doc: Document,
  itemPath: YAMLPath,
  property: PropertyInput,
  options: string[],
  shown: string[],
): void {
  const start = options.filter((field) => shown.includes(field));
  if (!start.length) return;
  setPropertyFields(doc, itemPath, property.target, true, start);
  setPropertyControl(doc, itemPath, property, { options });
}

/**
 * After an edit of an item's spec: keeps each of its property controls offering the fields its
 * property now holds, so what the widget shows by default is always one of the choices, and
 * removes a property control whose property was cleared, or whose chart axis now draws several
 * measures (`fields`), where picking its one `field` would change nothing.
 */
export function syncPropertyControls(doc: Document, itemPath: YAMLPath): void {
  const spec = itemSpec(doc, itemPath);
  const controls = readControls(doc, itemPath);
  // Backwards, so removing a control doesn't shift the ones still to check.
  for (let index = controls.length - 1; index >= 0; index--) {
    const { property } = controls[index];
    if (typeof property !== "string") continue;
    const shown = propertyFields(spec, property);
    if (!shown.length || drawsSeveralFields(spec, property)) {
      removeControl(doc, itemPath, index);
      continue;
    }
    const options = stringList(controls[index].options);
    const missing = shown.filter((field) => !options.includes(field));
    if (missing.length) {
      doc.setIn(
        [...itemPath, "controls", index, "options"],
        doc.createNode([...options, ...missing]),
      );
    }
  }
}

/**
 * Writes what the controls are set to into the YAML as what viewers start from: a filter's or
 * time control's `default`, and for a property control the fields of the widget's property.
 * A filter's `default` is a list of values to include, or to exclude with `exclude: true`, so a
 * filter that matches text can't be written. Returns the controls that were written.
 */
export function saveControlDefaults(
  doc: Document,
  controls: AppliedControl[],
): AppliedControl[] {
  const saved: AppliedControl[] = [];
  for (const applied of controls) {
    const { control, path, filter } = applied;
    let { values } = applied;
    if (control.kind === ControlKind.Property) {
      if (!control.target || !values?.length) continue;
      setPropertyFields(doc, path, control.target, !!control.multiple, values);
      saved.push(applied);
      continue;
    }

    let exclude = false;
    if (control.kind === ControlKind.Filter) {
      const op = filter?.expr.cond?.op;
      const listed: unknown[] = getValuesInExpression(filter?.expr);
      exclude = op === V1Operation.OPERATION_NIN;
      // A list of values to include or exclude is all a `default` holds, and a null has no place in it.
      if (
        (filter && op !== V1Operation.OPERATION_IN && !exclude) ||
        listed.includes(null)
      ) {
        continue;
      }
      values = listed.map(String);
    }
    const index = readControls(doc, path).findIndex(
      (c) => defaultControlName(c) === control.name,
    );
    if (index < 0 || !values) continue;
    const controlPath = [...path, "controls", index];
    if (!values.length) {
      if (doc.hasIn([...controlPath, "default"])) {
        doc.deleteIn([...controlPath, "default"]);
      }
    } else {
      doc.setIn(
        [...controlPath, "default"],
        control.multiple ? doc.createNode(values) : values[0],
      );
    }
    if (exclude && values.length) {
      doc.setIn([...controlPath, "exclude"], true);
    } else if (doc.hasIn([...controlPath, "exclude"])) {
      doc.deleteIn([...controlPath, "exclude"]);
    }
    saved.push(applied);
  }
  return saved;
}

/**
 * Whether the chart axis behind a `<axis>.field` property draws several measures from its
 * `fields` list instead, as a multi-measure chart does.
 */
export function drawsSeveralFields(spec: unknown, target: string): boolean {
  const path = target.split(".");
  if (path.length < 2 || path[path.length - 1] !== "field") return false;
  let axis: unknown = spec;
  for (const key of path.slice(0, -1))
    axis = isRecord(axis) ? axis[key] : undefined;
  return isRecord(axis) && Array.isArray(axis.fields) && axis.fields.length > 0;
}

export function isItemPath(path: YAMLPath): boolean {
  return path[path.length - 2] === "items";
}

/** The key of an item's inline component (e.g. `kpi_grid`), or undefined if it has none. */
function itemComponentKey(doc: Document, path: YAMLPath): string | undefined {
  const item = toJSON(doc.getIn(path));
  return isRecord(item)
    ? Object.keys(item).find((key) => key !== "controls" && isRecord(item[key]))
    : undefined;
}

/** The spec of an item's inline component. */
function itemSpec(doc: Document, path: YAMLPath): unknown {
  const type = itemComponentKey(doc, path);
  return type ? toJSON(doc.getIn([...path, type])) : undefined;
}

/** Gives the item at a path a `name` if it has none: its component type, numbered if taken. */
function ensureItemName(doc: Document, path: YAMLPath): void {
  const current: unknown = doc.getIn([...path, "name"]);
  if (typeof current === "string" && current) return;

  const type = itemComponentKey(doc, path);
  const base = type && NAME_REGEX.test(type) ? type : "widget";
  setKeyBeforeContent(doc, path, "name", uniqueName(base, takenNames(doc)));
}

/** Sets `name` on a control whose name is taken by another control of its level. */
function withUniqueName(
  control: RawControl,
  siblings: RawControl[],
): RawControl {
  const taken = new Set(siblings.map(defaultControlName));
  const name = defaultControlName(control);
  if (!taken.has(name)) return control;

  // Insert the name after the key that says what the control changes.
  const [[targetKey, target], ...rest] = Object.entries(control).filter(
    ([key]) => key !== "name",
  );
  const kindSuffix =
    typeof control.filter === "string" ? `${name}_filter` : name;
  const unique = taken.has(kindSuffix) ? uniqueName(name, taken) : kindSuffix;
  return { [targetKey]: target, name: unique, ...Object.fromEntries(rest) };
}

/** Names of the canvas's items and blocks, which share the top level of the controls' URL keys. */
function takenNames(doc: Document): Set<string> {
  const names = new Set<string>();
  const root = toJSON(doc);
  if (!isRecord(root)) return names;
  const visitRows = (rows: unknown) => {
    if (!Array.isArray(rows)) return;
    for (const row of rows) {
      if (!isRecord(row)) continue;
      if (typeof row.name === "string") names.add(row.name);
      if (Array.isArray(row.items)) {
        for (const item of row.items) {
          if (isRecord(item) && typeof item.name === "string") {
            names.add(item.name);
          }
        }
      }
      if (Array.isArray(row.tabs)) {
        for (const tab of row.tabs) {
          if (isRecord(tab)) visitRows(tab.rows);
        }
      }
      visitRows(row.rows);
    }
  };
  visitRows(root.rows);
  return names;
}

function uniqueName(base: string, taken: Set<string>): string {
  if (!taken.has(base)) return base;
  let n = 2;
  while (taken.has(`${base}_${n}`)) n++;
  return `${base}_${n}`;
}

function toJSON(node: unknown): unknown {
  if (node && typeof node === "object" && "toJSON" in node) {
    return (node as { toJSON: () => unknown }).toJSON();
  }
  return node;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function stringList(value: unknown): string[] {
  if (Array.isArray(value)) return value.map(String);
  if (value === undefined || value === null || value === "") return [];
  return [String(value)];
}
