<script lang="ts">
  import CancelCircle from "@rilldata/web-common/components/icons/CancelCircle.svelte";
  import type { ColorMapping } from "@rilldata/web-common/features/components/charts/types";
  import { getThemeBoundaryClass } from "@rilldata/web-common/features/themes/theme-boundary";
  import { tryUseRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { onDestroy } from "svelte";
  import {
    type EmbedOptions,
    type SignalListeners,
    VegaLite,
    type View,
    type VisualizationSpec,
  } from "svelte-vega";
  import type { Config } from "vega-lite";
  import {
    fitLegends,
    setContainerSize,
    setLegendLabels,
  } from "./legend-layout";
  import type { ExpressionFunction, VLTooltipFormatter } from "./types";
  import { escapeVegaLiteTitles } from "./util";
  import { createBaseEmbedOptions } from "./vega-embed-options";
  import { VegaLiteTooltipHandler } from "./vega-tooltip";
  import { pickViewDatasets } from "./view-datasets";
  import { refitOnPlotResize } from "./view-refit";
  import "./vega.css";

  // Null outside a RuntimeProvider (e.g. the MCP chart widget); the view then has no loader.
  const runtimeClient = tryUseRuntimeClient();

  export let data: Record<string, unknown> = {};
  export let spec: VisualizationSpec;
  export let signalListeners: SignalListeners = {};
  export let expressionFunctions: ExpressionFunction = {};
  export let error: string | null = null;
  export let canvasDashboard = false;
  // Lets content wider than the container scroll sideways instead of being clipped,
  // e.g. a faceted chart whose cells keep their natural size.
  export let scrollX = false;
  export let renderer: "canvas" | "svg" = "canvas";
  export let themeMode: "light" | "dark" = "light";
  export let config: Config | undefined = undefined;
  export let hasComparison: boolean = false;
  export let tooltipFormatter: VLTooltipFormatter | undefined = undefined;
  export let colorMapping: ColorMapping = [];
  /** The live Vega view, set once embedded; callers bind it to drive brushes and hovers. */
  export let viewVL: View | undefined = undefined;

  let contentRect = new DOMRect(0, 0, 0, 0);
  let tooltipHandler: VegaLiteTooltipHandler | null = null;
  const themeBoundaryClass = getThemeBoundaryClass();
  // The container is measured asynchronously after mount. The view is only embedded once a
  // real size is known, so the first render is already at the right dimensions.
  let measured = false;

  // Every chart renders through here: generated, compiled from a custom visualization or authored.
  $: renderedSpec = escapeVegaLiteTitles(spec);

  $: width = contentRect.width;
  // Clamped: a container can report its width before its height, and a negative height
  // gives Vega an inverted y range until the next resize.
  $: height = Math.max(0, contentRect.height - 10);
  $: if (width > 0) measured = true;

  // svelte-vega applies `data` to the view with `view.change`, which throws for a dataset the
  // compiled spec does not define (see `pickViewDatasets`), so it is only handed the datasets
  // the live view knows. There is no view to check against until svelte-vega has embedded one,
  // so nothing is passed until then; the view's arrival re-runs this, as does a re-embed, which
  // clears `viewVL` before binding the new view. The recomputation is keyed on identity because
  // svelte-vega re-binds `view` on every data update it runs, which a legacy `$:` counts as a
  // change: recomputing on each run would hand it a fresh `data` object and loop.
  let viewData: Record<string, unknown> = {};
  let viewDataView: View | undefined;
  let viewDataInput: Record<string, unknown> | undefined;
  $: if (viewVL !== viewDataView || data !== viewDataInput) {
    viewDataView = viewVL;
    viewDataInput = data;
    viewData = viewVL ? pickViewDatasets(viewVL, data) : {};
  }

  $: if (viewVL && tooltipFormatter) {
    // Clean up previous handler if it exists
    if (tooltipHandler) {
      tooltipHandler.destroy();
    }

    tooltipHandler = new VegaLiteTooltipHandler(
      tooltipFormatter,
      themeBoundaryClass,
    );
    viewVL.tooltip(tooltipHandler.handleTooltip);
    void viewVL.runAsync();
  }

  // Memoize colorMapping/hasComparison so they don't cause options to change
  // (which triggers svelte-vega to recreate the entire view, losing brush state).
  let stableColorMapping: ColorMapping = [];
  let stableHasComparison = false;
  $: if (JSON.stringify(colorMapping) !== JSON.stringify(stableColorMapping)) {
    stableColorMapping = colorMapping;
  }
  $: if (hasComparison !== stableHasComparison) {
    stableHasComparison = hasComparison;
  }

  // Deliberately excludes width/height so a resize leaves this object's identity untouched
  // and svelte-vega does not re-embed the view; the size is applied in `applySize` instead.
  $: baseOptions = createBaseEmbedOptions({
    client: runtimeClient,
    config,
    renderer,
    themeMode,
    expressionFunctions,
    colorMapping: stableColorMapping,
    hasComparison: stableHasComparison,
    themeBoundaryClass,
  });

  // svelte-vega tears down and re-embeds the view (a full Vega-Lite compile, parse and
  // render) whenever `options` changes: it keeps the previous options in a Svelte `$state`
  // proxy, so its `===` comparison of nested objects such as `config` and `tooltip` never
  // passes and its cheap `view.width()` path is unreachable. Sizing the view through `options`
  // therefore re-embedded every chart on every frame of a divider drag, which stalled the page
  // and flashed blank canvases. Instead, `options` only picks up the size when it is (re)built
  // and later size changes are applied to the live view in `applySize` below.
  // `withEmbedSize` reads `width` and `height` inside a function on purpose: a `$:` statement
  // only tracks the variables it references directly.
  $: options = withEmbedSize(baseOptions, measured);

  function withEmbedSize(base: EmbedOptions, hasSize: boolean): EmbedOptions {
    if (!hasSize) return base;
    return { ...base, width, height };
  }

  // Every legend is laid out to fit the chart, by the theme's legend settings and its labels.
  $: fittedSpec = fitLegends(renderedSpec, baseOptions.config as Config);

  // The labels are read from the data and handed to the live view, which lays its legends out
  // again by them; a spec that held them was rebuilt, and the chart drawn anew, by each refresh
  // that brought other labels. Keyed on identity, as `viewData` is.
  let labelledView: View | undefined;
  let labelledSpec: VisualizationSpec | undefined;
  let labelledData: Record<string, unknown> | undefined;
  $: if (
    viewVL !== labelledView ||
    fittedSpec !== labelledSpec ||
    data !== labelledData
  ) {
    labelledView = viewVL;
    labelledSpec = fittedSpec;
    labelledData = data;
    if (viewVL && setLegendLabels(viewVL, fittedSpec, data)) {
      void viewVL.runAsync();
    }
  }

  // Each view, from its first embed and from every re-embed, is fitted again whenever a fit
  // leaves its plot at a new size (see `refitOnPlotResize`).
  let refittedView: View | undefined;
  $: if (viewVL !== refittedView) {
    refittedView = viewVL;
    if (viewVL) refitOnPlotResize(viewVL);
  }

  $: if (viewVL && measured) applySize(viewVL, width, height);

  function applySize(view: View, w: number, h: number) {
    // svelte-vega still re-embeds from `options` whenever the spec changes, so its size fields
    // have to stay current or the chart re-embeds at the size it had when `options` was last
    // rebuilt. The mutation goes through a local alias on purpose: assigning to `options.width`
    // directly would invalidate `options` and trigger the very re-embed this avoids.
    const embedOptions = options;
    embedOptions.width = w;
    embedOptions.height = h;

    // Resize the existing view in place. vega-embed applies `options.width`/`height` the same
    // way, so this matches the initial embed. Setting an unchanged size is a no-op for Vega.
    // The legends are sized against the container too, which Vega's signals only hold the
    // plot's share of once the chart is fitted.
    setContainerSize(view, w, h);
    view.width(w);
    view.height(h);
    void view.runAsync();
  }

  // Create a more efficient key for component remounting
  $: configKey = config ? Object.keys(config).sort().join(",") : "default";
  $: colorMappingKey =
    stableColorMapping?.map((m) => `${m.value}:${m.color}`)?.join("|") ?? "";
  $: componentKey = `${themeMode}-${configKey}-${colorMappingKey}`;

  const onError = (e: Error) => {
    error = e.message;
  };

  const handleMouseLeave = () => {
    if (tooltipHandler) {
      tooltipHandler.removeTooltip();
    }
  };

  onDestroy(() => {
    if (tooltipHandler) {
      tooltipHandler.destroy();
      tooltipHandler = null;
    }
  });
</script>

<div
  bind:contentRect
  role="presentation"
  class:px-2={canvasDashboard}
  class:overflow-x-auto={scrollX}
  class:overflow-x-hidden={!scrollX}
  class="rill-vega-container overflow-y-auto size-full flex flex-col [align-items:safe_center]"
  onmouseleave={handleMouseLeave}
>
  {#if error}
    <div
      class="size-full text-[3.2em] flex flex-col items-center justify-center gap-y-2"
    >
      <CancelCircle />
      {error}
    </div>
  {:else}
    {#key componentKey}
      {#if measured}
        <VegaLite
          data={viewData}
          spec={fittedSpec}
          {signalListeners}
          {options}
          bind:view={viewVL}
          {onError}
        />
      {/if}
    {/key}
  {/if}
</div>
