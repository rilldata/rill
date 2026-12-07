import {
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

export type DimensionOrMeasureManager =
  | DimensionFilterManager
  | MeasureFilterManager;
export type AnyManager = DimensionOrMeasureManager | JoinerFilterManager;
/**
 * Validates the fields a filter references, for `parse`.
 * A field is unknown when the metrics views do not define it,
 * or the dashboard does not expose it through `restrictedDimensions` or `restrictedMeasures` (see `YAMLConfigProvider`).
 * The restrictions are passed here rather than read from the config, since a nested joiner is parsed without it.
 *
 * Unknown fields are collected split the way `dropUnknownFieldsFromFilter` reports them:
 * an IN/NIN condition or a measure filter is certainly on a dimension, anything else could be either.
 * `unsupportedConditions` counts the conditions on known fields, or on no field, that no filter manager can represent.
 */
export type FilterFieldValidation = {
  restrictedDimensions: string[] | undefined;
  restrictedMeasures: string[] | undefined;
  unknownDimensions: Set<string>;
  unknownFields: Set<string>;
  unsupportedConditions: number;
};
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

  public static parse(
    metricsViewsProvider: MetricsViewsProvider,
    expr: V1Expression | undefined,
    dimensionsWithInlistFilter: string[],
    yamlConfigProvider: YAMLConfigProvider | undefined,
    events: FilterEventEmitter | undefined,
    // Drops the conditions on unknown fields, and collects those fields.
    validation?: FilterFieldValidation,
  ): AnyManager | undefined {
    const op = expr?.cond?.op;
    if (op === V1Operation.OPERATION_AND || op === V1Operation.OPERATION_OR) {
      const managers = this.parseJoinerExpressionManagers(
        metricsViewsProvider,
        expr,
        dimensionsWithInlistFilter,
        yamlConfigProvider,
        events,
        validation,
      );

      return new JoinerFilterManager(
        metricsViewsProvider,
        yamlConfigProvider,
        op,
        managers,
        events,
      );
    } else {
      const ident = expr?.cond?.exprs?.[0]?.ident ?? "";
      const firstValueExpr = expr?.cond?.exprs?.[1];

      // Both filter types are keyed off a dimension: a dimension filter by the dimension it filters
      // and a measure filter by the dimension its subquery groups by.
      if (
        !Object.keys(metricsViewsProvider.dimensionSpecs[ident] ?? {}).length ||
        !isExposed(validation?.restrictedDimensions, ident)
      ) {
        // A condition without a field, or on a measure outside a measure filter, has no filter manager.
        if (
          !ident ||
          (metricsViewsProvider.measureSpecs[ident] &&
            isExposed(validation?.restrictedMeasures, ident))
        ) {
          if (validation) validation.unsupportedConditions++;
        } else if (
          op === V1Operation.OPERATION_IN ||
          op === V1Operation.OPERATION_NIN ||
          firstValueExpr?.subquery
        ) {
          validation?.unknownDimensions.add(ident);
        } else {
          validation?.unknownFields.add(ident);
        }
        return undefined;
      }

      if (firstValueExpr?.subquery) {
        // Having a subquery means this is a measure filter.
        // A comparison filter references a suffixed accessor like `<measure>_delta`,
        // which is not itself a measure. The manager is keyed by the base measure;
        // `reconcile` reads the comparison type back from the having expression.
        const measureName = firstValueExpr.subquery.measures?.[0];
        if (!measureName) return undefined;
        const baseMeasureName = stripMeasureSuffix(measureName);
        const manager = isExposed(
          validation?.restrictedMeasures,
          baseMeasureName,
        )
          ? MeasureFilterManager.createForMetricsViews(
              metricsViewsProvider,
              baseMeasureName,
              { initExpr: firstValueExpr, events },
            )
          : undefined;
        if (!manager) validation?.unknownFields.add(measureName);
        return manager;
      } else {
        // Everything else is a dimension filter for now.
        return DimensionFilterManager.createForMetricsViews(
          metricsViewsProvider,
          ident,
          {
            initExpr: expr,
            isInList: dimensionsWithInlistFilter.includes(ident),
            events,
            yamlConfigProvider,
          },
        );
      }
    }
  }

  private static parseJoinerExpressionManagers(
    metricsViewsProvider: MetricsViewsProvider,
    expr: V1Expression | undefined,
    dimensionsWithInlistFilter: string[],
    yamlConfigProvider: YAMLConfigProvider | undefined,
    events: FilterEventEmitter | undefined,
    validation?: FilterFieldValidation,
  ) {
    const dimensionManagers: DimensionFilterManager[] = [];
    const measureManagers: MeasureFilterManager[] = [];
    const joinerManagers: JoinerFilterManager[] = [];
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
      const op = e.cond?.op;
      const isJoiner =
        op === V1Operation.OPERATION_AND || op === V1Operation.OPERATION_OR;
      const manager = JoinerFilterManager.parse(
        metricsViewsProvider,
        e,
        dimensionsWithInlistFilter,
        // A nested joiner should not add required/pinned filters, so it gets no config.
        // A condition at this level does, since single-select filters apply to the chips.
        isJoiner ? undefined : yamlConfigProvider,
        events,
        validation,
      );
      if (!manager) return;

      add(manager, true);
    });

    // Add required and pinned filters when yamlConfigProvider is provided.
    // yamlConfigProvider is only provided for the top level manager.
    // TODO: handle advanced filters
    if (yamlConfigProvider) {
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
      dimensionManagers,
      measureManagers,
      joinerManagers,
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
    );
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

// Whether a dashboard restricted to `names` exposes the field `name`; without a restriction every field is exposed.
function isExposed(names: string[] | undefined, name: string) {
  return !names || names.includes(name);
}
