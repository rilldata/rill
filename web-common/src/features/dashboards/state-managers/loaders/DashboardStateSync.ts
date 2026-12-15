import { goto } from "$app/navigation";
import { page } from "$app/stores";
import { DashboardStateDataLoader } from "@rilldata/web-common/features/dashboards/state-managers/loaders/DashboardStateDataLoader";
import {
  syncEphemeralMeasureLibrary,
  upsertIntoEphemeralMeasureLibrary,
} from "@rilldata/web-common/features/dashboards/ephemeral-measures/library";
import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
import { saveMostRecentExploreUrlParams } from "@rilldata/web-common/features/dashboards/state-managers/loaders/most-recent-explore-state";
import {
  metricsExplorerStore,
  useExploreState,
} from "@rilldata/web-common/features/dashboards/stores/dashboard-stores";
import type { ExploreState } from "@rilldata/web-common/features/dashboards/stores/explore-state";
import { updateExploreSessionStore } from "@rilldata/web-common/features/dashboards/state-managers/loaders/explore-web-view-store";
import { getCleanedUrlParamsForGoto } from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { convertURLSearchParamsToFullExploreState } from "@rilldata/web-common/features/dashboards/url-state/convert-url-params-to-full-explore-state";
import type { V1ExploreSpec } from "@rilldata/web-common/runtime-client";
import type { AfterNavigate } from "@sveltejs/kit";
import { getContext, setContext, untrack } from "svelte";
import { derived, get, type Readable, toStore } from "svelte/store";
import type { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";

import { UrlParamsChangeTracker } from "@rilldata/web-common/lib/store-utils/url-params-store-sync.svelte.ts";
import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";

export const DASHBOARD_STATE_SYNC_KEY = Symbol("state-sync");

/**
 * Keeps explore state and url in sync.
 * If there is no explore state present initialised the explore state using DashboardStateDataLoader.initExploreUrlParams.
 *
 * prevUrl is used to make sure there is no redirect loop.
 */
export class DashboardStateSync {
  private readonly exploreStore: Readable<ExploreState | undefined>;

  private readonly unsubInit: (() => void) | undefined;
  private readonly unsubExploreState: (() => void) | undefined;
  private readonly unsubManagersReady: () => void;

  private initialized = false;
  // Ad-hoc measure definitions as of the last persisted state.
  // Used to detect deletions to mirror into the per-metrics-view library.
  private lastEphemeralMeasures: EphemeralMeasureDef[] | undefined;
  // There can be cases when updating either the url or the state can impact the code handling the other part.
  // So we need a lock to make sure an update doesn't trigger the counterpart code.
  private updating = false;
  // Set while gotoNewState holds the lock.
  private navigatingToNewState = false;
  // Set when the store changes while gotoNewState navigates,
  // e.g. a manager syncing its change into the store a microtask after an action updated the store.
  private storeChangedWhileNavigating = false;
  // The last url change made while the managers were not ready. See handleURLChange.
  private pendingUrlChange:
    | { urlSearchParams: URLSearchParams; type: AfterNavigate["type"] }
    | undefined;

  private readonly expressionFilterParamsTracker: UrlParamsChangeTracker;
  private readonly timeFilterParamsTracker: UrlParamsChangeTracker;

  public static getFromContext() {
    return getContext<DashboardStateSync>(DASHBOARD_STATE_SYNC_KEY);
  }

  public constructor(
    private readonly exploreName: string,
    private readonly extraPrefix: string | undefined,
    private readonly dataLoader: DashboardStateDataLoader,
    private readonly expressionFilterManager: ExpressionFilterManager,
    private readonly timeFilterManager: TimeFilterManager,
    // Called once the store holds the initial state and the url matches it.
    // Url changes made before that are not applied, see handleURLChange.
    private readonly onInitialized: () => void,
  ) {
    this.exploreStore = useExploreState(exploreName);

    this.expressionFilterParamsTracker = expressionFilterManager.storeSync;
    this.timeFilterParamsTracker = timeFilterManager.storeSync;

    this.unsubInit = derived(
      [
        dataLoader.initExploreUrlParams,
        dataLoader.rillDefaultExploreState,
        // The managers queue params until the specs and time range summaries load,
        // so the init params are only given to them once they can apply them.
        toStore(() => timeFilterManager.ready && expressionFilterManager.ready),
      ],
      (states) => states,
    ).subscribe(
      ([initExploreUrlParams, rillDefaultExploreState, managersReady]) => {
        // Re-triggered by a refetch of a dependant query after init. See handleExploreInit.
        if (this.updating || this.initialized) return;
        // initExploreUrlParams is not ready yet. Either data is still loading or dashboard is not reconciled yet.
        const urlParams = initExploreUrlParams.data;
        const defaultExploreState = rillDefaultExploreState.data;
        if (
          initExploreUrlParams.isLoading ||
          !urlParams ||
          !defaultExploreState ||
          !managersReady
        )
          return;

        // `toStore` notifies from inside an effect,
        // so the manager state read here must not become a dependency of it.
        untrack(
          () => void this.handleExploreInit(urlParams, defaultExploreState),
        );
      },
    );

    this.unsubExploreState = this.exploreStore.subscribe((exploreState) => {
      if (!exploreState || !this.initialized) return;
      void this.gotoNewState(exploreState);
    });

    // The time filter manager is ready last, see `MetricsViewsProvider.ready`.
    this.unsubManagersReady = timeFilterManager.on("ready", () => {
      if (!this.pendingUrlChange) return;
      const { urlSearchParams, type } = this.pendingUrlChange;
      this.pendingUrlChange = undefined;
      void this.handleURLChange(urlSearchParams, type);
    });

    setContext(DASHBOARD_STATE_SYNC_KEY, this);
  }

  public teardown() {
    this.unsubInit?.();
    this.unsubExploreState?.();
    this.unsubManagersReady();
  }

  /**
   * Mirrors the state's ad-hoc measure definitions into the per-metrics-view
   * library: edits and additions are upserted, and a definition that was in
   * the previously persisted state but is gone now was deleted by the user.
   */
  private syncEphemeralMeasureLibrary(
    exploreSpec: V1ExploreSpec,
    next: EphemeralMeasureDef[] | undefined,
  ) {
    if (exploreSpec.metricsView) {
      syncEphemeralMeasureLibrary(
        exploreSpec.metricsView,
        this.extraPrefix,
        this.lastEphemeralMeasures,
        next,
      );
    }
    this.lastEphemeralMeasures = next;
  }

  /**
   * Gives the merged params from the data loader to the filter managers,
   * and converts the rest of them to the explore state for the store.
   * The parser reads the managers' params rather than the given ones, like `buildValidatedExploreUrl`,
   * so that the rest of the state follows their corrections, e.g. a delta sort needs the comparison.
   * Errors are discarded: invalid params are dropped and filled from the rill default state.
   */
  private applyUrlParams(
    urlParams: URLSearchParams,
    rillDefaultExploreState: ExploreState,
  ) {
    this.expressionFilterParamsTracker.setUrlParams(urlParams);
    this.timeFilterParamsTracker.setUrlParams(urlParams);

    const parserParams = new URLSearchParams(urlParams);
    [
      ...this.expressionFilterManager.paramKeys,
      ...this.timeFilterManager.paramKeys,
    ].forEach((key) => parserParams.delete(key));
    this.getFilterAndTimeParams().forEach((value, key) =>
      parserParams.set(key, value),
    );

    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const { exploreState } = convertURLSearchParamsToFullExploreState(
      parserParams,
      validSpecData?.metricsView ?? {},
      validSpecData?.explore ?? {},
      rillDefaultExploreState,
    );
    return exploreState;
  }

  /**
   * The url for `exploreState`, with the filter and time params from the managers.
   * `expressionFilterManager` replaces the dashboard's, to get the url for a filter that is not applied yet.
   */
  public getUrlForExploreState(
    exploreState: ExploreState,
    expressionFilterManager = this.expressionFilterManager,
  ) {
    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const exploreSpec = validSpecData?.explore ?? {};
    const metricsViewSpec = validSpecData?.metricsView ?? {};
    const pageState = get(page);
    const { data: rillDefaultExploreURLParams } = get(
      this.dataLoader.rillDefaultExploreUrlParams,
    );
    // Type-safety
    if (!rillDefaultExploreURLParams) return pageState.url;

    const redirectUrl = new URL(pageState.url);
    const exploreStateParams = getCleanedUrlParamsForGoto(
      exploreSpec,
      metricsViewSpec,
      exploreState,
      undefined,
      rillDefaultExploreURLParams,
      pageState.url,
      this.getFilterAndTimeParams(expressionFilterManager),
    );

    redirectUrl.search = exploreStateParams.toString();

    return redirectUrl;
  }

  private getFilterAndTimeParams(
    expressionFilterManager = this.expressionFilterManager,
  ) {
    const params = new URLSearchParams();
    this.timeFilterManager.applyFilterToParams(params);
    expressionFilterManager.applyFilterToParams(params);
    return params;
  }

  /**
   * Initializes the dashboard store.
   * If the url needs to change to match the init then we replace the current url with the new url.
   */
  private async handleExploreInit(
    initExploreUrlParams: URLSearchParams,
    rillDefaultExploreState: ExploreState,
  ) {
    // If this is re-triggered any of the dependant query was refetched, then we need to make sure this is not run again.
    if (this.updating || this.initialized) return;

    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const metricsViewSpec = validSpecData?.metricsView ?? {};
    const exploreSpec = validSpecData?.explore ?? {};
    const { data: rillDefaultExploreURLParams } = get(
      this.dataLoader.rillDefaultExploreUrlParams,
    );

    // Ensure dashboard data is loaded before we proceed.
    if (!rillDefaultExploreURLParams) return;
    this.updating = true;

    const pageState = get(page);

    let initExploreState: ExploreState;
    try {
      initExploreState = this.applyUrlParams(
        initExploreUrlParams,
        rillDefaultExploreState,
      );
      // Init the store with state we got from dataLoader,
      // then pull in the state the managers derive, like the inlist dimensions and the resolved time range.
      metricsExplorerStore.init(this.exploreName, initExploreState);
      metricsExplorerStore.mergePartialExplorerEntity(
        this.exploreName,
        initExploreState,
        this.expressionFilterManager,
        this.timeFilterManager,
      );
    } catch (e) {
      // Released so that a refetch of the init params can retry.
      this.updating = false;
      throw e;
    }
    // Get the updated url params. If we merged state other than the url we would need to navigate to it.
    const redirectUrl = this.getUrlForExploreState(initExploreState);

    // Update session storage with the initial state
    const exploreUrlParams = updateExploreSessionStore({
      exploreName: this.exploreName,
      storageNamespacePrefix: this.extraPrefix,
      exploreState: initExploreState,
      exploreSpec,
      metricsViewSpec,
      expressionFilterManager: this.expressionFilterManager,
      timeFilterManager: this.timeFilterManager,
    });
    if (!this.dataLoader.disableMostRecentDashboardState) {
      // Update "most recent explore state" with the initial state
      if (exploreUrlParams) {
        saveMostRecentExploreUrlParams(
          this.exploreName,
          this.extraPrefix,
          exploreUrlParams,
        );
      }
      // Definitions from the URL or a bookmark join the library; a missing
      // definition on init is not a deletion, so only upsert here.
      upsertIntoEphemeralMeasureLibrary(
        exploreSpec.metricsView ?? "",
        this.extraPrefix,
        initExploreState.ephemeralMeasures,
      );
    }
    this.lastEphemeralMeasures = initExploreState.ephemeralMeasures;

    // If the current url same as the new url then there is no need to do anything
    if (redirectUrl.search === pageState.url.search) {
      this.initialized = true;
      this.updating = false;
      this.onInitialized();
      return;
    }

    // Else navigate to the new url.
    // using `replaceState` directly messes up the navigation entries,
    // `from` and `to` have the old url before being replaced in `afterNavigate` calls leading to incorrect handling.
    try {
      await goto(redirectUrl, {
        replaceState: true,
        state: pageState.state,
      });
    } catch {
      // A failed navigation leaves the url behind the state; the lock below must still be released.
    }
    this.initialized = true;
    this.updating = false;
    this.onInitialized();
  }

  /**
   * The decision to get the exploreState from url params depends on the navigation type.
   * This will be called from an afterNavigation callback.
   */
  public async handleURLChange(
    urlSearchParams: URLSearchParams,
    type: AfterNavigate["type"],
  ) {
    // Since we call this in afterNavigation, there could be a scenario where navigation completes but data for init isnt loaded yet.
    // Init already incorporates the url into the state so we can skip this processing.
    if (this.updating || !this.initialized) return;
    // The managers queue params while the specs reload, e.g. after the explore's metrics view changes,
    // and would write back their previous params meanwhile. So the change is applied once they are ready.
    if (!this.timeFilterManager.ready || !this.expressionFilterManager.ready) {
      this.pendingUrlChange = { urlSearchParams, type };
      return;
    }

    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const metricsViewSpec = validSpecData?.metricsView ?? {};
    const exploreSpec = validSpecData?.explore ?? {};
    const { data: rillDefaultExploreURLParams } = get(
      this.dataLoader.rillDefaultExploreUrlParams,
    );

    const { data: rillDefaultExploreState } = get(
      this.dataLoader.rillDefaultExploreState,
    );

    // Type-safety
    if (!rillDefaultExploreURLParams || !rillDefaultExploreState) return;

    const urlParams = this.dataLoader.getExploreUrlParamsFromURL(
      urlSearchParams,
      type,
    );

    // This can be undefined when one of the queries has not loaded yet.
    // Rest of the code can be indeterminate when queries have not loaded.
    // This shouldn't ideally happen.
    if (!urlParams) return;

    const pageState = get(page);

    // Set before the managers get the params, since their change events update the store.
    this.updating = true;

    let redirectUrl: URL;
    try {
      const partialExplore = this.applyUrlParams(
        urlParams,
        rillDefaultExploreState,
      );
      // Merge the partial state from url into the store,
      // along with the state the managers derive, like the inlist dimensions and the resolved time range.
      metricsExplorerStore.mergePartialExplorerEntity(
        this.exploreName,
        partialExplore,
        this.expressionFilterManager,
        this.timeFilterManager,
      );

      // Get the updated URL, this could be different from the page url if we added extra state.
      // The extra state could come from session storage, home bookmark or yaml defaults
      redirectUrl = this.getUrlForExploreState(partialExplore);

      // Get the full updated state and save to session storage
      const updatedExploreState =
        get(metricsExplorerStore).entities[this.exploreName];
      const exploreUrlParams = updateExploreSessionStore({
        exploreName: this.exploreName,
        storageNamespacePrefix: this.extraPrefix,
        exploreState: updatedExploreState,
        exploreSpec,
        metricsViewSpec,
        expressionFilterManager: this.expressionFilterManager,
        timeFilterManager: this.timeFilterManager,
      });
      if (!this.dataLoader.disableMostRecentDashboardState) {
        // Update "most recent explore state" with updated state from url
        if (exploreUrlParams) {
          saveMostRecentExploreUrlParams(
            this.exploreName,
            this.extraPrefix,
            exploreUrlParams,
          );
        }
        this.syncEphemeralMeasureLibrary(
          exploreSpec,
          updatedExploreState.ephemeralMeasures,
        );
      }
    } finally {
      this.updating = false;
    }

    // If the url doesn't need to be changed further then we can skip the goto
    if (redirectUrl.search === pageState.url.search) {
      return;
    }

    // using `replaceState` directly messes up the navigation entries,
    // `from` and `to` have the old url before being replaced in `afterNavigate` calls leading to incorrect handling.
    await goto(redirectUrl, {
      replaceState: true,
      state: pageState.state,
    });
  }

  /**
   * Called when the state is updated outside of this class, through an action for example.
   *
   * This will check if the url needs to be changed and will navigate to the new url.
   */
  private async gotoNewState(exploreState: ExploreState) {
    // Updating state either in handleExploreInit or handleURLChange will synchronously update the state triggering this function.
    // Since those methods handle redirect themselves we need to skip this logic.
    // Those methods need to replace the current URL while this does a direct navigation.
    if (this.updating) {
      if (this.navigatingToNewState) this.storeChangedWhileNavigating = true;
      return;
    }
    this.updating = true;
    this.navigatingToNewState = true;

    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const exploreSpec = validSpecData?.explore ?? {};
    const metricsViewSpec = validSpecData?.metricsView ?? {};

    const pageState = get(page);

    // Get the new url params for the updated state.
    // Filters and time are changed through their managers, which already hold the change.
    const newUrl = this.getUrlForExploreState(exploreState);

    // Update the session storage with the new explore state.
    const exploreUrlParams = updateExploreSessionStore({
      exploreName: this.exploreName,
      storageNamespacePrefix: this.extraPrefix,
      exploreState,
      exploreSpec,
      metricsViewSpec,
      expressionFilterManager: this.expressionFilterManager,
      timeFilterManager: this.timeFilterManager,
    });
    if (!this.dataLoader.disableMostRecentDashboardState) {
      // Update "most recent explore state" with updated state.
      // Since we do not update the state per action we do it here as blanket update.
      if (exploreUrlParams) {
        saveMostRecentExploreUrlParams(
          this.exploreName,
          this.extraPrefix,
          exploreUrlParams,
        );
      }
      this.syncEphemeralMeasureLibrary(
        exploreSpec,
        exploreState.ephemeralMeasures,
      );
    }

    // If the state didnt result in a new url then skip goto.
    // This avoids adding redundant urls to the history.
    if (newUrl.search !== pageState.url.search) {
      try {
        // dashboard changed so we should update the url
        await goto(newUrl);
      } catch {
        // A failed navigation leaves the url behind the state; the lock below must still be released.
      }
    }

    this.updating = false;
    this.navigatingToNewState = false;
    if (this.storeChangedWhileNavigating) {
      this.storeChangedWhileNavigating = false;
      const latestExploreState = get(this.exploreStore);
      if (latestExploreState) void this.gotoNewState(latestExploreState);
    }
  }
}
