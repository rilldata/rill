import {
  MetricsViewSpecDimensionType,
  type V1Expression,
  V1Operation,
} from "@rilldata/web-common/runtime-client";
import { DimensionFilterManager } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterManager.svelte.ts";
import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants.ts";
import { MeasureFilterManager } from "@rilldata/web-common/features/dashboards/filters/measure-filters/MeasureFilterManager.svelte.ts";
import { stripMeasureSuffix } from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry.ts";
import type {
  MetricsViewName,
  MetricsViewsProvider,
} from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
import {
  createAndExpression,
  createOrExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters.ts";
import type { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
import type { FilterEventEmitter } from "@rilldata/web-common/features/dashboards/filters/filter-events.ts";
import { getSingleFieldError } from "@rilldata/web-common/features/dashboards/url-state/error-message-helpers.ts";

export type DimensionOrMeasureManager =
  | DimensionFilterManager
  | MeasureFilterManager;
export type AnyManager = DimensionOrMeasureManager | JoinerFilterManager;
export type AllManagers = {
  dimensionManagers: DimensionFilterManager[];
  measureManagers: MeasureFilterManager[];
  joinerManagers: JoinerFilterManager[];
};

/**
 * Manager for an AND/OR expression.
 */
export class JoinerFilterManager {
  public expr: Record<MetricsViewName, V1Expression>;
  public dimensionOnlyExpr: Record<MetricsViewName, V1Expression>;
  // String representation of the filter expression. Used to check duplicate expressions across metrics views.
  public param: Record<MetricsViewName, string>;

  public managers: AllManagers;
  public managerLookup: Record<
    string,
    (DimensionFilterManager | MeasureFilterManager)[]
  >;
  // Dimensions currently filtered in "In List" mode, which have their own param syntax.
  public inListDimensions: string[];

  public constructor(
    private readonly metricsViewsProvider: MetricsViewsProvider,
    private readonly yamlConfigProvider: YAMLConfigProvider | undefined,
    public type:
      | typeof V1Operation.OPERATION_AND
      | typeof V1Operation.OPERATION_OR,
    managers: AllManagers,
    private readonly events: FilterEventEmitter | undefined,
  ) {
    this.managers = $state(managers);

    this.expr = $derived(
      this.buildExpression(
        this.managers,
        this.metricsViewsProvider.metricsViewNames,
        false,
      ),
    );
    this.dimensionOnlyExpr = $derived(
      this.buildExpression(
        this.managers,
        this.metricsViewsProvider.metricsViewNames,
        true,
      ),
    );

    this.managerLookup = $derived(this.buildManagerLookup());
    // `inList` is what the param was parsed with. The chips can change the mode afterwards without
    // changing the expression, so the param follows the modes the managers hold right now.
    this.inListDimensions = $derived(
      Object.values(this.managerLookup)
        .flat()
        .filter(
          (manager) =>
            manager instanceof DimensionFilterManager &&
            manager.mode === DimensionFilterMode.InList,
        )
        .map((manager) => manager.name),
    );
    this.param = $derived.by(() =>
      Object.fromEntries(
        this.metricsViewsProvider.metricsViewNames.map((mvName) => [
          mvName,
          this.expr[mvName]
            ? convertExpressionToFilterParam(
                this.expr[mvName],
                this.inListDimensions,
              )
            : "",
        ]),
      ),
    );
  }

  /**
   * Parses an expression into managers.
   * Conditions on fields the metrics views do not define, or the dashboard does not expose, are dropped and returned as errors,
   * with the messages `convertURLSearchParamsToExploreState` uses.
   * `depth` is that of `expr` in the top level expression: only the top level joiner adds the required and pinned filters.
   */
  public static parse(
    metricsViewsProvider: MetricsViewsProvider,
    expr: V1Expression | undefined,
    dimensionsWithInlistFilter: string[],
    yamlConfigProvider: YAMLConfigProvider | undefined,
    events: FilterEventEmitter | undefined,
    depth = 0,
  ): { manager: AnyManager | undefined; errors: Error[] } {
    const op = expr?.cond?.op;
    if (op === V1Operation.OPERATION_AND || op === V1Operation.OPERATION_OR) {
      const { managers, errors } = this.parseJoinerExpressionManagers(
        metricsViewsProvider,
        expr,
        dimensionsWithInlistFilter,
        yamlConfigProvider,
        events,
        depth,
      );
      return {
        manager: new JoinerFilterManager(
          metricsViewsProvider,
          depth === 0 ? yamlConfigProvider : undefined,
          op,
          managers,
          events,
        ),
        // A field can be dropped from several conditions, but is reported once.
        errors:
          depth === 0
            ? [...new Map(errors.map((e) => [e.message, e])).values()]
            : errors,
      };
    }

    const ident = expr?.cond?.exprs?.[0]?.ident ?? "";
    const firstValueExpr = expr?.cond?.exprs?.[1];

    // Both filter types are keyed off a dimension: a dimension filter by the dimension it filters
    // and a measure filter by the dimension its subquery groups by.
    if (!isDimensionExposed(metricsViewsProvider, yamlConfigProvider, ident)) {
      // Split the way `dropUnknownFieldsFromFilter` reports them:
      // an IN/NIN condition or a measure filter is certainly on a dimension, anything else could be either.
      let error: Error;
      if (
        !ident ||
        isMeasureExposed(metricsViewsProvider, yamlConfigProvider, ident)
      ) {
        // A condition without a field, or on a measure outside a measure filter, has no filter manager.
        error = new Error(
          "Selected filter has a condition that cannot be applied.",
        );
      } else if (
        op === V1Operation.OPERATION_IN ||
        op === V1Operation.OPERATION_NIN ||
        firstValueExpr?.subquery
      ) {
        error = getSingleFieldError("filter dimension", ident);
      } else {
        error = getSingleFieldError("filter field", ident);
      }
      return { manager: undefined, errors: [error] };
    }

    if (firstValueExpr?.subquery) {
      // Having a subquery means this is a measure filter.
      // A comparison filter references a suffixed accessor like `<measure>_delta`,
      // which is not itself a measure. The manager is keyed by the base measure;
      // `reconcile` reads the comparison type back from the having expression.
      const measureName = firstValueExpr.subquery.measures?.[0];
      if (!measureName) return { manager: undefined, errors: [] };
      const baseMeasureName = stripMeasureSuffix(measureName);
      const manager = isMeasureExposed(
        metricsViewsProvider,
        yamlConfigProvider,
        baseMeasureName,
      )
        ? MeasureFilterManager.createForMetricsViews(
            metricsViewsProvider,
            baseMeasureName,
            { initExpr: firstValueExpr, events },
          )
        : undefined;
      return {
        manager,
        errors: manager
          ? []
          : [getSingleFieldError("filter field", measureName)],
      };
    }

    // Everything else is a dimension filter for now.
    return {
      manager: DimensionFilterManager.createForMetricsViews(
        metricsViewsProvider,
        ident,
        {
          initExpr: expr,
          isInList: dimensionsWithInlistFilter.includes(ident),
          events,
          // Single-select filters apply to the chips, which are the conditions of the top level joiner.
          yamlConfigProvider: depth <= 1 ? yamlConfigProvider : undefined,
        },
      ),
      errors: [],
    };
  }

  private static parseJoinerExpressionManagers(
    metricsViewsProvider: MetricsViewsProvider,
    expr: V1Expression | undefined,
    dimensionsWithInlistFilter: string[],
    yamlConfigProvider: YAMLConfigProvider | undefined,
    events: FilterEventEmitter | undefined,
    depth: number,
  ): { managers: AllManagers; errors: Error[] } {
    const dimensionManagers: DimensionFilterManager[] = [];
    const measureManagers: MeasureFilterManager[] = [];
    const joinerManagers: JoinerFilterManager[] = [];
    const errors: Error[] = [];
    const added = new Set<string>();

    const add = (manager: AnyManager, force: boolean) => {
      if (
        manager instanceof DimensionFilterManager &&
        (!added.has(manager.name) || force)
      ) {
        added.add(manager.name);
        dimensionManagers.push(manager);
      } else if (
        manager instanceof MeasureFilterManager &&
        (!added.has(manager.name) || force)
      ) {
        added.add(manager.name);
        measureManagers.push(manager);
      } else if (manager instanceof JoinerFilterManager) {
        joinerManagers.push(manager);
      }
    };

    expr?.cond?.exprs?.forEach((e) => {
      const { manager, errors: exprErrors } = JoinerFilterManager.parse(
        metricsViewsProvider,
        e,
        dimensionsWithInlistFilter,
        yamlConfigProvider,
        events,
        depth + 1,
      );
      errors.push(...exprErrors);
      if (manager) add(manager, true);
    });

    // Add required and pinned filters to the top level manager.
    // TODO: handle advanced filters
    if (yamlConfigProvider && depth === 0) {
      yamlConfigProvider.requiredFilters
        .concat(yamlConfigProvider.pinnedFilters)
        .forEach((requiredFilter) => {
          const manager =
            DimensionFilterManager.createForMetricsViews(
              metricsViewsProvider,
              requiredFilter,
              { events, yamlConfigProvider },
            ) ??
            MeasureFilterManager.createForMetricsViews(
              metricsViewsProvider,
              requiredFilter,
              { events },
            );
          if (manager) add(manager, false);
        });
    }

    return {
      managers: { dimensionManagers, measureManagers, joinerManagers },
      errors,
    };
  }

  public maybeAddDimensionFilter(
    dimensionFilterManager: DimensionFilterManager,
  ) {
    const dimensionName = dimensionFilterManager.name;
    const alreadyAdded = !!this.managerLookup[dimensionName];
    const dimensionNotInMV = !Object.keys(
      this.metricsViewsProvider.dimensionSpecs[dimensionName] ?? {},
    ).length;
    if (alreadyAdded || dimensionNotInMV) return;

    this.managers = {
      ...this.managers,
      dimensionManagers: [
        ...this.managers.dimensionManagers,
        dimensionFilterManager,
      ],
    };
  }

  public maybeAddMeasureFilter(measureFilterManager: MeasureFilterManager) {
    const measureName = measureFilterManager.name;
    const alreadyAdded = !!this.managerLookup[measureName];
    const measureNotInMV = !Object.keys(
      this.metricsViewsProvider.measureSpecs[measureName] ?? {},
    ).length;
    if (alreadyAdded || measureNotInMV) return;

    this.managers = {
      ...this.managers,
      measureManagers: [...this.managers.measureManagers, measureFilterManager],
    };
  }

  /**
   * Adds a chip for each required and pinned filter that does not have one yet.
   * `parse` only adds the filters the YAML config held at the time, and the config can land after
   * the params: a canvas applies its metrics views before its config, both from the same spec,
   * and when the metrics view specs are already loaded the queued params are parsed in between.
   */
  public addRequiredAndPinnedFilters() {
    if (!this.yamlConfigProvider) return;

    this.yamlConfigProvider.requiredFilters
      .concat(this.yamlConfigProvider.pinnedFilters)
      .forEach((name) => {
        if (this.managerLookup[name]) return;

        const dimensionManager = DimensionFilterManager.createForMetricsViews(
          this.metricsViewsProvider,
          name,
          { events: this.events, yamlConfigProvider: this.yamlConfigProvider },
        );
        if (dimensionManager) {
          this.maybeAddDimensionFilter(dimensionManager);
          return;
        }

        const measureManager = MeasureFilterManager.createForMetricsViews(
          this.metricsViewsProvider,
          name,
          { events: this.events },
        );
        if (measureManager) this.maybeAddMeasureFilter(measureManager);
      });
  }

  /** Narrows the filters that became single-select after the param was parsed. */
  public enforceSingleSelectFilters() {
    this.managers.dimensionManagers.forEach((dfm) => dfm.enforceSingleSelect());
  }

  public removeEmptyManagers() {
    this.managers = {
      ...this.managers,
      dimensionManagers: this.managers.dimensionManagers.filter(
        (dfm) =>
          !!dfm.expr ||
          this.yamlConfigProvider?.isPinnedOrRequiredFilter(dfm.name),
      ),
      measureManagers: this.managers.measureManagers.filter(
        (mfm) =>
          !!mfm.expr ||
          this.yamlConfigProvider?.isPinnedOrRequiredFilter(mfm.name),
      ),
    };
  }

  public clear() {
    this.managers = JoinerFilterManager.parseJoinerExpressionManagers(
      this.metricsViewsProvider,
      undefined,
      [],
      this.yamlConfigProvider,
      this.events,
      0,
    ).managers;
  }

  private buildExpression(
    managers: AllManagers,
    metricsViewNames: string[],
    dimensionOnly: boolean,
  ) {
    const exprsByMv: Record<string, V1Expression[]> = {};

    const addExprForMv = (expr: V1Expression | undefined, mvName: string) => {
      if (!expr) return;
      exprsByMv[mvName] ??= [];
      exprsByMv[mvName].push(expr);
    };
    // A manager is shared across the metrics views, but the identifier it filters on is not:
    // a filter only goes to the metrics views that define it, since the rest cannot resolve it.
    const addExpr = (
      expr: V1Expression | undefined,
      definedBy: (mvName: string) => boolean,
    ) => {
      if (!expr) return;
      metricsViewNames
        .filter(definedBy)
        .forEach((mvName) => addExprForMv(expr, mvName));
    };

    managers.dimensionManagers.forEach((dfm) =>
      addExpr(
        dfm.expr,
        (mvName) =>
          !!this.metricsViewsProvider.dimensionSpecs[dfm.name]?.[mvName],
      ),
    );
    if (!dimensionOnly) {
      // A measure filter is a subquery grouped by a dimension, so both have to be defined.
      managers.measureManagers.forEach((mfm) =>
        addExpr(
          mfm.expr,
          (mvName) =>
            !!this.metricsViewsProvider.measureSpecs[mfm.name]?.[mvName] &&
            !!this.metricsViewsProvider.dimensionSpecs[mfm.dimension]?.[mvName],
        ),
      );
    }
    managers.joinerManagers.forEach((jfm) => {
      if (dimensionOnly) {
        Object.entries(jfm.dimensionOnlyExpr).forEach(([mvName, expr]) =>
          addExprForMv(expr, mvName),
        );
      } else {
        Object.entries(jfm.expr).forEach(([mvName, expr]) =>
          addExprForMv(expr, mvName),
        );
      }
    });

    const joinerCreator =
      this.type === V1Operation.OPERATION_AND
        ? createAndExpression
        : createOrExpression;

    return Object.fromEntries(
      Object.entries(exprsByMv).map(([mvName, exprs]) => [
        mvName,
        joinerCreator(exprs),
      ]),
    );
  }

  private buildManagerLookup() {
    const lookup = {} as Record<
      string,
      (DimensionFilterManager | MeasureFilterManager)[]
    >;
    this.managers.dimensionManagers.forEach((manager) => {
      lookup[manager.name] ??= [];
      lookup[manager.name].push(manager);
    });
    this.managers.measureManagers.forEach((manager) => {
      lookup[manager.name] ??= [];
      lookup[manager.name].push(manager);
    });
    this.managers.joinerManagers.forEach((manager) => {
      Object.entries(manager.managerLookup).forEach(([name, managers]) => {
        lookup[name] ??= [];
        lookup[name].push(...managers);
      });
    });
    return lookup;
  }
}

/**
 * Whether the dashboard exposes a dimension to filters.
 * An explore exposes the dimensions it lists, except time dimensions, which filters do not take.
 * A canvas has no restriction, so it exposes every dimension the metrics views define, time dimensions included.
 */
function isDimensionExposed(
  metricsViewsProvider: MetricsViewsProvider,
  yamlConfigProvider: YAMLConfigProvider | undefined,
  name: string,
) {
  const specs = Object.values(metricsViewsProvider.dimensionSpecs[name] ?? {});
  if (!specs.length) return false;

  const restrictedDimensions = yamlConfigProvider?.restrictedDimensions;
  if (!restrictedDimensions) return true;
  return (
    restrictedDimensions.includes(name) &&
    !specs.some(
      (spec) => spec.type === MetricsViewSpecDimensionType.DIMENSION_TYPE_TIME,
    )
  );
}

/** Whether the dashboard exposes a measure to filters: an explore exposes the measures it lists, a canvas every measure. */
function isMeasureExposed(
  metricsViewsProvider: MetricsViewsProvider,
  yamlConfigProvider: YAMLConfigProvider | undefined,
  name: string,
) {
  const restrictedMeasures = yamlConfigProvider?.restrictedMeasures;
  return (
    !!metricsViewsProvider.measureSpecs[name] &&
    (!restrictedMeasures || restrictedMeasures.includes(name))
  );
}
