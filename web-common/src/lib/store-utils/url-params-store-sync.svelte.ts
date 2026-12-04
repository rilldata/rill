import { EventEmitter } from "@rilldata/web-common/lib/event-emitter.ts";
import { expandCompressedParams } from "@rilldata/web-common/features/dashboards/url-state/compression.ts";
import { copySubsetParams } from "@rilldata/web-common/lib/url-utils.ts";
import { goto } from "$app/navigation";
import { page } from "$app/state";

type UrlParamsStoreEvents = {
  ready: void;
};

export interface UrlParamsStore {
  setUrlParams(urlParams: URLSearchParams): void;
  applyFilterToParams(urlParams: URLSearchParams): void;
  ready: boolean;

  on: EventEmitter<UrlParamsStoreEvents>["on"];

  /**
   * Url param keys set by this class.
   */
  paramKeys: Set<string>;
  normalizeParams(urlParams: URLSearchParams): URLSearchParams;
}

type UrlParamsChangeTrackerEvents = {
  /**
   * Fired when the underlying class's state changes internally.
   * Happens when UI controls directly update class's state.
   * Does not fire when `setUrlParams` is called to avoid loop.
   */
  "internal-change": URLSearchParams;
  /**
   * Fired when
   */
  change: URLSearchParams;
};

/**
 * A class that tracks URL search params that splits into multiple stores but backed by a single class.
 *
 * External sources like navigation should call `setUrlParams` and listen to `change` to sync.
 * The internal store class that expands the search params into multiple stores should call `stateChanged` and listens to `set` to sync.
 */
export class UrlParamsChangeTracker {
  /**
   * Source of truth for the underlying class's state.
   */
  public searchParams = $state<URLSearchParams | undefined>();

  private pendingParams: URLSearchParams | undefined = undefined;
  // Whether every change waiting for the `stateChanged` microtask asked to replace the url. See `stateChanged`.
  private pendingReplace: boolean | undefined = undefined;
  // Whether the "internal-change" being emitted replaces the url. See `isReplacing`.
  private replacing = false;

  private events = new EventEmitter<UrlParamsChangeTrackerEvents>();
  public readonly on = this.events.on.bind(
    this.events,
  ) as typeof this.events.on;

  public constructor(private readonly store: UrlParamsStore) {
    this.store.on("ready", () => this.replayPendingParams());
  }

  /**
   * Called by external sources like navigation to sync the search params.
   * Calls `setUrlParams` on the store class.
   */
  public setUrlParams(urlParams: URLSearchParams) {
    if (!this.store.ready) {
      this.pendingParams = urlParams;
      return;
    }

    let expandedUrlParams: URLSearchParams;
    try {
      expandedUrlParams = expandCompressedParams(urlParams);
    } catch {
      // If we fail to decompress, do not throw here.
      return;
    }

    // Normalized before the comparison: a url that differs from the current params only in what
    // normalizing changes, a legacy param for example, matches them and is not parsed again.
    const relevantParams = this.store.normalizeParams(
      copySubsetParams(expandedUrlParams, this.store.paramKeys),
    );
    if (this.searchParams?.toString() === relevantParams.toString()) return;

    this.searchParams = relevantParams;
    this.store.setUrlParams(this.searchParams);
    this.events.emit("change", this.searchParams);
  }

  /**
   * Called by internal store class when its state is directly changed like a user action.
   * Calls `applyFilterToParams` to get the actual url params in a new microtask so that changes are propagated.
   * Fires `change` event so that external sources like navigation can sync.
   *
   * `replace` marks a change the user didn't make, like narrowing a filter to what the dashboard config allows.
   * `syncToUrl` replaces the url's history entry for it instead of pushing a new one.
   * A user change in the same microtask makes a history entry, so it wins.
   */
  public stateChanged({ replace = false }: { replace?: boolean } = {}) {
    this.pendingReplace = (this.pendingReplace ?? true) && replace;
    queueMicrotask(() => this.maybeNotifyStateChange());
  }

  /**
   * Whether the "internal-change" being emitted replaces the url instead of adding a history entry.
   * Listeners run synchronously, so one that navigates, itself or through a store it updates, reads it while it is set.
   * `syncToUrl` does, and so does explore's `DashboardStateSync`.
   */
  public get isReplacing() {
    return this.replacing;
  }

  /**
   * Syncs the store's state to the URL by listening to 'change' event.
   * Returns the unsub method from the event listener. It is the callers' responsibility to call it.
   * @param emptySearchOverride The search override to use if the store's state is empty.
   */
  public syncToUrl(emptySearchOverride = "") {
    return this.on("internal-change", (newUrlParams) => {
      const urlParamsToApply = new URLSearchParams(page.url.searchParams);
      this.store.paramKeys.forEach((key) => {
        if (newUrlParams.has(key)) {
          urlParamsToApply.set(key, newUrlParams.get(key) ?? "");
        } else {
          urlParamsToApply.delete(key);
        }
      });

      let searchToApply = urlParamsToApply.toString();
      if (!searchToApply) searchToApply = emptySearchOverride;
      void goto("?" + searchToApply, { replaceState: this.replacing });
    });
  }

  private replayPendingParams() {
    if (!this.pendingParams) {
      this.reapplyCurrentParams();
      return;
    }
    const pendingParams = this.pendingParams;
    // Unset before calling setUrlParams.
    // This will ensure that if params are still supposed to be pending, they are not cleared.
    this.pendingParams = undefined;

    this.setUrlParams(pendingParams);
  }

  /**
   * Parses the current params again once the store is ready after a change in its dependencies.
   * Goes around `setUrlParams` since the params themselves have not changed.
   * Parts the store can no longer represent, like a filter on a dropped dimension, are removed,
   * and `stateChanged` reports the removal.
   */
  private reapplyCurrentParams() {
    if (!this.searchParams) return;

    this.searchParams = this.store.normalizeParams(
      copySubsetParams(this.searchParams, this.store.paramKeys),
    );
    this.store.setUrlParams(this.searchParams);
    this.stateChanged();
  }

  private maybeNotifyStateChange() {
    const replace = this.pendingReplace ?? false;
    this.pendingReplace = undefined;

    const urlParams = new URLSearchParams();
    this.store.applyFilterToParams(urlParams);

    if (this.searchParams?.toString() === urlParams.toString()) return;
    this.searchParams = urlParams;
    // The listeners run synchronously, so `syncToUrl` reads it while it is set.
    this.replacing = replace;
    try {
      this.events.emit("internal-change", this.searchParams);
    } finally {
      this.replacing = false;
    }
    this.events.emit("change", this.searchParams);
  }
}
