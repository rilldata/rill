import {
  createAndExpression,
  createInExpression,
  isSubqueryExpression,
  matchExpressionByName,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils";
import { convertStringFilterValue } from "@rilldata/web-common/features/dashboards/stores/correct-explore-state";
import { getTimeZoneOfRange } from "@rilldata/web-common/features/dashboards/url-state/time-ranges/parser";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params";
import {
  V1Operation,
  type MetricsViewSpecDimension,
  type V1Expression,
} from "@rilldata/web-common/runtime-client";
import { TIME_FILTER_INHERIT } from "../components/time-filters";
import { ControlKind, type AppliedControl } from "./controls";

/**
 * The filter bar's `where` for a component with its filter controls applied. A control that is
 * set replaces the filter bar's conditions on its dimension, so the nearest level decides what
 * the widget shows; a control that isn't set leaves them alone. A control's `options` keep its
 * condition within the allowed values, e.g. when viewers exclude one of them.
 * dimensionOf gives the component's metrics view's dimension by name; a control whose dimension
 * it lacks doesn't apply.
 */
export function applyControlFilters(
  where: V1Expression | undefined,
  controls: AppliedControl[],
  dimensionOf: (name: string) => MetricsViewSpecDimension | undefined,
): V1Expression | undefined {
  for (const { control, filter } of controls) {
    const dimension = control.target;
    if (control.kind !== ControlKind.Filter || !filter || !dimension) continue;
    const spec = dimensionOf(dimension);
    if (!spec) continue;
    const type = spec.dataType?.code;

    // Only the conditions of a conjunction can be taken out without changing the others.
    const kept =
      where?.cond?.op === V1Operation.OPERATION_AND
        ? (where.cond.exprs ?? []).filter(
            (e) =>
              !matchExpressionByName(e, dimension) || isSubqueryExpression(e),
          )
        : where
          ? [where]
          : [];
    const options = control.options ?? [];
    where = createAndExpression([
      ...kept,
      withDimensionType(filter.expr, type),
      ...(options.length
        ? [withDimensionType(createInExpression(dimension, options), type)]
        : []),
    ]);
  }
  return where;
}

/**
 * A condition with the string values of its IN or NOT IN list in the dimension's type, as the
 * filter bar writes numbers and booleans. A control's `options` and `default` come from YAML as
 * strings, which engines without implicit casts can't compare with a number or boolean column.
 */
export function withDimensionType(
  expr: V1Expression,
  typeCode: string | undefined,
): V1Expression {
  const op = expr.cond?.op;
  if (
    !typeCode ||
    (op !== V1Operation.OPERATION_IN && op !== V1Operation.OPERATION_NIN)
  ) {
    return expr;
  }
  return {
    ...expr,
    cond: {
      ...expr.cond,
      // The first expression is the dimension.
      exprs: expr.cond?.exprs?.map((e, i) =>
        i === 0 || typeof e.val !== "string"
          ? e
          : { ...e, val: convertStringFilterValue(e.val, typeCode) },
      ),
    },
  };
}

/**
 * A component's `time_filters` with its time controls applied: a time range control replaces
 * `tr`, and a time grain control replaces `grain`. `withAsOf` gives a control's range the canvas's
 * "as of" setting, so "Last 7 days" covers the same days in a control as in the filter bar. A range picked through a control keeps the
 * canvas comparison unless the YAML says otherwise, like a range picked in the editor does.
 * A range that names a zone (`... tz Asia/Kathmandu`) also sets `tz`, which is how the time state
 * writes that zone back, so withoutTimeControls can tell it came from the control. A `tz` the
 * YAML sets wins over it, as it does in the time state.
 */
export function applyTimeControls(
  timeFilters: string,
  controls: AppliedControl[],
  withAsOf: (range: string) => string = (range) => range,
): URLSearchParams {
  const params = new URLSearchParams(timeFilters);
  for (const { control, values } of controls) {
    const value = values?.[0];
    if (typeof value !== "string" || !value) continue;
    if (control.kind === ControlKind.TimeRange) {
      params.set(ExploreStateURLParams.TimeRange, withAsOf(value));
      const zone = getTimeZoneOfRange(value);
      if (zone && !params.has(ExploreStateURLParams.TimeZone)) {
        params.set(ExploreStateURLParams.TimeZone, zone);
      }
      if (!params.has(ExploreStateURLParams.ComparisonTimeRange)) {
        params.set(
          ExploreStateURLParams.ComparisonTimeRange,
          TIME_FILTER_INHERIT,
        );
      }
    } else if (control.kind === ControlKind.TimeGrain) {
      params.set(ExploreStateURLParams.TimeGrain, value);
    }
  }
  return params;
}

/**
 * The time filter params to write back to a component's YAML after its time state changed,
 * without what its time controls applied: a param a control set keeps its YAML value,
 * unless the change replaced the control's value.
 * `shown` are the params the time state was given, and `yaml` the params from the YAML alone.
 */
export function withoutTimeControls(
  changed: URLSearchParams,
  shown: URLSearchParams,
  yaml: URLSearchParams,
): URLSearchParams {
  const params = new URLSearchParams(changed);
  for (const key of new Set([...shown.keys(), ...yaml.keys()])) {
    const shownValue = shown.get(key);
    if (shownValue === yaml.get(key) || changed.get(key) !== shownValue) {
      continue;
    }
    const value = yaml.get(key);
    if (value === null) params.delete(key);
    else params.set(key, value);
  }
  return params;
}
