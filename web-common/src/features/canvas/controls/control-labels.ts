import {
  getValuesInExpression,
  isSubqueryExpression,
  matchExpressionByName,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { getRangeLabel } from "@rilldata/web-common/features/dashboards/time-controls/new-time-controls";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { V1TimeGrainToDateTimeUnit } from "@rilldata/web-common/lib/time/new-grains";
import {
  V1Operation,
  type V1CanvasControl,
  type V1Expression,
  type V1MetricsView,
  type V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import { get } from "svelte/store";
import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
import { propertyFields } from "./apply-fields";
import {
  ControlKind,
  isControlSet,
  type AppliedControl,
  type ControlFilter,
} from "./controls";

/** Looks up the display name of a measure or dimension. */
export type FieldLabel = (name: string) => string;

/** What a control of a kind lets viewers choose, e.g. "Time range". */
export function controlKindLabel(kind: string | undefined): string {
  switch (kind) {
    case ControlKind.Filter:
      return m.canvas_control_kind_filter();
    case ControlKind.TimeRange:
      return m.canvas_control_kind_time_range();
    case ControlKind.TimeGrain:
      return m.canvas_control_kind_time_grain();
    default:
      return m.canvas_control_kind_property();
  }
}

/** What viewers read for one option of a property or time control: a field's display name, "Last 7 days", "Week". */
export function controlOptionLabel(
  control: V1CanvasControl,
  value: string,
  fieldLabel: FieldLabel,
): string {
  switch (control.kind) {
    case ControlKind.Property:
      return fieldLabel(value);
    case ControlKind.TimeRange:
      return timeRangeLabel(value);
    case ControlKind.TimeGrain:
      return value.charAt(0).toUpperCase() + value.slice(1);
    default:
      return value;
  }
}

/** "Last 7 days" for P7D, "Month to date" for rill-MTD; the raw value if it has no label. */
export function timeRangeLabel(range: string): string {
  const label = getRangeLabel(range);
  return label === m.time_custom() ? range : label;
}

/**
 * The label shown next to a control: its `label`, or the dimension's name for a filter and
 * "Time range" or "Time grain" for a time control. Empty for a field picker without a label,
 * since its options speak for themselves.
 */
export function controlLabel(
  control: V1CanvasControl,
  fieldLabel: FieldLabel,
): string {
  if (control.label) return control.label;
  switch (control.kind) {
    case ControlKind.Filter:
      return fieldLabel(control.target ?? "");
    case ControlKind.Property:
      return "";
    default:
      return controlKindLabel(control.kind);
  }
}

/** What the widgets of a time control show while it isn't set, by control kind. */
export type InheritedTime = Partial<Record<string, string>>;

/**
 * The filter bar's condition on a dimension, which a filter control that isn't set leaves in
 * place: the widget then shows what the filter bar filters.
 */
export type InheritedFilter = (dimension: string) => ControlFilter | undefined;

/** The filter bar's condition on a dimension in a metrics view's filter, if it has one. */
export function filterBarCondition(
  where: V1Expression | undefined,
  dimension: string,
): ControlFilter | undefined {
  if (where?.cond?.op !== V1Operation.OPERATION_AND) return undefined;
  const expr = where.cond.exprs?.find(
    (e) => matchExpressionByName(e, dimension) && !isSubqueryExpression(e),
  );
  return expr ? { expr, inList: false } : undefined;
}

/** The time range and grain a time filter state holds, in the terms of time controls' options. */
export function inheritedTime(time: {
  timeRange?: string;
  timeGrain?: V1TimeGrain;
}): InheritedTime {
  return {
    [ControlKind.TimeRange]: time.timeRange,
    [ControlKind.TimeGrain]: time.timeGrain
      ? V1TimeGrainToDateTimeUnit[time.timeGrain]
      : undefined,
  };
}

/**
 * What a control is set to in a few words, as a filter chip shows it: "Acme" or "Acme +2 others".
 * A control that isn't set reads what its widgets show without it: for a filter, the filter
 * bar's condition on its dimension when `inheritedFilter` tells, and "All" when there is none;
 * for a time control, the range or grain `inherited` tells, and "Inherit from canvas" otherwise.
 */
export function controlSummary(
  {
    control,
    values,
    filter,
  }: Pick<AppliedControl, "control" | "values" | "filter">,
  fieldLabel: FieldLabel,
  inherited?: InheritedTime,
  inheritedFilter?: InheritedFilter,
): string {
  if (control.kind === ControlKind.Filter) {
    return filterSummary(filter ?? inheritedFilter?.(control.target ?? ""));
  }
  const inheritedValue = inherited?.[control.kind ?? ""];
  const shown = values?.length
    ? values
    : inheritedValue
      ? [inheritedValue]
      : [];
  if (!shown.length) return m.canvas_inherit_from_canvas();
  return listSummary(
    shown.map((value) => controlOptionLabel(control, value, fieldLabel)),
  );
}

/**
 * A control as text, "Metric: Impressions", where there is nothing to click: in exports. A
 * control without a label is named for its kind, e.g. "Time range". See controlSummary.
 */
export function controlText(
  applied: Pick<AppliedControl, "control" | "values" | "filter">,
  fieldLabel: FieldLabel,
  inherited?: InheritedTime,
): string {
  const label =
    controlLabel(applied.control, fieldLabel) ||
    controlKindLabel(applied.control.kind);
  return `${label}: ${controlSummary(applied, fieldLabel, inherited)}`;
}

function filterSummary(filter: ControlFilter | undefined): string {
  const cond = filter?.expr.cond;
  switch (cond?.op) {
    case V1Operation.OPERATION_IN:
    case V1Operation.OPERATION_NIN: {
      const values = listSummary(
        getValuesInExpression(filter?.expr).map((v) =>
          v === null ? m.canvas_control_null() : String(v),
        ),
      );
      return cond.op === V1Operation.OPERATION_IN
        ? values
        : m.canvas_control_filter_exclude({ values });
    }
    case V1Operation.OPERATION_LIKE:
    case V1Operation.OPERATION_NLIKE: {
      const pattern: unknown = cond.exprs?.[1]?.val;
      const text = (typeof pattern === "string" ? pattern : "").replace(
        /^%|%$/g,
        "",
      );
      return cond.op === V1Operation.OPERATION_LIKE
        ? m.canvas_control_filter_contains({ text })
        : m.canvas_control_filter_not_contains({ text });
    }
    default:
      return m.canvas_control_all();
  }
}

function listSummary(labels: string[]): string {
  if (labels.length <= 1) return labels[0] ?? "";
  return `${labels[0]} ${m.dashboard_others({ count: labels.length - 1 })}`;
}

/**
 * A widget's title or description with each `{control_name}` replaced by what that control
 * shows, so "{measure} by device" reads "Impressions by device" once a viewer picks Impressions.
 * `controls` are the controls in effect for the widget, `spec` its YAML spec, which holds the
 * fields a property control shows on its default, and `inherited` and `inheritedFilter` what the
 * widget shows while a time or filter control isn't set. Braces that don't name a control are
 * left alone.
 *
 * Placeholders use single braces on purpose: they are filled in the browser from what a viewer
 * picked, while `{{ }}` templates are resolved by the runtime before the page sees the canvas.
 */
export function fillControlPlaceholders(
  text: string | undefined,
  controls: AppliedControl[],
  spec: unknown,
  fieldLabel: FieldLabel,
  inherited?: InheritedTime,
  inheritedFilter?: InheritedFilter,
): string | undefined {
  if (!text || !controls.length || !text.includes("{")) return text;
  return text.replace(
    /\{([a-zA-Z_][a-zA-Z0-9_]*)\}/g,
    (match: string, name: string) => {
      // The control that is set, where the widget's own and its container's share a name.
      const named = controls.filter((c) => c.control.name === name);
      const applied = named.find(isControlSet) ?? named[0];
      if (!applied) return match;
      const { control } = applied;
      const values =
        applied.values ??
        (control.kind === ControlKind.Property
          ? propertyFields(spec, control.target ?? "")
          : null);
      return controlSummary(
        { ...applied, values },
        fieldLabel,
        inherited,
        inheritedFilter,
      );
    },
  );
}

/** A component's title or description as viewers read it now (see fillControlPlaceholders), for exports. */
export function componentText(
  component: BaseCanvasComponent<any>,
  text: unknown,
): string {
  if (typeof text !== "string") return "";
  const labels = controlFieldLabels(get(component.parent._metricsViews));
  const where = get(
    component.parent.expressionFilterManager.getExprStoreForMetricsView(
      component.metricsViewName,
    ),
  ).expr;
  return (
    fillControlPlaceholders(
      text,
      get(component.textControls),
      get(component.specStore),
      (name) => labels.get(name) ?? name,
      inheritedTime(component.localTimeFilterManager),
      (dimension) => filterBarCondition(where, dimension),
    ) ?? ""
  );
}

/** First display name for each field in the canvas's metrics views. */
/**
 * A field's display name, where the metrics view's time dimension reads "Time" unless it has a
 * display name of its own, as in the editor's field menus.
 */
export function timeFieldLabel(
  name: string,
  displayName: string | undefined,
  timeDimension: string | undefined,
): string {
  if (displayName && displayName !== name) return displayName;
  return name === timeDimension ? m.canvas_field_time() : name;
}

export function controlFieldLabels(
  metricsViews: Record<string, V1MetricsView | undefined>,
): Map<string, string> {
  const labels = new Map<string, string>();
  for (const view of Object.values(metricsViews)) {
    const spec = view?.state?.validSpec;
    for (const field of [
      ...(spec?.measures ?? []),
      ...(spec?.dimensions ?? []),
    ]) {
      if (!field.name || labels.has(field.name)) continue;
      labels.set(
        field.name,
        timeFieldLabel(field.name, field.displayName, spec?.timeDimension),
      );
    }
  }
  return labels;
}
