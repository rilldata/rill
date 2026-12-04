import { page } from "$app/state";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants.ts";
import {
  type V1Expression,
  V1Operation,
} from "@rilldata/web-common/runtime-client";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
import {
  createInExpression,
  createLikeExpression,
  getValuesInExpression,
  maybeConvertEqualityToInExpressions,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters.ts";
import type { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
import { getDimensionDisplayName } from "@rilldata/web-common/features/dashboards/filters/getDisplayName.ts";
import type {
  FilterChangeSource,
  FilterEventEmitter,
} from "@rilldata/web-common/features/dashboards/filters/filter-events.ts";
import type { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";

export class DimensionFilterManager {
  public expr: V1Expression | undefined = $state(undefined);
  // String representation of the filter expression. Used to check duplicate expressions across metrics views.
  public param: string = $state("");

  public mode = $state(DimensionFilterMode.Select);
  public selectedValues = $state<string[]>([]);
  public inputText = $state("");
  public exclude = $state(false);

  // A condition the chip has no mode for, `publisher GT 'x'` for example, kept verbatim.
  // It is applied and written back as is until an edit replaces it with a selection.
  private rawExpr: V1Expression | undefined;
  private oldMode: DimensionFilterMode;
  // Cause of the change currently being applied. See `runWithSource`.
  private activeSource: FilterChangeSource;

  public constructor(
    public readonly name: string,
    public readonly label: string,
    initExpr: V1Expression = createInExpression(name, []),
    isInList: boolean = false,
    // Filter dropdown doesnt immediately apply changes.
    // This marks this manager as ephemeral, it will not notify about mode changes.
    private readonly ephemeral: boolean = false,
    // Emitter shared by every manager under an `ExpressionFilterManager`.
    // A manager built outside one, the ephemeral clone for the dropdown for example, has none.
    private readonly events: FilterEventEmitter | undefined = undefined,
    // Dashboard config the filter follows: whether it is single-select, and whether it is required.
    // A canvas control has no required filters, so it leaves `isRequiredFilter` out.
    private readonly yamlConfigProvider:
      | (Pick<YAMLConfigProvider, "isSingleSelectFilter"> &
          Partial<Pick<YAMLConfigProvider, "isRequiredFilter">>)
      | undefined = undefined,
  ) {
    this.reconcile(initExpr, isInList ? [name] : []);
  }

  /**
   * A single-select filter holds at most one value, in Select mode.
   * `commit` narrows any other state to that, so every way of changing the filter respects it:
   * picking a value from a chart, leaderboard or table replaces the current one,
   * and a URL or bookmark with several values keeps the last one.
   *
   * A picked value is included. A filter that excludes values, from a link or a default filter,
   * keeps excluding the last of them: including it instead would show the opposite of the filter.
   * A required filter drops the exclude instead and asks for a value: the exclude would meet the
   * requirement while showing every other value, which a required single-select filter exists to prevent.
   */
  public isSingleSelect() {
    return Boolean(this.yamlConfigProvider?.isSingleSelectFilter(this.name));
  }

  private isRequired() {
    return Boolean(this.yamlConfigProvider?.isRequiredFilter?.(this.name));
  }

  public static createForMetricsViews(
    metricsViewsProvider: MetricsViewsProvider,
    name: string,
    {
      initExpr,
      isInList,
      events,
      yamlConfigProvider,
    }: {
      initExpr?: V1Expression;
      isInList?: boolean;
      events?: FilterEventEmitter;
      yamlConfigProvider?: YAMLConfigProvider;
    } = {},
  ) {
    const dimensionSpecs = metricsViewsProvider.dimensionSpecs[name];
    if (!dimensionSpecs) return undefined;
    const dimensionSpec = Object.values(dimensionSpecs)[0];
    if (!dimensionSpec) return undefined;

    return new DimensionFilterManager(
      name,
      getDimensionDisplayName(dimensionSpec),
      initExpr,
      isInList,
      false, // not ephemeral
      events,
      yamlConfigProvider,
    );
  }

  public reconcile(expr: V1Expression, inList: string[]) {
    let initMode: DimensionFilterMode = DimensionFilterMode.Select;
    let initSelectedValues: string[] = [];
    let initInputText: string = "";
    let initExclude: boolean = false;
    let initRawExpr: V1Expression | undefined = undefined;

    // `=` is a single value selection and `!=` its exclude form.
    expr = maybeConvertEqualityToInExpressions(expr);
    const op = expr.cond?.op;
    if (op === V1Operation.OPERATION_IN || op === V1Operation.OPERATION_NIN) {
      initMode = inList.includes(this.name)
        ? DimensionFilterMode.InList
        : DimensionFilterMode.Select;
      initSelectedValues = getValuesInExpression(expr);
      initExclude = op === V1Operation.OPERATION_NIN;
    } else if (
      op === V1Operation.OPERATION_LIKE ||
      op === V1Operation.OPERATION_NLIKE
    ) {
      initMode = DimensionFilterMode.Contains;
      initInputText = sanitizeSearchText(
        expr.cond?.exprs?.[1]?.val?.toString?.() ?? "",
      );
      initExclude = op === V1Operation.OPERATION_NLIKE;
    } else if (op) {
      initRawExpr = expr;
    }

    this.mode = initMode;
    this.oldMode = initMode;
    this.selectedValues = initSelectedValues;
    this.inputText = initInputText;
    this.exclude = initExclude;
    this.rawExpr = initRawExpr;
    this.commit(false);
  }

  public clone() {
    const cloned = new DimensionFilterManager(
      this.name,
      this.label,
      this.expr,
      this.mode === DimensionFilterMode.InList,
      true,
      undefined,
      this.yamlConfigProvider,
    );
    if (!this.expr) {
      // If expr is empty then these fields get lost
      cloned.mode = this.mode;
      cloned.exclude = this.exclude;
    }
    return cloned;
  }

  public apply(dimensionManager: DimensionFilterManager) {
    this.rawExpr = dimensionManager.rawExpr;
    this.mode = dimensionManager.mode;
    this.selectedValues = [...dimensionManager.selectedValues];
    this.inputText = dimensionManager.inputText;
    this.exclude = dimensionManager.exclude;
    this.commit();
  }

  public setSelectedValues(dimensionValues: string[], exclude: boolean) {
    this.rawExpr = undefined;
    this.mode = DimensionFilterMode.Select;
    this.selectedValues = dimensionValues;
    this.inputText = "";
    this.exclude = exclude;
    this.commit();
  }

  public toggleValue(dimensionValue: string, isExclusiveFilter: boolean) {
    this.rawExpr = undefined;
    this.leaveContainsMode();
    const inIdx = this.selectedValues.findIndex((v) => v === dimensionValue);

    if (inIdx === -1) {
      // A single-select filter includes the value picked, even while it excludes one from a link.
      if (this.isSingleSelect()) this.exclude = false;
      if (isExclusiveFilter) {
        this.selectedValues = [dimensionValue];
      } else {
        this.selectedValues = [...this.selectedValues, dimensionValue];
      }
    } else {
      this.selectedValues = this.selectedValues.toSpliced(inIdx, 1);
    }
    this.commit();
  }

  public appendSelectedValues(dimensionValues: string[]) {
    this.rawExpr = undefined;
    this.leaveContainsMode();
    const newValues = dimensionValues.filter(
      (v) => !this.selectedValues.includes(v),
    );
    // A single-select filter includes the value picked, as in `toggleValue`.
    if (newValues.length && this.isSingleSelect()) this.exclude = false;
    this.selectedValues = [...this.selectedValues, ...newValues];
    this.commit();
    // A single-select filter keeps only one of them.
    return newValues.filter((v) => this.selectedValues.includes(v));
  }

  public removeSelectedValues(dimensionValues: string[]) {
    this.rawExpr = undefined;
    this.selectedValues = this.selectedValues.filter(
      (v) => !dimensionValues.includes(v),
    );
    this.commit();
  }

  /**
   * Click to filter (charts, tables, leaderboards, search) selects concrete values,
   * which a Contains filter cannot hold. So the filter converts to Select,
   * and `commit` reports the conversion.
   * Contains mode keeps no selected values, so the clicked value becomes the whole selection.
   */
  private leaveContainsMode() {
    if (this.mode !== DimensionFilterMode.Contains) return;
    this.mode = DimensionFilterMode.Select;
    this.inputText = "";
  }

  public setInList(values: string[], exclude: boolean) {
    this.rawExpr = undefined;
    this.mode = DimensionFilterMode.InList;
    this.selectedValues = values;
    this.inputText = "";
    this.exclude = exclude;
    this.commit();
  }

  public setContainsText(searchText: string, exclude: boolean) {
    this.rawExpr = undefined;
    this.mode = DimensionFilterMode.Contains;
    this.selectedValues = [];
    this.inputText = searchText;
    this.exclude = exclude;
    this.commit();
  }

  public toggleExclude() {
    this.rawExpr = undefined;
    this.exclude = !this.exclude;
    this.commit();
  }

  public clear() {
    this.rawExpr = undefined;
    this.selectedValues = [];
    this.inputText = "";
    this.commit();
  }

  /**
   * Runs `fn` with `source` recorded as the cause of whatever it changes.
   * The filter bar mutates the managers directly, so only the callers that are not
   * the filter bar, a chart click to filter for example, have a source to record.
   */
  public runWithSource<T>(source: FilterChangeSource, fn: () => T): T {
    this.activeSource = source;
    try {
      return fn();
    } finally {
      this.activeSource = undefined;
    }
  }

  /**
   * Narrows a single-select filter the config arrived for after it was parsed.
   * The viewer didn't change the filter, so this reports nothing; it returns whether the filter changed,
   * and the caller writes the narrowed filter in place of the one in the url.
   */
  public enforceSingleSelect() {
    if (!this.isSingleSelect() || this.holdsSingleValue()) return false;
    this.commit(false);
    return true;
  }

  /** Whether `commit` leaves a single-select filter as it is. */
  private holdsSingleValue() {
    if (this.rawExpr || this.mode !== DimensionFilterMode.Select) return false;
    if (this.exclude) {
      return this.selectedValues.length === 1 && !this.isRequired();
    }
    return this.selectedValues.length <= 1;
  }

  public commit(notify: boolean = true) {
    if (this.isSingleSelect()) {
      // The value picked last wins: click to filter appends the clicked value.
      this.rawExpr = undefined;
      this.mode = DimensionFilterMode.Select;
      this.selectedValues = this.selectedValues.slice(-1);
      this.inputText = "";
      // An exclude keeps excluding its value, unless the filter is required. See `isSingleSelect`.
      if (this.exclude && this.isRequired()) this.selectedValues = [];
      // Without a value there is nothing to exclude, so the chip goes back to picking one.
      if (!this.selectedValues.length) this.exclude = false;
    }

    switch (this.mode) {
      case DimensionFilterMode.Select:
        if (
          this.oldMode !== DimensionFilterMode.Select &&
          !this.ephemeral &&
          notify
        ) {
          eventBus.emit("notification", {
            message: m.filter_converted_to_select(),
            link: {
              text: m.common_undo(),
              href: page.url.href,
            },
          });
        }
      // eslint-disable-next-line no-fallthrough
      case DimensionFilterMode.InList:
        this.expr = this.selectedValues.length
          ? createInExpression(this.name, this.selectedValues, this.exclude)
          : undefined;
        break;

      case DimensionFilterMode.Contains:
        this.expr = this.inputText
          ? createLikeExpression(this.name, `%${this.inputText}%`, this.exclude)
          : undefined;
        break;
    }
    // A condition the chip has no mode for is applied as it was parsed.
    if (this.rawExpr) this.expr = this.rawExpr;
    this.oldMode = this.mode;

    this.param = this.expr
      ? convertExpressionToFilterParam(
          this.expr,
          this.mode === DimensionFilterMode.InList ? [this.name] : [],
        )
      : "";

    // `notify` is false while the filter param is being parsed, which rebuilds every manager.
    // Reporting those would make the filter that is already applied look like a fresh change.
    if (notify) {
      this.events?.emit("filter-changed", { source: this.activeSource });
    }
  }
}

export function sanitizeSearchText(searchText: string) {
  return searchText.replace(/^%/, "").replace(/%$/, "");
}
