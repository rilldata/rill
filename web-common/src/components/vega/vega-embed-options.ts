import type { ColorMapping } from "@rilldata/web-common/features/components/charts/types";
import { ComparisonDeltaPreviousSuffix } from "@rilldata/web-common/features/dashboards/filters/measure-filters/measure-filter-entry";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import type { EmbedOptions } from "svelte-vega";
import { loader as createLoader, type Loader } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import type { Config } from "vega-lite";
import {
  DEFAULT_OPTIONS as DEFAULT_TOOLTIP_OPTIONS,
  Handler as TooltipHandlerFactory,
  type Options as TooltipOptions,
} from "vega-tooltip";
import type { TooltipHandler } from "vega-typings";
import { applyDataLabels } from "./data-labels";
import type { ExpressionFunction } from "./types";
import { sanitizeTitleForVegaTooltip } from "./util";
import { getRillTheme } from "./vega-config";

export interface CreateBaseEmbedOptionsParams {
  /**
   * Runtime client for the Vega loader (instance assets, auth header).
   * Without one the view cannot load external resources, which standalone
   * renderers such as the MCP chart widget never need.
   */
  client?: RuntimeClient | null;
  config?: Config;
  renderer?: "canvas" | "svg";
  themeMode?: "light" | "dark";
  expressionFunctions?: ExpressionFunction;
  useExpressionInterpreter?: boolean;
  colorMapping: ColorMapping;
  hasComparison?: boolean;
  /**
   * The dashboard theme boundary class, when the chart renders inside one (see getThemeBoundaryClass).
   * vega-tooltip appends its tooltip to document.body, so the tooltip needs the class to keep the theme.
   */
  themeBoundaryClass?: string;
}

/**
 * Builds the size-independent half of the vega-embed options.
 *
 * Callers spread `width` and `height` on top of the result, and must not rebuild the spread
 * on every resize: svelte-vega re-embeds the whole view (losing brush state, and on every
 * frame of a divider drag) whenever the options object it was handed is not the one it saw
 * last. Its cheaper `view.width()` path is unreachable in practice, because it keeps the
 * previous options in a Svelte `$state` proxy and so its `===` comparison of nested values
 * such as `config` never passes. Resize the live view directly instead, as
 * `VegaLiteRenderer` does.
 */
export function createBaseEmbedOptions({
  client,
  config,
  renderer = "canvas",
  themeMode = "light",
  expressionFunctions = {},
  useExpressionInterpreter = true,
  colorMapping,
  hasComparison,
  themeBoundaryClass,
}: CreateBaseEmbedOptionsParams): EmbedOptions {
  // vega-embed only infers the tooltip's base URL from loader options, not from a loader instance.
  const tooltipOptions: TooltipOptions = {
    theme: themeMode,
    baseURL: client
      ? `${client.host}/v1/instances/${client.instanceId}/assets/`
      : undefined,
    ...(hasComparison || colorMapping?.length
      ? { formatTooltip: getTooltipFormatter(colorMapping) }
      : {}),
  };

  return {
    config: config || getRillTheme(themeMode === "dark"),
    renderer,
    tooltip: themeBoundaryClass
      ? createThemedTooltipHandler(tooltipOptions, themeBoundaryClass)
      : tooltipOptions,
    actions: false,
    // Adds the data labels a built-in chart asks for to the compiled Vega spec.
    // A module-level function: a new one per call would make svelte-vega re-embed.
    patch: applyDataLabels,
    logLevel: 0, // only show errors
    ...(useExpressionInterpreter && {
      // Add interpreter so that vega expressions are CSP compliant
      ast: true,
      expr: expressionInterpreter,
    }),
    expressionFunctions,
    ...(client && { loader: createRuntimeLoader(client) }),
  };
}

/**
 * Wraps vega-tooltip's handler so its tooltip element carries the theme boundary class while it is shown.
 * Every chart shares that one element, so the class is removed again on hide,
 * the same way vega-tooltip toggles its own theme class.
 */
function createThemedTooltipHandler(
  options: TooltipOptions,
  themeBoundaryClass: string,
): TooltipHandler {
  const { call } = new TooltipHandlerFactory(options);
  return (handler, event, item, value) => {
    call(handler, event, item, value);
    document
      .getElementById(options.id ?? DEFAULT_TOOLTIP_OPTIONS.id)
      ?.classList.toggle(themeBoundaryClass, value != null && value !== "");
  };
}

/**
 * Vega loader for the resources a chart spec references, such as data URLs.
 * Relative URLs resolve to the instance's assets,
 * and the runtime JWT is sent only to the runtime host it was issued for:
 * specs are authored content and may point at any host.
 */
