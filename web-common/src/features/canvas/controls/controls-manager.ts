import { goto } from "$app/navigation";
import type { V1CanvasSpec } from "@rilldata/web-common/runtime-client";
import { derived, readable, writable, type Readable } from "svelte/store";
import {
  collectControls,
  CONTROL_URL_PREFIX,
  controlsForPath,
  controlsInEffect,
  parseControlValue,
  serializeControlValue,
  type AppliedControl,
  type ControlState,
  type ResolvedControl,
} from "./controls";

/** What a viewer did with the controls, for usage tracking. A reset has no single control. */
export type ControlUse = (
  action: "change" | "reset",
  control?: ResolvedControl,
) => void;

/**
 * Holds the viewer controls of a canvas and their values. The URL is the source of truth:
 * each control that isn't on its default has a `c.<scope>.<name>` search param.
 */
export class ControlsManager {
  /** Every control on the canvas, with its current values. */
  readonly all: Readable<AppliedControl[]>;
  /** Controls whose value differs from their default. */
  readonly changed: Readable<AppliedControl[]>;

  /** URL key of the control the viewer is pointing at, so the widgets it changes can show it. */
  readonly hovered = writable<string | null>(null);

  /** The URL params that hold control values. */
  private readonly searchParams: Readable<URLSearchParams>;
  /**
   * The search string of the last navigation until it lands, so that changes made in a row,
   * like a pivot cell click that sets its row's and its column's control, build on each other.
   */
  private pendingSearch: string | null = null;
  /** The canvas spec while controls are enabled, and none while they aren't. */
  private readonly activeSpec: Readable<V1CanvasSpec | undefined>;

  constructor(
    private readonly spec: Readable<V1CanvasSpec | undefined>,
    searchParams: Readable<URLSearchParams>,
    /**
     * Whether controls are on. When false they are inert: no control applies, not even its
     * default, so the canvas shows what it would without them.
     */
    readonly enabled: Readable<boolean> = readable(true),
    /**
     * Called with the new search string before each navigation. The canvas restores its
     * last-visited state when the URL has no params, which would bring back the values of
     * controls that were just reset, so it must learn the new state first.
     */
    private readonly onNavigate: (search: string) => void = () => {},
    /** Called when a viewer changes or resets controls. */
    private readonly onUse: ControlUse = () => {},
  ) {
    this.searchParams = searchParams;
    this.activeSpec = derived([spec, enabled], ([$spec, $enabled]) =>
      $enabled ? $spec : undefined,
    );
    const activeSpec = this.activeSpec;
    this.all = derived([activeSpec, searchParams], ([$spec, $params]) =>
      collectControls($spec).map((c) => apply(c, $params)),
    );
    this.changed = derived([activeSpec, searchParams], ([$spec, $params]) =>
      collectControls($spec)
        .filter((c) => {
          const raw = $params.get(c.urlKey);
          if (raw === null) return false;
          const { valid, ...state } = parseControlValue(c.control, raw);
          return valid && serializeControlValue(c.control, state) !== undefined;
        })
        .map((c) => apply(c, $params)),
    );
  }

  /**
   * The controls in effect for the item at a YAML path: its own, then its container's or tab's,
   * where the nearest that is set wins (see controlsInEffect).
   * The path is read on every evaluation, since an item's path changes when rows move.
   */
  forPath(getPath: () => (string | number)[]): Readable<AppliedControl[]> {
    return derived([this.activeSpec, this.searchParams], ([$spec, $params]) =>
      controlsInEffect(
        controlsForPath($spec, getPath()).map((c) => apply(c, $params)),
      ),
    );
  }

  /**
   * The controls declared for the item at a YAML path, none of them set, even to its default.
   * What a title's placeholders read while controls are off: what the widget shows without them.
   */
  unsetForPath(getPath: () => (string | number)[]): Readable<AppliedControl[]> {
    return derived(this.spec, ($spec) =>
      controlsForPath($spec, getPath()).map((c) => ({
        ...c,
        values: null,
        filter: undefined,
      })),
    );
  }

  /** What a control is set to now, including a change whose navigation hasn't landed yet. */
  stateOf(control: ResolvedControl): ControlState {
    const { values, filter } = apply(control, this.currentParams());
    return { values, filter };
  }

  /** Sets what a control is set to. Null values and no filter mean it isn't set. */
  set(control: ResolvedControl, state: ControlState) {
    if (typeof window === "undefined") return;
    const params = this.currentParams();
    const before = params.toString();
    const raw = serializeControlValue(control.control, state);
    if (raw === undefined) params.delete(control.urlKey);
    else params.set(control.urlKey, raw);
    // A filter chip also reports when it closes without a change.
    if (params.toString() === before) return;
    this.onUse("change", control);
    this.navigate(params);
  }

  /** Resets the controls with these URL keys to their defaults, e.g. those of one level's bar. */
  reset(urlKeys: string[]) {
    if (typeof window === "undefined") return;
    const params = this.currentParams();
    for (const urlKey of urlKeys) params.delete(urlKey);
    this.onUse("reset");
    this.navigate(params);
  }

  /**
   * Drops the URL values of controls that an edit of the canvas removed or changed: a removed
   * control leaves nothing behind in the URL, or in the last-visited state the preview restores,
   * and an edited one starts from its new default. `also` names more controls to drop, e.g. the
   * ones whose values were just saved as their defaults.
   */
  forgetEdited(
    previous: V1CanvasSpec | undefined,
    next: V1CanvasSpec | undefined,
    also: string[] = [],
  ) {
    if (!previous || !next) return;
    const definitions = new Map(
      collectControls(next).map((c) => [c.urlKey, JSON.stringify(c.control)]),
    );
    this.forget([
      ...also,
      ...collectControls(previous)
        .filter((c) => definitions.get(c.urlKey) !== JSON.stringify(c.control))
        .map((c) => c.urlKey),
    ]);
  }

  /**
   * Drops the URL values of these controls after an edit of the canvas. The edit didn't come from
   * the viewer: no history entry, and the editor keeps its focus.
   */
  forget(urlKeys: string[]) {
    if (typeof window === "undefined") return;
    const params = this.currentParams();
    const stale = urlKeys.filter((key) => params.has(key));
    if (!stale.length) return;
    for (const key of stale) params.delete(key);
    this.navigate(params, {
      replaceState: true,
      keepFocus: true,
      noScroll: true,
    });
  }

  private currentParams(): URLSearchParams {
    return new URLSearchParams(this.pendingSearch ?? window.location.search);
  }

  private navigate(
    params: URLSearchParams,
    options?: Parameters<typeof goto>[1],
  ) {
    const search = params.toString();
    this.onNavigate(search);
    this.pendingSearch = search;
    const url = `?${search}`;
    (options ? goto(url, options) : goto(url))
      .catch(console.error)
      .finally(() => {
        if (this.pendingSearch === search) this.pendingSearch = null;
      });
  }
}

function apply(c: ResolvedControl, params: URLSearchParams): AppliedControl {
  const { values, filter } = parseControlValue(c.control, params.get(c.urlKey));
  return { ...c, values, filter };
}

export { CONTROL_URL_PREFIX };
