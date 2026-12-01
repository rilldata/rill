import { getValuesInExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { getRangeLabel } from "@rilldata/web-common/features/dashboards/time-controls/new-time-controls";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { V1TimeGrainToDateTimeUnit } from "@rilldata/web-common/lib/time/new-grains";
import {
  V1Operation,
  type V1CanvasControl,
  type V1MetricsView,
  type V1TimeGrain,
} from "@rilldata/web-common/runtime-client";
import { get } from "svelte/store";
import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
import { propertyFields } from "./apply-fields";
import {
  ControlKind,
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
 * The option of a time control that reads the same as what its widgets inherit, if there is
 * one. The same range can be written in more than one way (`P7D`, `7D as of latest/D+1D`), so
 * options are matched by what viewers read.
 */
export function inheritedOption(
  control: V1CanvasControl,
  inherited: string | undefined,
): string | undefined {
  if (!inherited) return undefined;
  const reads = (value: string) =>
    controlOptionLabel(control, value, (name) => name).toLowerCase();
  return control.options?.find(
    (option) => option === inherited || reads(option) === reads(inherited),
  );
}

/**
 * What a control is set to in a few words, as a filter chip shows it: "Acme" or "Acme +2 others".
 * A filter that isn't set reads "All". A time control that isn't set reads what its widgets
 * inherit when `inherited` tells, and "Inherit from canvas" otherwise.
 */
export function controlSummary(
  {
    control,
    values,
    filter,
  }: Pick<AppliedControl, "control" | "values" | "filter">,
  fieldLabel: FieldLabel,
  inherited?: InheritedTime,
): string {
  if (control.kind === ControlKind.Filter) return filterSummary(filter);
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
 * fields a property control shows on its default, and `inherited` the time range and grain the
 * widget shows while a time control isn't set. Braces that don't name a control are left alone.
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
): string | undefined {
  if (!text || !controls.length || !text.includes("{")) return text;
  return text.replace(
    /\{([a-zA-Z_][a-zA-Z0-9_]*)\}/g,
    (match: string, name: string) => {
      const applied = controls.find((c) => c.control.name === name);
      if (!applied) return match;
      const { control } = applied;
      const values =
        applied.values ??
        (control.kind === ControlKind.Property
          ? propertyFields(spec, control.target ?? "")
          : null);
      return controlSummary({ ...applied, values }, fieldLabel, inherited);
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
  return (
    fillControlPlaceholders(
      text,
      get(component.controls),
      get(component.specStore),
      (name) => labels.get(name) ?? name,
      inheritedTime(component.localTimeFilterManager),
    ) ?? ""
  );
}

/** First display name for each field in the canvas's metrics views. */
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
      if (field.name && !labels.has(field.name))
        labels.set(field.name, field.displayName || field.name);
    }
  }
  return labels;
}