function createRuntimeLoader(client: RuntimeClient): Loader {
  const baseLoader = createLoader({
    baseURL: `${client.host}/v1/instances/${client.instanceId}/assets/`,
    // Always fetch; outside a browser (tests, SSR) Vega would otherwise read relative URLs from disk.
    mode: "http",
  });
  return {
    ...baseLoader,
    http: (url, options) => {
      const jwt = client.getJwt();
      if (!jwt || !isSameOrigin(url, client.host)) {
        return baseLoader.http(url, options);
      }
      const headers = new Headers(options?.headers);
      headers.set("Authorization", `Bearer ${jwt}`);
      return baseLoader.http(url, { ...options, headers });
    },
  };
}

// An empty host means the runtime is served from the page's own origin (Rill Developer).
function isSameOrigin(url: string, host: string): boolean {
  try {
    const page = globalThis.location?.href;
    return new URL(url, page).origin === new URL(host || page, page).origin;
  } catch {
    return false;
  }
}

// Chart colors come from authored specs (canvas YAML, AI-generated charts)
// and are written into the tooltip's HTML, which vega-tooltip assigns to `innerHTML`.
// Only accept characters a CSS color can contain (hex, names, and functions such as
// `rgb()`, `oklch()` or `color-mix()`), so a color cannot close the attribute or add CSS declarations,
// and reject `url()`, which would load a resource from any host.
const CSS_COLOR = /^(?![^]*url\()[#\w\s(),.%/+-]+$/i;

export function getTooltipFormatter(colorMapping: ColorMapping) {
  const colorMap = new Map<string, string>();
  for (const mapping of colorMapping ?? []) {
    colorMap.set(mapping.value, mapping.color);
    const tooltipTitle = sanitizeTitleForVegaTooltip(mapping.value);
    if (!colorMap.has(tooltipTitle)) {
      colorMap.set(tooltipTitle, mapping.color);
    }
  }

  return (
    items: Record<string, unknown>,
    sanitize: (value: unknown) => string,
  ) => {
    const groupedItems = new Map<
      string,
      { current?: unknown; previous?: unknown }
    >();
    const nonComparisonItems: Array<[string, unknown]> = [];
    let headerValue: string | null = null;
    let hasComparison = false;

    for (const [key, val] of Object.entries(items)) {
      if (val === undefined) continue;

      if (key.endsWith(ComparisonDeltaPreviousSuffix)) {
        const baseKey = key.slice(0, -ComparisonDeltaPreviousSuffix.length);
        const existing = groupedItems.get(baseKey) || {};
        groupedItems.set(baseKey, { ...existing, previous: val });
        hasComparison = true;
      } else {
        const prevKey = key + ComparisonDeltaPreviousSuffix;
        if (prevKey in items) {
          const existing = groupedItems.get(key) || {};
          groupedItems.set(key, { ...existing, current: val });
          hasComparison = true;
        } else {
          // Standalone field: first string becomes header, don't add it to rows
          if (headerValue === null && typeof val === "string") {
            headerValue = sanitize(val);
          } else {
            nonComparisonItems.push([key, val]);
          }
        }
      }
    }

    const rows: string[] = [];

    // Header row (if any)
    if (headerValue) {
      rows.push(
        `<tr><td colspan="10" style="text-align: left; font-weight: 600; padding-bottom: 4px;">${headerValue}</td></tr>`,
      );
    }

    // Helper: key color SVG (if present)
    const keyColorSvg = (color?: string) =>
      color && CSS_COLOR.test(color)
        ? `<svg class="key-color"><circle cx="6" cy="6" r="6" style="fill:${color};"/></svg>`
        : "";

    // Non-comparison rows first
    for (const [key, val] of nonComparisonItems) {
      const color = colorMap.get(key);
      const keyHtml = `<td class="key">${keyColorSvg(color)}<span>${sanitize(key)}</span></td>`;
      const valHtml = `<td class="value">${sanitize(val)}</td>`;
      if (hasComparison) {
        rows.push(
          `<tr>${keyHtml}${valHtml}<td class="value empty-cell"></td></tr>`,
        );
      } else {
        rows.push(`<tr>${keyHtml}${valHtml}</tr>`);
      }
    }

    // Grouped comparison (or single) rows
    for (const [key, values] of groupedItems.entries()) {
      const color = colorMap.get(key);
      const keyHtml = `<td class="key">${keyColorSvg(color)}<span>${sanitize(key)}</span></td>`;

      if (hasComparison) {
        const currentValue =
          values.current !== undefined ? sanitize(values.current) : "";
        const previousValue =
          values.previous !== undefined ? sanitize(values.previous) : "";
        rows.push(
          `<tr>${keyHtml}<td class="value current-value">${currentValue}</td><td class="value previous-value">${previousValue}</td></tr>`,
        );
      } else {
        const valueHtml =
          values.current !== undefined ? sanitize(values.current) : "";
        rows.push(`<tr>${keyHtml}<td class="value">${valueHtml}</td></tr>`);
      }
    }

    return `<table><tbody>${rows.join("")}</tbody></table>`;
  };
}
