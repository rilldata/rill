import { dynamicHeight } from "@rilldata/web-common/layout/layout-settings.ts";
import { guidGenerator } from "@rilldata/web-common/lib/guid.ts";
import { writable } from "svelte/store";

/**
 * Stores embed params in-memory so that the components that manipulate url need not be aware of these.
 * It can also increase the url size unnessarily, especially the `access_token`.
 */
export class EmbedStore {
  public readonly instanceId: string;
  public readonly runtimeHost: string;
  public readonly accessToken: string;
  public readonly adminToken: string;
  public readonly userEmail: string;
  /**
   * Array of missing required params.
   * instance_id, runtime_host and access_token are required params.
   */
  public readonly missingRequireParams: string[] = [];
  public readonly navigationEnabled: boolean;
  /**
   * Whether the embed's top navigation bar should render.
   * The bar is always hidden when navigation is disabled, regardless of `hide_navigation_bar`.
   * `hide_navigation_bar` only suppresses the bar in the navigation-enabled case, leaving
   * in-dashboard navigation such as the canvas drill-through to an explore dashboard intact.
   */
  public readonly navigationBarEnabled: boolean;
  /**
   * Tags that limit the dashboards the embed lists, from the `dashboard_tags` param.
   * When set, the home page, the dashboard switcher and the bookmarks list only show dashboards with any of these tags,
   * and the tag filter is hidden.
   * It decides which dashboards the embed lists, not which ones the user can access.
   */
  public readonly dashboardTags: string[];
  public readonly theme: string | null;
  public readonly themeMode: string | null;
  public readonly externalUserId: string | null;
  public readonly embedId: string;

  /**
   * Clean session storage for dashboards that are navigated to for the 1st time.
   * This way once the page is loaded, the dashboard state is persisted.
   * But the moment the user moves away to another page within the parent page, then it will be cleared next time the user comes back to the dashboard.
   */
  public readonly visibleExplores = new Set<string>();

  /**
   * Set once an explore dashboard has loaded, or has failed to load.
   * On an explore, the `ready` notification waits for it:
   * the explore applies its initial state when it loads, which would overwrite a state the host sent before that.
   */
  public readonly exploreLoaded = writable(false);

  private static _instance: EmbedStore | null = null;

  public static init(url: URL) {
    this._instance = new EmbedStore(url);
  }

  public static getInstance() {
    return this._instance;
  }

  public static isEmbedded() {
    return this._instance !== null;
  }

  private constructor(url: URL) {
    this.instanceId = url.searchParams.get("instance_id") ?? "";
    this.runtimeHost = url.searchParams.get("runtime_host") ?? "";
    this.accessToken = url.searchParams.get("access_token") ?? "";
    this.adminToken = url.searchParams.get("admin_token") ?? "";
    this.userEmail = url.searchParams.get("user_email") ?? "";
    this.navigationEnabled = url.searchParams.get("navigation") === "true";
    this.navigationBarEnabled =
      this.navigationEnabled &&
      url.searchParams.get("hide_navigation_bar") !== "true";
    this.dashboardTags = parseDashboardTags(
      url.searchParams.get("dashboard_tags"),
    );
    this.theme = url.searchParams.get("theme");
    this.themeMode = url.searchParams.get("theme_mode");
    this.externalUserId = url.searchParams.get("external_user_id");
    this.embedId = `embed-${guidGenerator()}`;

    if (!this.instanceId) {
      this.missingRequireParams.push("instance_id");
    }
    if (!this.runtimeHost) {
      this.missingRequireParams.push("runtime_host");
    }
    if (!this.accessToken) {
      this.missingRequireParams.push("access_token");
    }

    dynamicHeight.set(url.searchParams.get("dynamic_height") === "true");
  }
}

/**
 * Parses the `dashboard_tags` param, a JSON array of tags, since tags can contain commas.
 * A param that isn't one limits nothing.
 */
function parseDashboardTags(param: string | null): string[] {
  if (!param) return [];
  try {
    const tags: unknown = JSON.parse(param);
    if (!Array.isArray(tags)) return [];
    return tags.filter(
      (tag): tag is string => typeof tag === "string" && tag !== "",
    );
  } catch {
    return [];
  }
}
