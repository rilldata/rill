import { EventEmitter } from "@rilldata/web-common/lib/event-emitter.ts";
import { expandCompressedParams } from "@rilldata/web-common/features/dashboards/url-state/compression.ts";
import { ExploreStateURLParams } from "@rilldata/web-common/features/dashboards/url-state/url-params.ts";
import { copySubsetParams } from "@rilldata/web-common/lib/url-utils.ts";
import { goto } from "$app/navigation";
import { page } from "$app/state";

type UrlParamsStoreEvents = {
  ready: void;
};

export interface UrlParamsStore {
  /**
   * Applies the params to the store.
   * Invalid params are dropped and returned as errors, never applied.
   */
  setUrlParams(urlParams: URLSearchParams): Error[];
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
   * Fired when `searchParams` changes, either from `setUrlParams` or from an internal change.
   */
  change: URLSearchParams;
};

/**
 * Returned by `UrlParamsChangeTracker.setUrlParams` while the store is not ready.
 * The params are queued and applied once it is, so this is not a problem with the params themselves.
 */
export class UrlParamsNotReadyError extends Error {
  public constructor() {
    super("The params are queued until the store is ready.");
  }
}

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
  /**
   * Errors from parsing `searchParams`.
   * Kept with the params they belong to, so that unchanged params return them without parsing again.
   */
  public errors = $state<Error[]>([]);
  /**
   * Whether the params last passed to `setUrlParams` had `ignore_errors`.
   * `setUrlParams` then returns no errors, while `errors` still holds them.
   */
  public ignoreErrors = false;

  private pendingParams: URLSearchParams | undefined = undefined;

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
   * Returns the errors for the params, none when they have `ignore_errors`,
   * or a `UrlParamsNotReadyError` when they are queued.
   */
  public setUrlParams(urlParams: URLSearchParams): Error[] {
    if (!this.store.ready) {
      this.pendingParams = urlParams;
      return [new UrlParamsNotReadyError()];
    }

    let expandedUrlParams: URLSearchParams;
    try {
      expandedUrlParams = expandCompressedParams(urlParams);
    } catch (e) {
      // Not saved in `errors`: `searchParams` is unchanged and the saved errors belong to it.
      return [new Error("Selected state is invalid: " + (e as Error).message)];
    }
    // Read before the params are trimmed to the store's, since no store owns it.
    // Checked on the given params too, since it is set next to a compressed state, see BreadcrumbItem.
    this.ignoreErrors =
      urlParams.has(ExploreStateURLParams.IgnoreErrors) ||
      expandedUrlParams.has(ExploreStateURLParams.IgnoreErrors);

    // Normalized before the comparison: a url that differs from the current params only in what
    // normalizing changes, a legacy param for example, matches them and is not parsed again.
    const relevantParams = this.store.normalizeParams(
      copySubsetParams(expandedUrlParams, this.store.paramKeys),
    );
    if (this.searchParams?.toString() !== relevantParams.toString()) {
      this.searchParams = relevantParams;
      this.errors = this.store.setUrlParams(this.searchParams);
      this.events.emit("change", this.searchParams);
    }
    return this.ignoreErrors ? [] : this.errors;
  }

  /**
   * Called by internal store class when its state is directly changed like a user action.
   * Calls `applyFilterToParams` to get the actual url params in a new microtask so that changes are propagated.
   * Fires `change` event so that external sources like navigation can sync.
   */
  public stateChanged() {
    queueMicrotask(() => this.maybeNotifyStateChange());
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
      void goto("?" + searchToApply);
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
   * reported in `errors`, and `stateChanged` reports the removal.
   */
  private reapplyCurrentParams() {
    if (!this.searchParams) return;

    this.searchParams = this.store.normalizeParams(
      copySubsetParams(this.searchParams, this.store.paramKeys),
    );
    this.errors = this.store.setUrlParams(this.searchParams);
    this.stateChanged();
  }

  private maybeNotifyStateChange() {
    const urlParams = new URLSearchParams();
    this.store.applyFilterToParams(urlParams);

    if (this.searchParams?.toString() === urlParams.toString()) return;
    this.searchParams = urlParams;
    // The params now come from the store's state, so they are valid.
    this.errors = [];
    this.events.emit("internal-change", this.searchParams);
    this.events.emit("change", this.searchParams);
  }
}
