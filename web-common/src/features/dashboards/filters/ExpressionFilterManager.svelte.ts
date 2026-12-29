import { DimensionFilterManager } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/DimensionFilterManager.svelte.ts";
import { type V1Expression } from "@rilldata/web-common/runtime-client";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters.ts";
import {
  createAndExpression,
  maybeWrapAndExpression,
} from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { MeasureFilterManager } from "@rilldata/web-common/features/dashboards/filters/measure-filters/MeasureFilterManager.svelte.ts";
import { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
import { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params.ts";
import { derived, toStore, type Readable } from "svelte/store";
import { SvelteMap } from "svelte/reactivity";
import { untrack } from "svelte";
import {
  type DimensionOrMeasureManager,
  JoinerFilterManager,
} from "@rilldata/web-common/features/dashboards/filters/JoinerFilterManager.svelte.ts";
import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants.ts";
import { EventEmitter } from "@rilldata/web-common/lib/event-emitter.ts";
import type {
  FilterChangeSource,
  FilterEvents,
} from "@rilldata/web-common/features/dashboards/filters/filter-events.ts";
import {
  mergeFilterParams,
  narrowSingleSelectFilterParam,
} from "@rilldata/web-common/features/dashboards/filters/expr-utils.ts";
import { getSortFilterManagers } from "@rilldata/web-common/features/dashboards/filters/get-sort-filter-managers.ts";
import { getMissingRequiredFilters } from "@rilldata/web-common/features/dashboards/filters/utils.ts";
import { useDimensionSearch } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-filter-values.ts";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import {
  UrlParamsChangeTracker,
  type UrlParamsStore,
} from "@rilldata/web-common/lib/store-utils/url-params-store-sync.svelte.ts";

/**
 * Filter managers for the chips in a filter bar.
 *
 * The managers are derived from the filter param, so they follow the param, the metrics view specs
 * and the pinned/required config as each of them arrives or changes. Filters the param does not
 * cover get a manager as well: required and pinned filters that have no value yet, the filter added
 * from the filter menu, and the ones created by a chart interaction.
 */
export class ExpressionFilterManager implements UrlParamsStore {
  // True when the param cannot be represented as chips.
  public isComplexFilter = $state(false);
  public exprByMetricsView: Record<string, V1Expression>;
  // Temporary svelte4 store for legacy components
  public exprByMetricsViewStore: Readable<Record<string, V1Expression>>;
  public inList: string[];
  public hasSomeFilter: boolean;
  // Names of the required filters that have no value yet.
  // A dashboard is not shown until every one has a value,
  // so that it is never seen aggregated across the values of a required filter.
  public missingRequiredFilters: string[];
  // Temporary svelte4 store for legacy components
  public missingRequiredFiltersStore: Readable<string[]>;

  // Name of the filter added from the filter menu. Its chip opens as soon as it is rendered.
  public temporaryFilterName: string | undefined = $state(undefined);
  // Manager for the whole filter. Will contain parsed and validated expressions per metrics view.
  public topLevelJoiner: JoinerFilterManager;
  public sortedFilterManagers: {
    measures: MeasureFilterManager[];
    dimensions: DimensionFilterManager[];
  };
  public readonly filterManagersMap: Record<string, DimensionOrMeasureManager>;
  // Exclude mode of a dimension, keyed by dimension name, kept while its filter has no values.
  // Only dimensions registered through `keepExcludeModeWhileEmpty` are tracked.
  private readonly pendingExcludes = new SvelteMap<string, boolean>();

  // Shared with every manager below this one, so a chip edit reports itself
  // without the managers in between having to forward it. See `filter-events.ts`.
  private events = new EventEmitter<FilterEvents>();
  public readonly on = this.events.on.bind(
    this.events,
  ) as typeof this.events.on;

  public ready = $state<boolean>(false);

  public paramKeys = new Set<string>([ExploreStateURLParams.Filters]);
  public readonly storeSync: UrlParamsChangeTracker;

  // Unsubscribes from the providers, which can outlive this manager. See `cleanup`.
  private readonly unsubscribers: (() => void)[];

  public constructor(
    public readonly metricsViewsProvider: MetricsViewsProvider,
    public readonly yamlConfigProvider: YAMLConfigProvider,
    private readonly singleParamFormMv = false,
  ) {
    this.storeSync = new UrlParamsChangeTracker(this);

    const syncParamKeys = (names: string[]) => {
      this.paramKeys = new Set([
        ExploreStateURLParams.Filters,
        ...names.map((mvName) => getParamKeyForMv(mvName, singleParamFormMv)),
      ]);
    };
    const unsubUpdate = metricsViewsProvider.on(
      "update-metrics-views",
      (names) => {
        syncParamKeys(names);
        // Specs for the new metrics views are loading, so params are queued until `specs-loaded`.
        this.ready = metricsViewsProvider.specsReady;
      },
    );
    // Call sync immediately for already loaded metricsViewsProvider
    syncParamKeys(metricsViewsProvider.metricsViewNames);

    this.ready = metricsViewsProvider.specsReady;
    // Emit ready immediately for already loaded metricsViewsProvider
    if (metricsViewsProvider.specsReady) this.events.emit("ready");
    const unsubSpecsLoaded = metricsViewsProvider.on("specs-loaded", () => {
      this.ready = true;
      this.events.emit("ready");
    });
    // The config can land after the params were parsed. See `addRequiredAndPinnedFilters`.
    const unsubYamlConfig = yamlConfigProvider.on("update", () => {
      this.topLevelJoiner.addRequiredAndPinnedFilters();
      this.topLevelJoiner.enforceSingleSelectFilters();
      this.applyPendingExcludes();
    });
    this.unsubscribers = [unsubUpdate, unsubSpecsLoaded, unsubYamlConfig];

    this.topLevelJoiner = $state(
      JoinerFilterManager.parse(
        this.metricsViewsProvider,
        createAndExpression([]),
        [],
        this.yamlConfigProvider,
        this.events,
      ).manager as JoinerFilterManager,
    );
    this.on("filter-changed", () => {
      // A chip edits its manager directly, so this is where a mode chosen in the filter bar is seen.
      this.syncPendingExcludes();
      this.topLevelJoiner?.removeEmptyManagers();
      this.storeSync.stateChanged();
    });

    this.sortedFilterManagers = $derived.by(() =>
      getSortFilterManagers(this.topLevelJoiner, this.yamlConfigProvider),
    );
    this.inList = $derived(
      this.sortedFilterManagers.dimensions
        .filter((dfm) => dfm.mode === DimensionFilterMode.InList)
        .map((dfm) => dfm.name),
    );
    this.filterManagersMap = $derived.by(() =>
      Object.fromEntries([
        ...this.sortedFilterManagers.dimensions.map(
          (dfm) => [dfm.name, dfm] as [string, DimensionFilterManager],
        ),
        ...this.sortedFilterManagers.measures.map(
          (mfm) => [mfm.name, mfm] as [string, MeasureFilterManager],
        ),
      ]),
    );

    this.exprByMetricsView = $derived(this.topLevelJoiner.expr);
    this.exprByMetricsViewStore = toStore(() => this.exprByMetricsView);
    this.hasSomeFilter = $derived(
      Object.keys(this.exprByMetricsView).length > 0,
    );
    this.missingRequiredFilters = $derived(
      getMissingRequiredFilters(
        this,
        this.metricsViewsProvider,
        this.yamlConfigProvider,
      ),
    );
    this.missingRequiredFiltersStore = toStore(
      () => this.missingRequiredFilters,
    );
  }

  public clone() {
    const cloned = new ExpressionFilterManager(
      this.metricsViewsProvider,
      this.yamlConfigProvider,
      this.singleParamFormMv,
    );

    const newUrlSearch = new URLSearchParams();
    this.applyFilterToParams(newUrlSearch);
    cloned.storeSync.setUrlParams(newUrlSearch);

    return cloned;
  }

  /**
   * Removes the listeners on `metricsViewsProvider` and `yamlConfigProvider`.
   * Call this when the manager is discarded before the providers, e.g. a temporary `clone`.
   */
  public cleanup() {
    this.unsubscribers.forEach((unsub) => unsub());
  }

  /**
   * Folds the legacy singular `f` param into a param per metrics view,
   * then narrows the single-select filters to the one value each can hold.
   *
   * A metrics view that already has a param of its own keeps it, since that is the newer state:
   * an embed host passes the singular param, and the dashboard then writes per metrics view params
   * as the filter is edited. Merging the two instead would AND the host's condition with the edited
   * one on the same dimension, which no chip can show and which usually matches nothing.
   */
  public normalizeParams(urlParams: URLSearchParams): URLSearchParams {
    const singularParam = urlParams.get(ExploreStateURLParams.Filters);
    if (!singularParam || this.singleParamFormMv) {
      return this.narrowSingleSelectParams(urlParams);
    }

    const newUrlParams = new URLSearchParams();
    this.metricsViewsProvider.metricsViewNames.forEach((mvName) => {
      const paramKey = getParamKeyForMv(mvName, this.singleParamFormMv);
      newUrlParams.set(paramKey, urlParams.get(paramKey) ?? singularParam);
    });
    return this.narrowSingleSelectParams(newUrlParams);
  }

  /**
   * A url or bookmark can hold several values for a single-select filter, or exclude them, so the
   * params are narrowed the way the chip narrows its value. See `narrowSingleSelectFilters`.
   * A filter that only becomes single-select once the config loads is narrowed by `enforceSingleSelectFilters`.
   */
  private narrowSingleSelectParams(urlParams: URLSearchParams) {
    if (!Object.keys(this.yamlConfigProvider.singleSelectFilters).length) {
      return urlParams;
    }

    let narrowedParams: URLSearchParams | undefined;
    for (const [key, param] of urlParams) {
      const narrowedParam = narrowSingleSelectFilterParam(param, (name) =>
        this.yamlConfigProvider.isSingleSelectFilter(name),
      );
      if (narrowedParam === undefined) continue;

      narrowedParams ??= new URLSearchParams(urlParams);
      if (narrowedParam) {
        narrowedParams.set(key, narrowedParam);
      } else {
        narrowedParams.delete(key);
      }
    }
    return narrowedParams ?? urlParams;
  }

  /**
   * Parses the filter params into managers.
   * A param that fails to parse, and conditions on fields the dashboard does not expose, are dropped and returned as errors,
   * with the messages `convertURLSearchParamsToExploreState` uses.
   */
  public setUrlParams(searchParams: URLSearchParams): Error[] {
    const { expr, inList, advanced, errors } = mergeFilterParams(searchParams);

    this.temporaryFilterName = undefined;
    const { manager, errors: parseErrors } = JoinerFilterManager.parse(
      this.metricsViewsProvider,
      maybeWrapAndExpression(expr) ?? createAndExpression([]),
      inList,
      this.yamlConfigProvider,
      this.events,
    );
    this.topLevelJoiner = manager as JoinerFilterManager;
    this.isComplexFilter = advanced;
    // Empty pinned and required filters are rebuilt here, so they take the mode back first.
    this.applyPendingExcludes();
    this.syncPendingExcludes();

    return [...errors, ...parseErrors];
  }

  public setParamForMetricsView(mvName: string, param: string) {
    const paramKey = getParamKeyForMv(mvName, this.singleParamFormMv);
    const newParams = new URLSearchParams(this.storeSync.searchParams);
    newParams.set(paramKey, param);
    // Thread through the sync code to ensure only changes update the internal state.
    this.storeSync.setUrlParams(newParams);
  }

  public setExprForMetricsView(
    mvName: string,
    expr: V1Expression | undefined,
    dimensionsWithInlistFilter?: string[],
  ) {
    this.setParamForMetricsView(
      mvName,
      expr
        ? convertExpressionToFilterParam(expr, dimensionsWithInlistFilter)
        : "",
    );
  }

  public applyFilterToParams(searchParams: URLSearchParams) {
    Object.entries(this.topLevelJoiner.param).forEach(([key, value]) => {
      const paramKey = getParamKeyForMv(key, this.singleParamFormMv);
      if (value) {
        searchParams.set(paramKey, value);
      } else {
        searchParams.delete(paramKey);
      }
    });

    // A singular `f=...` is a legacy canvas filter. `setUrlParams` folds it into every metrics view,
    // so the per metrics view params written above already carry it and it can be dropped.
    if (!this.singleParamFormMv && this.metricsViewsProvider.specsReady) {
      searchParams.delete(ExploreStateURLParams.Filters);
    }
  }

  /** Adds a chip for a filter that has no value yet. The chip opens as soon as it is rendered. */
  public addNewFilter(name: string) {
    if (this.filterManagersMap[name]) return;

    if (this.metricsViewsProvider.dimensionSpecs[name]) {
      const dfm = DimensionFilterManager.createForMetricsViews(
        this.metricsViewsProvider,
        name,
        { events: this.events, yamlConfigProvider: this.yamlConfigProvider },
      );
      if (!dfm) return;

      this.applyPendingExclude(dfm);
      this.topLevelJoiner.maybeAddDimensionFilter(dfm);
      this.temporaryFilterName = name;
    } else if (this.metricsViewsProvider.measureSpecs[name]) {
      const mfm = MeasureFilterManager.createForMetricsViews(
        this.metricsViewsProvider,
        name,
        { events: this.events },
      );
      if (!mfm) return;

      this.topLevelJoiner.maybeAddMeasureFilter(mfm);
      this.temporaryFilterName = name;
    }
  }

  public dimensionFilterAction<T>(
    name: string,
    callback: (dimensionFilterManager: DimensionFilterManager) => T,
    // Anything other than the filter bar reaches the managers through here,
    // so this is where a caller names itself as the cause of the change.
    source?: FilterChangeSource,
  ) {
    const dimensionFilterManager =
      this.filterManagersMap[name] ??
      DimensionFilterManager.createForMetricsViews(
        this.metricsViewsProvider,
        name,
        { events: this.events, yamlConfigProvider: this.yamlConfigProvider },
      );
    if (!(dimensionFilterManager instanceof DimensionFilterManager)) return;

    this.applyPendingExclude(dimensionFilterManager);

    const ret = dimensionFilterManager.runWithSource(source, () =>
      callback(dimensionFilterManager),
    );
    // Only add dimension filter if the action resulted in a valid expression
    if (dimensionFilterManager.expr) {
      this.topLevelJoiner.maybeAddDimensionFilter(dimensionFilterManager);
    }
    // A new manager left out of the filter is never seen by `syncPendingExcludes`, so its mode is kept here.
    if (this.pendingExcludes.has(name)) {
      this.pendingExcludes.set(name, dimensionFilterManager.exclude);
    }
    return ret;
  }

  /**
   * Whether the filter on dimension `name` excludes its values.
   * Falls back to the pending exclude mode while the dimension has no filter manager.
   */
  public isDimensionExcluded(name: string) {
    const manager = this.filterManagersMap[name];
    if (manager) {
      return manager instanceof DimensionFilterManager && manager.exclude;
    }
    return !!this.pendingExcludes.get(name);
  }

  /**
   * Keeps the exclude mode of dimension `name` while its filter has no values,
   * so toggling exclude before selecting a value is not lost.
   * Used by views with an exclude toggle, the dimension table for example.
   * Returns a function that stops tracking and forgets the mode.
   */
  public keepExcludeModeWhileEmpty(name: string) {
    this.pendingExcludes.set(name, false);
    return () => {
      this.pendingExcludes.delete(name);
    };
  }

  /** Starts an empty manager from the exclude mode kept for its dimension. */
  private applyPendingExclude(dimensionFilterManager: DimensionFilterManager) {
    if (
      !dimensionFilterManager.expr &&
      untrack(() => this.pendingExcludes.get(dimensionFilterManager.name))
    ) {
      dimensionFilterManager.exclude = true;
    }
  }

  private applyPendingExcludes() {
    // Untracked so that callers running inside an effect don't start depending on these maps.
    untrack(() => {
      for (const name of this.pendingExcludes.keys()) {
        const manager = this.filterManagersMap[name];
        if (manager instanceof DimensionFilterManager) {
          this.applyPendingExclude(manager);
        }
      }
    });
  }

  private syncPendingExcludes() {
    // Untracked so that callers running inside an effect don't start depending on these maps.
    untrack(() => {
      for (const name of this.pendingExcludes.keys()) {
        const manager = this.filterManagersMap[name];
        if (manager instanceof DimensionFilterManager) {
          this.pendingExcludes.set(name, manager.exclude);
        }
      }
    });
  }

  public measureFilterAction(
    name: string,
    callback: (measureFilterManager: MeasureFilterManager) => any,
    source?: FilterChangeSource,
  ) {
    const measureFilterManager =
      this.filterManagersMap[name] ??
      MeasureFilterManager.createForMetricsViews(
        this.metricsViewsProvider,
        name,
        { events: this.events },
      );
    if (!(measureFilterManager instanceof MeasureFilterManager)) return;

    const ret = measureFilterManager.runWithSource(source, () =>
      callback(measureFilterManager),
    );
    // Only add measure filter if the action resulted in a valid expression
    if (measureFilterManager.expr) {
      this.topLevelJoiner.maybeAddMeasureFilter(measureFilterManager);
    }
    return ret;
  }

  public clear() {
    this.temporaryFilterName = undefined;
    for (const name of this.pendingExcludes.keys()) {
      this.pendingExcludes.set(name, false);
    }
    // `setUrlParams` is the only other writer of this flag,
    // and the navigation after a clear skips it because the params already match the cleared state.
    this.isComplexFilter = false;
    this.topLevelJoiner.clear();
    // Clearing goes through the param rather than the managers, so it has to report itself.
    this.events.emit("filter-changed", { source: undefined });
  }

  /**
   * Filters that apply to `metricsViewName`, other than the one on `name`.
   * Used to narrow the values shown in a dimension filter by the rest of the filter bar.
   * Only top level filters are included: conditions inside a nested AND/OR group are dropped.
   */
  public getOtherDimensionsFilter(name: string, metricsViewName: string) {
    const exprs = this.sortedFilterManagers.dimensions
      .filter(
        (dfm) =>
          !!dfm.expr &&
          dfm.name !== name &&
          !!this.metricsViewsProvider.dimensionSpecs[dfm.name]?.[
            metricsViewName
          ],
      )
      .map((d) => d.expr as V1Expression);
    return exprs.length === 0 ? undefined : createAndExpression(exprs);
  }

  /**
   * A manager scoped to the metrics views of `metricsViewsProvider`, sharing this manager's yaml config.
   * The caller owns the provider, and cleans it up.
   */
  public createLocalFilterStore(metricsViewsProvider: MetricsViewsProvider) {
    return new ExpressionFilterManager(
      metricsViewsProvider,
      this.yamlConfigProvider,
    );
  }

  public getExprStoreForFirstMetricsView() {
    // The name is read inside the store, since the metrics views only arrive once the specs load.
    return toStore(() => {
      const mvName = this.metricsViewsProvider.metricsViewNames[0];
      return {
        expr: this.topLevelJoiner.expr[mvName],
        dimensionOnlyExpr: this.topLevelJoiner.dimensionOnlyExpr[mvName],
      };
    });
  }

  public getOtherDimensionsFilterStoreForFirstMetricsView(
    dimensionName: string,
  ) {
    return toStore(() =>
      this.getOtherDimensionsFilter(
        dimensionName,
        this.metricsViewsProvider.metricsViewNames[0],
      ),
    );
  }

  /**
   * Values selected in the filter on `dimensionName`.
   * A Contains filter selects no values itself, so they come from a search query.
   */
  public getSelectedDimensionValuesStore(
    client: RuntimeClient,
    metricsViewName: string,
    dimensionName: string,
    timeStart?: string,
    timeEnd?: string,
  ) {
    // Kept apart from the values, so the search is only rebuilt when its text changes.
    const searchText = toStore(() => {
      const dfm = this.getTopLevelDimensionManager(dimensionName);
      return dfm?.mode === DimensionFilterMode.Contains
        ? dfm.inputText
        : undefined;
    });
    const values = toStore(() => {
      const dfm = this.getTopLevelDimensionManager(dimensionName);
      return dfm ? [...new Set(dfm.selectedValues)] : [];
    });

    return derived([searchText, values], ([searchText, values], set) => {
      if (searchText === undefined) {
        set({ isFetching: false, isLoading: false, error: null, data: values });
        return;
      }
      return useDimensionSearch(client, [metricsViewName], dimensionName, {
        mode: DimensionFilterMode.Contains,
        searchText,
        values: [],
        timeStart,
        timeEnd,
        enabled: true,
      }).subscribe(set);
    }) as ReturnType<typeof useDimensionSearch>;
  }

  // A complex filter is shown as an advanced filter, so none of its dimensions count as selected.
  private getTopLevelDimensionManager(dimensionName: string) {
    if (this.isComplexFilter) return undefined;
    const manager = this.filterManagersMap[dimensionName];
    return manager instanceof DimensionFilterManager ? manager : undefined;
  }

  public getExprStoreForMetricsView(mvName: string) {
    return toStore(() => ({
      expr: this.topLevelJoiner.expr[mvName],
      dimensionOnlyExpr: this.topLevelJoiner.dimensionOnlyExpr[mvName],
    }));
  }
}

export function getParamKeyForMv(mvName: string, singleParamFormMv: boolean) {
  return singleParamFormMv
    ? ExploreStateURLParams.Filters
    : `${ExploreStateURLParams.Filters}.${mvName}`;
}
