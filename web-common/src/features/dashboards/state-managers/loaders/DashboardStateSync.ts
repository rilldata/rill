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
import {
  createTimeControlStoreFromName,
  type TimeControlStore,
} from "@rilldata/web-common/features/dashboards/time-controls/time-control-store";
import { updateExploreSessionStore } from "@rilldata/web-common/features/dashboards/state-managers/loaders/explore-web-view-store";
import { getCleanedUrlParamsForGoto } from "@rilldata/web-common/features/dashboards/url-state/convert-partial-explore-state-to-url-params";
import { convertURLSearchParamsToFullExploreState } from "@rilldata/web-common/features/dashboards/url-state/convert-url-params-to-full-explore-state";
import type { V1ExploreSpec } from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { AfterNavigate } from "@sveltejs/kit";
import { getContext, setContext } from "svelte";
import { derived, get, type Readable } from "svelte/store";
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
  private readonly timeControlStore: TimeControlStore;

  private readonly unsubInit: (() => void) | undefined;
  private readonly unsubExploreState: (() => void) | undefined;

  private initialized = false;
  // Ad-hoc measure definitions as of the last persisted state.
  // Used to detect deletions to mirror into the per-metrics-view library.
  private lastEphemeralMeasures: EphemeralMeasureDef[] | undefined;
  // There can be cases when updating either the url or the state can impact the code handling the other part.
  // So we need a lock to make sure an update doesn't trigger the counterpart code.
  private updating = false;

  private readonly expressionFilterParamsTracker: UrlParamsChangeTracker;
  private readonly timeFilterParamsTracker: UrlParamsChangeTracker;

  public static getFromContext() {
    return getContext<DashboardStateSync>(DASHBOARD_STATE_SYNC_KEY);
  }

  public constructor(
    private readonly client: RuntimeClient,
    metricsViewName: string,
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
    this.timeControlStore = createTimeControlStoreFromName(
      client,
      metricsViewName,
      exploreName,
    );

    this.expressionFilterParamsTracker = expressionFilterManager.storeSync;
    this.timeFilterParamsTracker = timeFilterManager.storeSync;

    this.unsubInit = derived(
      [dataLoader.initExploreUrlParams, dataLoader.rillDefaultExploreState],
      (states) => states,
    ).subscribe(([initExploreUrlParams, rillDefaultExploreState]) => {
      // Re-triggered by a refetch of a dependant query after init. See handleExploreInit.
      if (this.updating || this.initialized) return;
      // initExploreUrlParams is not ready yet. Either data is still loading or dashboard is not reconciled yet.
      if (
        initExploreUrlParams.isLoading ||
        !initExploreUrlParams.data ||
        !rillDefaultExploreState.data
      )
        return;

      const initExploreState = this.convertUrlParamsToExploreState(
        initExploreUrlParams.data,
        rillDefaultExploreState.data,
      );
      void this.handleExploreInit(initExploreState);
    });

    this.unsubExploreState = this.exploreStore.subscribe((exploreState) => {
      if (!exploreState || !this.initialized) return;
      void this.gotoNewState(exploreState);
    });

    setContext(DASHBOARD_STATE_SYNC_KEY, this);
  }

  public teardown() {
    this.unsubInit?.();
    this.unsubExploreState?.();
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
   * Converts the merged params from the data loader to the explore state for the store.
   * Errors are discarded: invalid params are dropped and filled from the rill default state.
   */
  private convertUrlParamsToExploreState(
    urlParams: URLSearchParams,
    rillDefaultExploreState: ExploreState,
  ) {
    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const { exploreState } = convertURLSearchParamsToFullExploreState(
      urlParams,
      validSpecData?.metricsView ?? {},
      validSpecData?.explore ?? {},
      rillDefaultExploreState,
    );
    return exploreState;
  }

  public getUrlForExploreState(exploreState: ExploreState) {
    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const exploreSpec = validSpecData?.explore ?? {};
    const metricsViewSpec = validSpecData?.metricsView ?? {};
    const pageState = get(page);
    const { data: rillDefaultExploreURLParams } = get(
      this.dataLoader.rillDefaultExploreUrlParams,
    );
    // Type-safety
    if (!rillDefaultExploreURLParams) return pageState.url;

    const timeControlsState = get(this.timeControlStore);

    const redirectUrl = new URL(pageState.url);
    const exploreStateParams = getCleanedUrlParamsForGoto(
      exploreSpec,
      metricsViewSpec,
      exploreState,
      timeControlsState,
      rillDefaultExploreURLParams,
      pageState.url,
    );

    redirectUrl.search = exploreStateParams.toString();

    return redirectUrl;
  }

  /**
   * Initializes the dashboard store.
   * If the url needs to change to match the init then we replace the current url with the new url.
   */
  private async handleExploreInit(initExploreState: ExploreState) {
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

    // Init the store with state we got from dataLoader
    metricsExplorerStore.init(this.exploreName, initExploreState);
    // Get time controls state after explore state is initialized.
    const timeControlsState = get(this.timeControlStore);
    // Get the updated url params. If we merged state other than the url we would need to navigate to it.
    const redirectUrl = this.getUrlForExploreState(initExploreState);

    // Update session storage with the initial state
    const exploreUrlParams = updateExploreSessionStore(
      this.exploreName,
      this.extraPrefix,
      initExploreState,
      exploreSpec,
      metricsViewSpec,
      timeControlsState,
    );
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

    this.expressionFilterParamsTracker.setUrlParams(redirectUrl.searchParams);
    this.timeFilterParamsTracker.setUrlParams(redirectUrl.searchParams);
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
    const partialExplore = this.convertUrlParamsToExploreState(
      urlParams,
      rillDefaultExploreState,
    );

    const pageState = get(page);

    this.updating = true;

    // Merge the partial state from url into the store.
    // The partial can carry state the url does not, like filters restored from session storage,
    // so the filter managers are fed the redirect url below rather than the page url.
    metricsExplorerStore.mergePartialExplorerEntity(
      this.exploreName,
      partialExplore,
    );

    // Get the updated URL, this could be different from the page url if we added extra state.
    // The extra state could come from session storage, home bookmark or yaml defaults
    const redirectUrl = this.getUrlForExploreState(partialExplore);
    this.expressionFilterParamsTracker.setUrlParams(redirectUrl.searchParams);
    this.timeFilterParamsTracker.setUrlParams(redirectUrl.searchParams);
    // Pull the state the managers derive, like the inlist dimensions and the resolved time range, back into the store.
    metricsExplorerStore.mergePartialExplorerEntity(
      this.exploreName,
      partialExplore,
      this.expressionFilterManager,
      this.timeFilterManager,
    );

    // Get time controls state after explore state is updated.
    const timeControlsState = get(this.timeControlStore);

    // Get the full updated state and save to session storage
    const updatedExploreState =
      get(metricsExplorerStore).entities[this.exploreName];
    const exploreUrlParams = updateExploreSessionStore(
      this.exploreName,
      this.extraPrefix,
      updatedExploreState,
      exploreSpec,
      metricsViewSpec,
      timeControlsState,
    );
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

    this.updating = false;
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
    if (this.updating) return;
    this.updating = true;
    // A filter narrowed to what the dashboard config allows is not a change the viewer made, so it
    // replaces the url instead of adding a history entry. The filter manager's "internal-change"
    // updates this state synchronously, so the flag is still set here.
    const replaceState = this.expressionFilterParamsTracker.isReplacing;

    const { data: validSpecData } = get(this.dataLoader.validSpecQuery);
    const exploreSpec = validSpecData?.explore ?? {};
    const metricsViewSpec = validSpecData?.metricsView ?? {};
    const timeControlsState = get(this.timeControlStore);

    const pageState = get(page);

    // Get the new url params for the updated state
    const newUrl = this.getUrlForExploreState(exploreState);

    // Update the session storage with the new explore state.
    const exploreUrlParams = updateExploreSessionStore(
      this.exploreName,
      this.extraPrefix,
      exploreState,
      exploreSpec,
      metricsViewSpec,
      timeControlsState,
    );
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

    this.expressionFilterParamsTracker.setUrlParams(newUrl.searchParams);
    this.timeFilterParamsTracker.setUrlParams(newUrl.searchParams);
    // If the state didnt result in a new url then skip goto.
    // This avoids adding redundant urls to the history.
    if (newUrl.search !== pageState.url.search) {
      try {
        // dashboard changed so we should update the url
        await goto(newUrl, { replaceState });
      } catch {
        // A failed navigation leaves the url behind the state; the lock below must still be released.
      }
    }

    this.updating = false;
  }
}
