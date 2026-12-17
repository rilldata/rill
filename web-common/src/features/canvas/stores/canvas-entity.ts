import { saveControlDefaults } from "@rilldata/web-common/features/canvas/controls/control-edit";
import {
  CONTROL_URL_PREFIX,
  ControlsManager,
} from "@rilldata/web-common/features/canvas/controls/controls-manager";
import { trackControlUse } from "@rilldata/web-common/features/canvas/controls/track";
import { BehaviourEventAction } from "@rilldata/web-common/metrics/service/BehaviourEventTypes";
import { featureFlags } from "@rilldata/web-common/features/feature-flags";
import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { goto } from "$app/navigation";
import {
  selectedInSurface,
  toggleInSelection,
  toggleSurfaceInSelection,
  type ExactSelection,
} from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
import {
  useCanvas,
  type CanvasResponse,
} from "@rilldata/web-common/features/canvas/selector";
import type { CanvasSpecResponseStore } from "@rilldata/web-common/features/canvas/types";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import {
  V1ExploreComparisonMode,
  type V1CanvasPreset,
  type V1CanvasRow,
  type V1CanvasSpec,
  type V1ComponentSpecRendererProperties,
  type V1ExploreTimeRange,
  type V1MetricsView,
  type V1MetricsViewSpec,
  type V1Resource,
  type V1ThemeSpec,
} from "@rilldata/web-common/runtime-client";
import {
  derived,
  get,
  writable,
  type Readable,
  type Unsubscriber,
} from "svelte/store";
import { parseDocument, YAMLMap, isMap, type Pair } from "yaml";
import type { FileArtifact } from "../../entity-management/file-artifact";
import { fileArtifacts } from "../../entity-management/file-artifacts";
import { ResourceKind } from "../../entity-management/resource-selectors";
import { MetricsViewSelectors } from "../../metrics-views/metrics-view-selectors";
import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
import type { CanvasComponentType, ComponentSpec } from "../components/types";
import {
  COMPONENT_CLASS_MAP,
  createComponent,
  getComponentInstanceType,
  isChartComponentType,
  isTableComponentType,
} from "../components/util";
import { oneFilterPerMetricsView } from "../filters/canvas-filter-expressions";
import { defaultBlockName } from "./block-edit";
import { Grid } from "./grid";
import { RowsBlock, type LayoutBlock } from "./layout-blocks";
import { TabGroup } from "./tab-group";
import { getDefaultComparisonRange } from "@rilldata/web-common/features/dashboards/time-controls/time-range-utils";
import { Theme } from "../../themes/theme";
import { createResolvedThemeStore } from "../../themes/selectors";
import { ExploreStateURLParams } from "../../dashboards/url-state/url-params";
import {
  canvasItemInstanceId,
  containerRowsPath,
  DEFAULT_DASHBOARD_WIDTH,
  forEachRowsList,
  positionKeyPrefix,
  rowsPathOfComponent,
} from "../layout-util";
import { createCustomMapStore } from "@rilldata/web-common/lib/custom-map-store";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { ExpressionFilterManager } from "@rilldata/web-common/features/dashboards/filters/ExpressionFilterManager.svelte.ts";
import {
  convertExpressionToMetricsSQL,
  setPinnedAndRequiredFilters,
} from "@rilldata/web-common/features/dashboards/filters/utils.ts";
import { convertExpressionToFilterParam } from "@rilldata/web-common/features/dashboards/url-state/filters/converters.ts";
import { flattenExpression } from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { CanvasDashboardConfigProvider } from "@rilldata/web-common/features/dashboards/providers/DashboardConfigProvider.svelte.ts";
import { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";

export const lastVisitedState = new Map<string, string>();

// URL param encoding each tab group's active tab as comma-separated `tabgroup_name.tab_name`
// references, e.g. `?tabs=deep_dive.detail,financials.costs`.
export const CANVAS_TABS_URL_PARAM = "tabs";

// Encode a group or tab name for the `tabs` URL param. encodeURIComponent already escapes the
// "," pair delimiter; we additionally escape "." so a name can't be confused with the
// "group.tab" separator. decodeURIComponent restores both on read.
function encodeTabKey(name: string): string {
  return encodeURIComponent(name).replace(/\./g, "%2E");
}

// Store for managing URL search parameters
// Which may be in the URL or in the Canvas YAML
// Set returns a boolean indicating whether the value was set
// An exact selection with nothing selected; see `CanvasEntity.exactMeasures`.
const NO_EXACT_SELECTION: ExactSelection = { contextKey: "", surfaces: {} };

export class CanvasEntity {
  componentsStore = createCustomMapStore<BaseCanvasComponent>();
  _rows: Grid = new Grid(this);
  // Ordered list of top-level layout blocks (plain rows, tab groups and containers).
  // For canvases without blocks this mirrors _rows one-to-one; blocks are rendered from here.
  layout = writable<LayoutBlock[]>([]);
  // Tab groups and containers keyed by their name, which is unique across both kinds.
  // They are reused across spec updates so their state survives: a group's active tab, a
  // container's grid. The editor names every block before an edit (see nameBlocks), so an
  // edit that moves blocks keeps their keys.
  private readonly blocks = new Map<string, TabGroup | RowsBlock>();

  // Viewer controls (see features/canvas/controls) and their values, which live in the URL
  controls: ControlsManager;

  // Metrics view selectors
  metricsView: MetricsViewSelectors;
  dashboardProvider: CanvasDashboardConfigProvider;

  // Expression filter manager
  expressionFilterManager: ExpressionFilterManager;

  // Time filter manager
  timeFilterManager: TimeFilterManager;
  // Whether each of the canvas' metrics views has a time dimension.
  hasTimeSeriesMap: Readable<Map<string, boolean>>;

  fileArtifact: FileArtifact | undefined;

  selectedComponent = writable<string | null>(null);
  activeComponent = writable<string | null>(null);
  // Name of the block (tab group or container) currently selected for editing, which drives
  // the block inspector panel. Mutually exclusive with selectedComponent.
  selectedBlock = writable<string | null>(null);
  parsedContent: Readable<ReturnType<typeof parseDocument>>;
  public specStore: CanvasSpecResponseStore;
  // Tracks whether the canvas been loaded (and rows processed) for the first time
  firstLoad = writable(true);
  themeName = writable<string | undefined>(undefined);
  theme: Readable<Theme | undefined>;
  unsubscriber: Unsubscriber | undefined;
  private searchParams = writable<URLSearchParams>(new URLSearchParams());
  // Measures the viewer switched to their `exact_expression`, per surface (a
  // component, or one leaderboard of a leaderboard component; see
  // `canvasExactSurface`), tied to the URL params (time, comparison, grain,
  // timezone, filters, tabs) they were selected in. The selection resets as
  // soon as those params change (see onUrlChange), so exact values are only
  // fetched after an explicit click. Tab memory only: never serialized.
  exactMeasures = writable<ExactSelection>(NO_EXACT_SELECTION);
  // This may sometimes be false due to discrepancy between two different ways
  // of storing the same state in the URL namely dimension IN (['value']) vs  dimension IN ('value')
  defaultUrlParamsStore = writable<URLSearchParams>(new URLSearchParams());
  filtersEnabledStore = writable<boolean>(true);
  _embeddedTheme = writable<V1ThemeSpec | undefined>(undefined);
  _metricsViews = writable<Record<string, V1MetricsView | undefined>>({});
  bannerStore = writable<string | undefined>(undefined);
  // YAML paths of the canvas elements hidden from the current user by `if` conditions or data access,
  // such as "rows.0.items.1". Only the editor receives them; viewers get a canvas without that content.
  hiddenPaths = writable<Set<string>>(new Set());
  _maxWidth = writable<number>(DEFAULT_DASHBOARD_WIDTH);
  // The canvas's `text_size` preset: the default for its components' text.
  // Undefined when the canvas does not set one. See features/canvas/text-size.ts.
  textSize = writable<string | undefined>(undefined);
  titleStore = writable<string>("");
  // True only while this canvas is capturing a PDF export. Gates the off-screen
  // export render (see CanvasPdfExportView) and force-enables every component's
  // data query (see BaseCanvasComponent.dataEnabled) so all components fetch and
  // render regardless of the lazy-load latch, without mutating that latch.
  exportMode = writable<boolean>(false);
  // Whether the PDF export renders every tab of each tab group (stacked in strip
  // order) or only each group's active tab. Set by exportCanvasPdf alongside
  // exportMode; read by CanvasPdfExportView.
  exportAllTabs = writable<boolean>(true);

  // This is to skip processing the spec the first time the store updates with a value
  // We've already called it as part of the constructor
  firstTimeLoad = true;
  // The canvas spec processSpec last handled, to tell which viewer controls an edit changed.
  private processedSpec: V1CanvasSpec | undefined;
  // Whether the canvas has handled the URL it opened on, with its spec in.
  private openedOnUrl = false;
  // URL keys of the viewer controls whose values "Save as default" just wrote to the YAML.
  // Their URL values go once the canvas comes back with the new defaults.
  private savedControlKeys: string[] = [];

  private subscribers = 0;
  // Set by dispose.
  disposed = false;

  constructor(
    public name: string,
    public instanceId: string,
    private spec: CanvasResponse,
    readonly client: RuntimeClient,
    public allowUnvalidatedSpec = false,
  ) {
    this.specStore = useCanvas(
      client,
      name,
      {},
      queryClient,
      allowUnvalidatedSpec,
    );

    this.theme = createResolvedThemeStore(
      this.themeName,
      this.specStore,
      this.client,
    );

    this.controls = new ControlsManager(
      derived(this.specStore, ($spec) => $spec.data?.canvas),
      this.searchParams,
      featureFlags.canvasControls,
      (search) => this.saveSnapshot(search),
      (action, control) =>
        trackControlUse(
          action === "change"
            ? BehaviourEventAction.CanvasControlChange
            : BehaviourEventAction.CanvasControlReset,
          this.name,
          control,
        ),
    );

    // Let the embed layer (CanvasDashboardEmbed) drive themeName;
    // initialise with no override here so createResolvedThemeStore falls
    // back to the dashboard's own theme from the spec unless an embed
    // override is applied.
    this.themeName.set(undefined);

    this.metricsView = new MetricsViewSelectors(
      this.client,
      this._metricsViews,
    );
    this.dashboardProvider = new CanvasDashboardConfigProvider(
      this.client,
      name,
      allowUnvalidatedSpec,
    );

    this.expressionFilterManager = new ExpressionFilterManager(
      this.dashboardProvider.metricsViewsProvider,
      this.dashboardProvider.yamlConfigProvider,
    );
    // A component that filters through its own interactions, a pivot click to filter for example,
    // keeps its active state. Any other filter change, the filter bar or another component,
    // releases it so the component drops its click selections.
    // Not unsubscribed: the emitter belongs to a manager this entity owns, so the two are
    // discarded together, and `dispose` can be followed by another `acquire`.
    this.expressionFilterManager.on("filter-changed", ({ source }) => {
      if (source && source === get(this.activeComponent)) return;
      this.clearActiveComponent();
    });
    this.expressionFilterManager.storeSync.syncToUrl("clear=true");

    this.timeFilterManager = new TimeFilterManager(
      this.client,
      this.dashboardProvider.metricsViewsProvider,
      this.dashboardProvider.yamlConfigProvider,
    );
    this.timeFilterManager.storeSync.syncToUrl("clear=true");

    this.hasTimeSeriesMap = derived(
      this._metricsViews,
      (metricsViews) =>
        new Map(
          Object.entries(metricsViews).map(([metricsViewName, metricsView]) => [
            metricsViewName,
            !!metricsView?.state?.validSpec?.timeDimension,
          ]),
        ),
    );

    this.processSpec(this.spec);
  }

  checkAndSetMaxWidth = ({ maxWidth }: V1CanvasSpec) => {
    const currentValue = get(this._maxWidth);

    if (maxWidth && maxWidth !== currentValue) {
      this._maxWidth.set(maxWidth);
    }
  };

  checkAndSetHasBanner = ({ banner }: V1CanvasSpec) => {
    const currentValue = get(this.bannerStore);
    if (banner !== currentValue) {
      this.bannerStore.set(banner);
    }
  };

  checkAndSetDefaultParams = ({ defaultPreset, timeRanges }: V1CanvasSpec) => {
    const defaultSearchParams = getDefaults(defaultPreset ?? {}, timeRanges);
    const currentDefaultParams = get(this.defaultUrlParamsStore);
    if (defaultSearchParams.toString() !== currentDefaultParams.toString()) {
      this.defaultUrlParamsStore.set(defaultSearchParams);
    }
  };

  checkAndSetFilterEnabled = ({ filtersEnabled }: V1CanvasSpec) => {
    if (filtersEnabled === undefined) {
      filtersEnabled = true;
    }

    const currentValue = get(this.filtersEnabledStore);
    if (filtersEnabled !== currentValue) {
      this.filtersEnabledStore.set(filtersEnabled);
    }
  };

  checkAndSetEmbeddedTheme = ({ embeddedTheme }: V1CanvasSpec) => {
    const currentValue = get(this._embeddedTheme);
    if (embeddedTheme !== currentValue) {
      this._embeddedTheme.set(embeddedTheme);
    }
  };

  checkAndSetHiddenPaths = (paths: string[] | undefined) => {
    const next = new Set(paths ?? []);
    const current = get(this.hiddenPaths);
    if (
      next.size !== current.size ||
      [...next].some((path) => !current.has(path))
    ) {
      this.hiddenPaths.set(next);
    }
  };

  checkAndSetFileArtifact = (filePath: string | undefined) => {
    if (!filePath) return;
    if (!this.fileArtifact) {
      const fileArtifact = fileArtifacts.getFileArtifact(filePath);

      if (!fileArtifact) {
        return;
      }

      this.fileArtifact = fileArtifact;

      if (!this.parsedContent) {
        this.parsedContent = derived(
          fileArtifact.editorContent,
          (editorContent) => {
            const parsed = parseDocument(editorContent ?? "");
            return parsed;
          },
        );
      }
    }
  };

  processSpec = (response: CanvasResponse) => {
    const { canvas, components, metricsViews, filePath } = response;
    const validSpec = canvas;
    if (!validSpec) return;

    this.controls.forgetEdited(
      this.processedSpec,
      validSpec,
      this.savedControlKeys,
    );
    this.savedControlKeys = [];
    this.processedSpec = validSpec;

    if (metricsViews) this._metricsViews.set(metricsViews);

    this.checkAndSetFilterEnabled(validSpec);
    this.checkAndSetFileArtifact(filePath);
    this.checkAndSetDefaultParams(validSpec);
    this.checkAndSetEmbeddedTheme(validSpec);
    this.checkAndSetHasBanner(validSpec);
    this.checkAndSetMaxWidth(validSpec);

    this.titleStore.set(validSpec.displayName ?? "");
    this.textSize.set(validSpec.textSize || undefined);
    this.checkAndSetHiddenPaths(response.hiddenPaths);

    this.processRows({ canvas, components, metricsViews, filePath });
  };

  saveDefaultFilters = async () => {
    // Temporary solution to wait for any pending filter updates to propagate
    // This happens when a user has changed a filter but not yet
    // clicked out of the filter input box to save the values
    await new Promise((resolve) => {
      setTimeout(resolve, 100);
    });

    const { pinnedFilters, requiredFilters } =
      this.dashboardProvider.yamlConfigProvider;

    // Persist pinned and required independently. Render-time treats a filter as
    // visible whenever it's in either set, so we don't dedupe here: doing so
    // would silently drop the pin flag if a user later toggled required off.
    const pinnedNames = pinnedFilters
      .map((f) => f.split("::").pop())
      .filter(Boolean) as string[];
    const requiredNames = requiredFilters
      .map((f) => f.split("::").pop())
      .filter(Boolean) as string[];
    const timeRange = this.timeFilterManager.timeRange;
    const comparisonOn = this.timeFilterManager.showComparison;

    // The keys the YAML already has keep their spelling, so saving doesn't rename them.
    const savedFilters: unknown = get(this.parsedContent).getIn([
      "defaults",
      "filters",
    ]);
    const filters = oneFilterPerMetricsView(
      this.expressionFilterManager.topLevelJoiner.expr,
      isMap(savedFilters)
        ? savedFilters.items.map((item) => String(item.key))
        : [],
    );
    const filterSQLs = await Promise.all(
      filters.map(
        async ([name, expr]) =>
          [
            name,
            await convertExpressionToMetricsSQL(this.client, expr),
          ] as const,
      ),
    );

    const filterMap = new YAMLMap();
    for (const [name, sql] of filterSQLs) {
      if (sql) filterMap.add({ key: name, value: sql });
    }

    // Read the YAML document AFTER the async work so any component edits
    // that landed in editorContent during the await are preserved. Reading
    // before the await captures a stale Document whose round-trip back to
    // disk would drop those components. The mutate-and-write below runs
    // synchronously to keep the read-modify-write atomic.
    const yaml = get(this.parsedContent);

    setPinnedAndRequiredFilters(yaml, pinnedNames, requiredNames);

    if (timeRange) {
      yaml.setIn(["defaults", "time_range"], timeRange);
    }

    if (comparisonOn) {
      yaml.setIn(["defaults", "comparison_mode"], "time");
    } else {
      try {
        yaml.deleteIn(["defaults", "comparison_mode"]);
      } catch {
        // no-op
      }
    }

    yaml.setIn(["defaults", "filters"], filterMap);

    // What viewers picked in the viewer controls becomes what those controls start from.
    // A filter that excludes or matches text can't be a `default`, which lists values to
    // include: it stays in the URL, and the author is told why the view isn't the default yet.
    const changedControls = get(this.controls.changed);
    const savedControls = saveControlDefaults(yaml, changedControls);
    this.savedControlKeys = savedControls.map((c) => c.urlKey);
    if (savedControls.length < changedControls.length) {
      eventBus.emit("notification", {
        message: m.canvas_controls_default_not_saved(),
      });
    }

    if (yaml.contents && isMap(yaml.contents)) {
      yaml.contents.items.sort(customKeySort);
    }

    const newContent = yaml.toString();

    this.fileArtifact?.updateEditorContent(newContent, false, true);

    // Navigate to new URL after update
    let firstUpdate = true;
    const unsub = this.defaultUrlParamsStore.subscribe((newParam) => {
      if (firstUpdate) {
        firstUpdate = false;
        return;
      }
      goto(`?${newParam.toString()}`).catch(console.error);
      unsub();
    });
  };

  clearDefaultFilters = () => {
    const yaml = get(this.parsedContent);

    try {
      yaml.deleteIn(["defaults", "filters"]);
      yaml.deleteIn(["defaults", "time_range"]);
      yaml.deleteIn(["defaults", "comparison_mode"]);
    } catch {
      // no-op
    }

    const defaultSize = yaml.get("defaults").items.length;
    if (defaultSize === 0) {
      try {
        yaml.delete("defaults");
      } catch {
        // no-op
      }
    }

    try {
      yaml.delete("filters");
    } catch {
      // no-op
    }

    const newContent = yaml.toString();

    this.fileArtifact?.updateEditorContent(newContent, false, true);
  };

  onUrlChange = async ({
    url: { searchParams, pathname },
    projectId,
    isolated = false,
  }: {
    url: URL;
    projectId?: string;
    // Isolated consumers (e.g. the scheduled report dialog and export page) apply the given
    // params as-is: no redirects to last-visited/bookmark/default state (which would rewrite
    // the host page's URL) and no last-visited snapshot (their state is not a canvas visit).
    isolated?: boolean;
  }) => {
    if (!isolated) {
      const redirected = await this.handleCanvasRedirect({
        canvasName: this.name,
        searchParams,
        pathname,

        projectId,
      });

      if (redirected) return;
    }

    // The same URL reported again, as when the canvas's spec refreshes, isn't a new visit.
    // Saving it would overwrite the state a viewer control navigation that hasn't reached the
    // URL yet has saved (see ControlsManager), and once that navigation leaves the URL without
    // params the canvas would restore the control values it dropped.
    const visited =
      searchParams.toString() !== get(this.searchParams).toString();
    this.searchParams.set(searchParams);
    // The query context changed: new queries are approximate again.
    this.exactMeasures.update((selection) =>
      selection.contextKey === searchParams.toString()
        ? selection
        : NO_EXACT_SELECTION,
    );
    if (!isolated && visited) {
      this.saveSnapshot(searchParams.toString());
    }
    // The canvas has opened on its URL once its spec, which holds the defaults, is in.
    if (this.processedSpec) this.openedOnUrl = true;
    this.expressionFilterManager.storeSync.setUrlParams(searchParams);
    this.timeFilterManager.storeSync.setUrlParams(searchParams);
    this.applyTabsFromURL(searchParams);
  };

  /**
   * Switches a measure of one surface between its approximate default and its
   * exact variant for the current query context. Only that surface follows:
   * a click re-runs the queries of one component (or one leaderboard).
   */
  toggleExactMeasure = (surface: string, measureName: string) => {
    const contextKey = get(this.searchParams).toString();
    this.exactMeasures.update(
      (selection) =>
        toggleInSelection(selection, contextKey, surface, measureName) ??
        NO_EXACT_SELECTION,
    );
  };

  /**
   * Switches a whole surface between approximate and exact: every given
   * measure becomes exact, or the surface returns to approximate when all of
   * them are exact already. For components with one chip for all their
   * measures (charts).
   */
  toggleExactSurface = (surface: string, measureNames: readonly string[]) => {
    const contextKey = get(this.searchParams).toString();
    this.exactMeasures.update(
      (selection) =>
        toggleSurfaceInSelection(
          selection,
          contextKey,
          surface,
          measureNames,
        ) ?? NO_EXACT_SELECTION,
    );
  };

  /**
   * The measures the viewer selected as exact in a surface, for the current
   * query context.
   */
  selectedExactMeasures = (surface: string): Readable<ReadonlySet<string>> =>
    derived(
      [this.exactMeasures, this.searchParams],
      ([selection, searchParams]) =>
        selectedInSurface(selection, searchParams.toString(), surface),
    );

  /**
   * Non-reactive variant of `selectedExactMeasures`, for derivations that
   * already subscribe to `exactMeasures`.
   */
  currentExactMeasures = (surface: string): ReadonlySet<string> =>
    selectedInSurface(
      get(this.exactMeasures),
      get(this.searchParams).toString(),
      surface,
    );

  // Acquires a reference to the entity. The cached entity is shared across
  // consumers (e.g. an unmounting editor and a mounting preview overlap during
  // navigation), so its spec subscription must survive as long as any consumer
  // needs it. Subscribes on the first consumer; idempotent thereafter.
  acquire = () => {
    this.subscribers++;
    if (this.unsubscriber) return; // already subscribed
    this.unsubscriber = this.specStore.subscribe(({ data }) => {
      if (this.firstTimeLoad) {
        this.firstTimeLoad = false;
        return;
      }
      if (data) {
        this.processSpec(data);
      }
    });
  };

  // Releases a consumer's reference. Tears down only once the last consumer
  // releases; balanced against acquire. Without this, a stale entity left over
  // from a "reset to defaults" save keeps reacting to spec emissions and races
  // the live entity over URL and YAML writes.
  release = () => {
    if (this.subscribers === 0) return; // guard against unbalanced release
    this.subscribers--;
    if (this.subscribers > 0) return;
    this.dispose();
  };

  // Unconditionally tears down the spec subscription, every child component
  // and the filter providers, regardless of the reference count. Runs once the
  // last consumer releases the entity, and when the entity is evicted from the
  // registry (mode switch or removeCanvasStore). A disposed entity is discarded,
  // never acquired again (see getCanvasStoreUnguarded); a subsequent release on
  // it is a safe no-op.
  dispose = () => {
    if (this.disposed) return;
    this.disposed = true;
    this.subscribers = 0;
    this.unsubscriber?.();
    this.unsubscriber = undefined;
    this.componentsStore.read().forEach((component) => component.destroy());
    this.componentsStore.reset();
    this.timeFilterManager.cleanup();
    this.dashboardProvider.cleanup?.();
  };

  handleCanvasRedirect = async ({
    canvasName,
    searchParams,
    pathname,
    projectId,
  }: {
    canvasName: string;
    searchParams: URLSearchParams;
    pathname: string;

    projectId?: string;
  }) => {
    // If there are no URL params, check for last visited state or home bookmark
    if (searchParams.size === 0) {
      const snapshotSearchParams = lastVisitedState.get(canvasName);

      // First priority
      if (snapshotSearchParams) {
        await goto(`?${snapshotSearchParams}`, { replaceState: true });
        return true;
      }

      // Second priority
      const deployed = projectId;

      if (deployed) {
        // TODO: bookmark specific code should only be in web-admin
        let homeBookmarkUrlSearch: string | undefined = undefined;
        try {
          // Only gets imported in admin context
          const { getAdminServiceListBookmarksQueryOptions } = await import(
            "@rilldata/web-admin/client"
          );

          const queryOptions = getAdminServiceListBookmarksQueryOptions({
            projectId,
            resourceKind: ResourceKind.Canvas,
            resourceName: canvasName,
          });

          const response = await queryClient.fetchQuery(queryOptions);

          const homeBookmark = response.bookmarks?.find(
            (bookmark) => bookmark.default,
          );

          homeBookmarkUrlSearch = homeBookmark?.urlSearch;
        } catch (e) {
          console.error("Error fetching bookmarks for canvas redirect:", e);
        }

        if (homeBookmarkUrlSearch) {
          await goto(homeBookmarkUrlSearch, { replaceState: true });
          return true;
        }
      }

      // Third priority
      const defaultParamsString = get(this.defaultUrlParamsStore).toString();

      if (defaultParamsString) {
        await goto(`?${defaultParamsString}`, {
          replaceState: true,
        });
        return true;
      }
    } else if (searchParams.get("default")) {
      // If the default parameter exists, we clear last visited state and redirect to clean URL
      lastVisitedState.set(canvasName, "");

      await goto(pathname, { replaceState: true });
      return true;
    } else if (
      [...searchParams.keys()].every((key) =>
        key.startsWith(CONTROL_URL_PREFIX),
      ) &&
      // Only the link the canvas opened on: later URLs come from the viewer's own changes, or
      // are reports of an earlier URL, which a merge would bring control values back into.
      !this.openedOnUrl
    ) {
      // A link with viewer control values only, such as one written by hand, opens on the
      // canvas's defaults with those controls set, as a link with no params opens on the defaults.
      const defaults = get(this.defaultUrlParamsStore);
      if (defaults.size) {
        const params = new URLSearchParams(defaults);
        for (const [key, value] of searchParams) params.set(key, value);
        await goto(`?${params.toString()}`, { replaceState: true });
        return true;
      }
    }
  };

  saveSnapshot = (filterState: string) => {
    lastVisitedState.set(this.name, filterState);
  };

  duplicateItem = (id: string) => {
    const component = this.componentsStore.getNonReactive(id);
    if (!component) return;
    const { pathInYAML, type, resource } = component;
    const { row: rowIndex, col: columnIndex } = rowColFromPath(pathInYAML);
    // Preserve the rows path so the duplicate lands in the same tab or container.
    const prefix = rowsPathOfComponent(pathInYAML);
    const path = constructPath(rowIndex, columnIndex, type, prefix);

    const existingResource = get(resource);

    const metricsViewName = existingResource?.component?.state?.validSpec
      ?.rendererProperties?.metrics_view as string | undefined;

    if (!metricsViewName) {
      throw new Error("No metrics view name found");
    }

    const metricsViewSpec = get(
      this.metricsView.getMetricsViewFromName(metricsViewName),
    ).metricsView;

    if (!metricsViewSpec) {
      throw new Error("No metrics view spec found");
    }

    const newResource = this.createOptimisticResource({
      type,
      row: rowIndex + 1,
      column: columnIndex,
      metricsViewName,
      metricsViewSpec,
      namePrefix: positionKeyPrefix(prefix),
    });

    const newComponent = createComponent(newResource, this, path);
    return newComponent.id;
  };

  // Once we have stable IDs, this can be simplified
  processRows = (response: Partial<CanvasResponse>) => {
    const newComponents = response.components;
    const existingKeys = new Set(this.componentsStore.read().keys());
    const rows = response.canvas?.rows;

    if (!rows) return;

    const set = new Set<string>();
    let createdNewComponent = false;
    const isFirstLoad = get(this.firstLoad);

    // Create/update component instances for every rows list: the top-level rows and those
    // nested in tabs and containers. The prefix is the YAML path at which the rows live
    // (top level is ["rows"]); the spec's proto shape differs from it (see forEachRowsList).
    forEachRowsList(rows, (rowList, prefix) => {
      rowList.forEach((row, rowIndex) => {
        const items = row.items ?? [];
        items.forEach((item, columnIndex) => {
          const componentName = item.component;
          if (!componentName) return;

          // Items referencing an externally defined component get a positional
          // instance id, so multiple references to the same component (with
          // different params) each have their own instance and state.
          const instanceId = canvasItemInstanceId(
            item,
            rowIndex,
            columnIndex,
            positionKeyPrefix(prefix),
          );
          set.add(instanceId);

          const newResource = newComponents?.[componentName];
          if (!newResource) {
            throw new Error("No component found: " + componentName);
          }

          const newType = getComponentInstanceType(
            newResource,
            item,
            this.allowUnvalidatedSpec,
          );
          const existingClass = this.componentsStore.getNonReactive(instanceId);
          const path = constructPath(rowIndex, columnIndex, newType, prefix);

          if (existingClass && areSameType(newType, existingClass.type)) {
            existingClass.update(newResource, path, item);
          } else {
            createdNewComponent = true;
            // Tear down the replaced instance's spec subscription before
            // overwriting it, otherwise the orphan keeps mutating shared
            // filter/time state.
            existingClass?.destroy();
            this.componentsStore.set(
              instanceId,
              createComponent(newResource, this, path, item, instanceId),
            );
          }
        });
      });
    });

    const didUpdateRowCount = this.processLayout(rows);

    existingKeys.difference(set).forEach((componentName) => {
      const component = this.componentsStore.getNonReactive(componentName);
      if (component) {
        component.destroy();
        this.componentsStore.delete(componentName);
      }
    });

    // Calling this function triggers the rows to rerender, ensuring they're up to date
    // with the components Map, which is not reactive
    if ((!didUpdateRowCount && createdNewComponent) || isFirstLoad) {
      this._rows.refresh();
      this.firstLoad.set(false);
    }

    this.selectedComponent.update(($) => $);
  };

  // Build the ordered list of layout blocks (plain rows, tab groups and containers) from
  // the spec, and sync the underlying grids: _rows holds the top-level plain rows (in order),
  // while each tab group owns a grid per tab and each container owns one grid.
  private processLayout = (rows: V1CanvasRow[]): boolean => {
    const freeRows: V1CanvasRow[] = [];
    // The spec row index of each free row, so instance ids match the ones computed
    // in processRows (which walks the full spec, including tabs and containers).
    const freeRowSpecIndices: number[] = [];
    const layout: LayoutBlock[] = [];
    const seenBlockNames = new Set<string>();

    // The block instance under the name, reused so its state survives the update. A new one
    // is made when there is none, or when the name now belongs to a block of the other kind.
    const reuse = <T extends TabGroup | RowsBlock>(
      name: string,
      type: abstract new (...args: never[]) => T,
      create: () => T,
    ): T => {
      seenBlockNames.add(name);
      const existing = this.blocks.get(name);
      if (existing instanceof type) return existing;
      const created = create();
      this.blocks.set(name, created);
      return created;
    };

    rows.forEach((row, rowIndex) => {
      if (row.tabGroup) {
        const name =
          row.tabGroup.name ?? defaultBlockName("tab-group", rowIndex);
        const group = reuse(name, TabGroup, () => new TabGroup(this, name));
        group.updateFromSpec(
          name,
          row.tabGroup.tabs ?? [],
          rowIndex,
          row.tabGroup.equalHeight,
        );
        layout.push({ kind: "tab-group", rowIndex, group });
      } else if (row.container) {
        const name =
          row.container.name ?? defaultBlockName("container", rowIndex);
        const rowsPath = containerRowsPath(rowIndex);
        const container = reuse(
          name,
          RowsBlock,
          () => new RowsBlock(this, name, "", rowsPath),
        );
        container.name = name;
        container.frame = !!row.container.frame;
        container.updateRows(row.container.rows ?? [], rowsPath);
        layout.push({ kind: "container", rowIndex, container });
      } else {
        layout.push({ kind: "row", rowIndex, freeRowIndex: freeRows.length });
        freeRowSpecIndices.push(rowIndex);
        freeRows.push(row);
      }
    });

    // Drop blocks that no longer exist in the spec.
    for (const name of [...this.blocks.keys()]) {
      if (!seenBlockNames.has(name)) this.blocks.delete(name);
    }

    const didUpdateRowCount = this._rows.updateFromCanvasRows(
      freeRows,
      (item, rowIndex, columnIndex) =>
        canvasItemInstanceId(
          item,
          freeRowSpecIndices[rowIndex] ?? rowIndex,
          columnIndex,
        ),
    );
    this.layout.set(layout);

    // In view mode, spec updates follow the URL. In the editor, URL changes are
    // applied in onUrlChange so spec churn from YAML edits does not reset local tab state.
    if (!this.allowUnvalidatedSpec) {
      this.applyTabsFromURL();
    }

    return didUpdateRowCount;
  };

  // Read the `tabs` URL param (group:tab pairs) and apply it to the matching tab groups.
  // Groups absent from the param are reset to their first tab so back/forward navigation
  // restores tab state symmetrically (a removed pair means "first tab").
  // Reads the window URL unless the caller provides the params (e.g. isolated consumers).
  applyTabsFromURL = (searchParams?: URLSearchParams) => {
    if (typeof window === "undefined") return;
    const param = (
      searchParams ?? new URLSearchParams(window.location.search)
    ).get(CANVAS_TABS_URL_PARAM);

    const active = new Map<string, string>();
    if (param) {
      for (const pair of param.split(",")) {
        // Split on the first "." into group and tab; both parts are encoded on write so any
        // "." / "," in a name is escaped and won't be mistaken for a delimiter.
        const sep = pair.indexOf(".");
        if (sep === -1) continue;
        const groupName = decodeURIComponent(pair.slice(0, sep));
        const tabName = decodeURIComponent(pair.slice(sep + 1));
        if (groupName && tabName) active.set(groupName, tabName);
      }
    }

    this.forEachTabGroup((group, name) => {
      const tabName = active.get(name);
      // In view mode, a group absent from the param is reset to its first tab so back/forward
      // restores state symmetrically. So is a group whose tab in the param isn't on the canvas,
      // e.g. a shared link to a tab that's hidden from this viewer.
      // In edit mode the active tab is editor-local (driven by clicks), so don't reset it here;
      // doing so on every URL change fought direct selection.
      const applied = !!tabName && group.setActiveByName(tabName);
      if (!applied && !this.allowUnvalidatedSpec) group.activeTabIndex.set(0);
    });
  };

  // Select a tab in a group and reflect every group's active tab in the URL.
  // Groups left on their first tab are omitted to keep the URL short.
  setActiveTabInURL = (groupName: string, tabName: string) => {
    const group = this.blocks.get(groupName);
    if (group instanceof TabGroup) group.setActiveByName(tabName);

    if (typeof window === "undefined") return;
    const params = new URLSearchParams(window.location.search);
    const pairs: string[] = [];
    this.forEachTabGroup((g, name) => {
      const index = get(g.activeTabIndex);
      const tab = get(g.tabs)[index];
      // Reference the active tab as `tabgroup_name.tab_name`, encoding each part.
      if (tab && index > 0) {
        pairs.push(`${encodeTabKey(name)}.${encodeTabKey(tab.name)}`);
      }
    });

    if (pairs.length) params.set(CANVAS_TABS_URL_PARAM, pairs.join(","));
    else params.delete(CANVAS_TABS_URL_PARAM);

    goto(`?${params.toString()}`, { replaceState: true }).catch(console.error);
  };

  private forEachTabGroup = (fn: (group: TabGroup, name: string) => void) => {
    this.blocks.forEach((block, name) => {
      if (block instanceof TabGroup) fn(block, name);
    });
  };

  // namePrefix disambiguates components nested in tabs and containers (e.g. "g2-t0-" or "c1-")
  // so they don't collide with top-level components at the same row/col. It mirrors
  // layout-util's generateId and the parser's position key (see positionKeyPrefix).
  generateId = (
    row: number | undefined,
    column: number | undefined,
    namePrefix = "",
  ) => {
    return `${this.name}--component-${namePrefix}${row ?? 0}-${column ?? 0}`;
  };

  createOptimisticResource = (options: {
    type: CanvasComponentType;
    row: number;
    column: number;
    metricsViewName: string;
    metricsViewSpec: V1MetricsViewSpec | undefined;
    spec?: ComponentSpec;
    namePrefix?: string;
  }): V1Resource => {
    const {
      type,
      row,
      column,
      metricsViewName,
      metricsViewSpec,
      namePrefix = "",
    } = options;

    const spec =
      options.spec ??
      COMPONENT_CLASS_MAP[type].newComponentSpec(
        metricsViewName,
        metricsViewSpec,
      );

    return {
      meta: {
        name: {
          name: this.generateId(row, column, namePrefix),
          kind: ResourceKind.Component,
        },
      },
      component: {
        state: {
          validSpec: {
            renderer: type,
            rendererProperties:
              spec as unknown as V1ComponentSpecRendererProperties,
          },
        },
        spec: {
          renderer: type,
          rendererProperties:
            spec as unknown as V1ComponentSpecRendererProperties,
        },
      },
    };
  };

  // Inspector inputs (component title/description, tab name/display name) commit their value
  // on blur. The elements that change the selection (canvas components, tab strip) are not
  // focusable in a way that blurs the input first, so the pending edit would otherwise be lost
  // or applied to the newly-selected target. Blurring the active element synchronously runs the
  // input's onBlur — which writes the edit to the editor content — before the selection changes
  // or the inspector panel unmounts. This is a single commit point for all blur-committed inputs.
  private commitPendingInspectorEdit = () => {
    if (typeof document === "undefined") return;
    const active = document.activeElement;
    if (active instanceof HTMLElement) active.blur();
  };

  setSelectedComponent = (id: string | null) => {
    if (id !== get(this.selectedComponent)) this.commitPendingInspectorEdit();
    // Selecting a component takes over the inspector from any selected block.
    if (id) this.selectedBlock.set(null);
    this.selectedComponent.set(id);
  };

  // Select a tab group or container for editing (opens the block inspector panel). Clears any
  // selected component so the two never fight over the inspector.
  setSelectedBlock = (name: string | null) => {
    if (name !== get(this.selectedBlock)) this.commitPendingInspectorEdit();
    if (name) this.selectedComponent.set(null);
    this.selectedBlock.set(name);
  };

  // Move a block's instance to its new key ahead of a rename, so its state (a group's active
  // tab) survives the next layout pass; a selection on the block follows it.
  renameBlockKey = (from: string, to: string) => {
    if (from === to) return;
    const block = this.blocks.get(from);
    if (block) {
      this.blocks.delete(from);
      this.blocks.set(to, block);
    }
    if (get(this.selectedBlock) === from) this.selectedBlock.set(to);
  };

  setActiveComponent = (id: string) => {
    this.activeComponent.set(id);
  };

  clearActiveComponent = () => {
    this.activeComponent.set(null);
  };

  removeComponent = (componentName: string) => {
    this.componentsStore.getNonReactive(componentName)?.destroy();
    this.componentsStore.delete(componentName);
  };
}

// A YAML path to a component's renderer block. For a top-level row it looks like
// ["rows", row, "items", col, type]; for a row nested in a tab or a container it is prefixed,
// e.g. ["rows", b, "tabs", t, "rows", row, "items", col, type] (the YAML omits the proto's
// tab_group wrapper) or ["rows", b, "rows", row, "items", col, type]. The path always ends
// with [..., "rows", row, "items", col, type], so row/col are read from the end.
export type ComponentPath = (string | number)[];

function constructPath(
  row: number,
  column: number,
  type: CanvasComponentType,
  prefix: (string | number)[] = ["rows"],
): ComponentPath {
  return [...prefix, row, "items", column, type];
}

/** Extract the row and column indices from a component path, regardless of any tab or container prefix. */
export function rowColFromPath(path: ComponentPath): {
  row: number;
  col: number;
} {
  return {
    row: Number(path.at(-4)),
    col: Number(path.at(-2)),
  };
}

function areSameType(
  newType: CanvasComponentType,
  existingType: CanvasComponentType,
) {
  if (newType === existingType) return true;

  // For chart types, check if they use the same component class
  if (isChartComponentType(existingType) && isChartComponentType(newType)) {
    const cartesian = [
      "bar_chart",
      "line_chart",
      "area_chart",
      "stacked_bar",
      "stacked_bar_normalized",
    ];

    if (cartesian.includes(existingType) && cartesian.includes(newType)) {
      return true;
    }
    return false;

    // FIXME: The below causes a fatal crash through a dependency cycle
    // const newComponent = CHART_CONFIG[newType].component;
    // const existingComponent = CHART_CONFIG[existingType].component;
    // return newComponent.name === existingComponent.name;
  }

  return isTableComponentType(existingType) && isTableComponentType(newType);
}

function getDefaults(
  defaultPreset: V1CanvasPreset,
  timeRanges: V1ExploreTimeRange[] | undefined,
) {
  const defaultSearchParams = new URLSearchParams();

  const resolvedRange = defaultPreset.timeRange;

  if (resolvedRange) {
    defaultSearchParams.set(ExploreStateURLParams.TimeRange, resolvedRange);
  }

  if (
    defaultPreset.comparisonMode ===
    V1ExploreComparisonMode.EXPLORE_COMPARISON_MODE_TIME
  ) {
    defaultSearchParams.set(
      ExploreStateURLParams.ComparisonTimeRange,
      getDefaultComparisonRange(defaultPreset.timeRange, timeRanges),
    );
  }

  Object.entries(defaultPreset?.filterExpr ?? {}).forEach(
    ([metricsViewName, { expression }]) => {
      if (expression) {
        const flattened = flattenExpression(expression);
        const urlFormat = convertExpressionToFilterParam(flattened, []);

        if (urlFormat) {
          defaultSearchParams.set(
            `${ExploreStateURLParams.Filters}.${metricsViewName}`,
            urlFormat,
          );
        }
      }
    },
  );

  return defaultSearchParams;
}

const customKeySort = (
  a: Pair<unknown, unknown>,
  b: Pair<unknown, unknown>,
) => {
  const priorityKeys = ["type", "display_name", "defaults", "filters"];
  const keyA = a.key?.toString();
  const keyB = b.key?.toString();
  const indexA = priorityKeys.indexOf(keyA ?? "");
  const indexB = priorityKeys.indexOf(keyB ?? "");

  if (indexA > -1 && indexB > -1) {
    return indexA - indexB;
  }
  if (indexA > -1) {
    return -1;
  }
  if (indexB > -1) {
    return 1;
  }
  return 0;
};
