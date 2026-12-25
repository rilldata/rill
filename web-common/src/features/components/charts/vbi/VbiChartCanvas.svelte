<!--
  Canvas renderer for Headless VBI (`@visactor/vbi` + `@visactor/vseed` + `@visactor/vchart` / `@visactor/vtable`).
  Supports either a live `VBIChartBuilder`, a validated `VBIChartDSLInput` + `rows`, or a pre-built `VSeed`.
  Handles dark/light theme sync, ResizeObserver responsiveness, and deterministic `release()` teardown.
-->
<script lang="ts">
  import type { VBIChartBuilder, VBIChartDSLInput } from "@visactor/vbi";
  import type { Locale, VSeed } from "@visactor/vseed";
  import { untrack } from "svelte";
  import {
    createInMemoryVbiContext,
    type InMemoryVbiContext,
  } from "./connector";
  import { validateVbiChartDSL } from "./dsl";
  import { buildVbiRenderSpec, mountVbiSurface } from "./render";
  import type {
    VbiColumnSchema,
    VbiMountedSurface,
    VbiRenderEvent,
    VbiRow,
  } from "./types";

  interface Props {
    /** Live VBIChartBuilder instance (preferred when paired with VbiChartWorkbench). */
    builder?: VBIChartBuilder;
    /** Revision counter incremented by parent whenever builder mutations occur. */
    revision?: number;
    /** Standalone VBIChartDSL payload (Zod-validated before execution). */
    dsl?: VBIChartDSLInput;
    /** In-memory rows queried when rendering from a standalone `dsl`. */
    rows?: readonly VbiRow[];
    /** Optional explicit schema for standalone `dsl` + `rows` mode. */
    schema?: readonly VbiColumnSchema[];
    /** Pre-compiled VSeed payload (skips VQuery execution). */
    vseed?: VSeed;
    /** Active Rill theme mode synced to VSeed light/dark Canvas themes. */
    themeMode?: "light" | "dark";
    /** VSeed locale (defaults to en-US). */
    locale?: Locale;
    /** Disable chart transitions when reduced motion is preferred. */
    reducedMotion?: boolean;
    /** Optional CSS height (e.g. "360px" or "100%"). */
    height?: string;
    /** Optional extra classes on the outer container. */
    class?: string;
    /** Callback fired when validation or rendering fails. */
    onError?: (message: string) => void;
    /** Callback fired after each successful Canvas mount or update. */
    onRendered?: (event: VbiRenderEvent) => void;
  }

  let {
    builder = undefined,
    revision = 0,
    dsl = undefined,
    rows = undefined,
    schema = undefined,
    vseed = undefined,
    themeMode = "light",
    locale = "en-US",
    reducedMotion = false,
    height = "100%",
    class: className = "",
    onError = undefined,
    onRendered = undefined,
  }: Props = $props();

  let canvasContainer: HTMLDivElement | undefined = $state();
  let isLoading = $state(false);
  let errorMessage = $state<string | null>(null);
  let warningMessages = $state<string[]>([]);
  let isEmpty = $state(false);

  let surface: VbiMountedSurface | null = null;
  let renderSeq = 0;

  /** Exports the currently mounted VChart or VTable Canvas as a PNG data URL. */
  export async function exportPng(): Promise<string | undefined> {
    if (!surface) return undefined;
    return surface.exportPng();
  }

  function releaseSurface(): void {
    if (surface) {
      try {
        surface.release();
      } catch {
        // Ignore teardown errors if the Canvas node was already detached.
      }
      surface = null;
    }
  }

  function reportError(message: string): void {
    errorMessage = message;
    onError?.(message);
  }

  // Subscribe to builder changes directly so standalone <VbiChartCanvas {builder} />
  // stays reactive even when a caller does not pass `revision`.
  let internalBuilderVersion = $state(0);
  $effect(() => {
    const activeBuilder = builder;
    if (!activeBuilder) return;
    const unsubscribe = activeBuilder.subscribe(() => {
      internalBuilderVersion += 1;
    });
    return () => {
      unsubscribe();
    };
  });

  // ResizeObserver keeps Canvas crisp across panel drags, window resizes, and grid reflows.
  $effect(() => {
    const el = canvasContainer;
    if (!el || typeof ResizeObserver === "undefined") return;

    let frameId: number | null = null;
    const observer = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (!entry) return;
      const { width, height: h } = entry.contentRect;
      if (width <= 0 || h <= 0) return;

      if (frameId !== null) {
        cancelAnimationFrame(frameId);
      }
      frameId = requestAnimationFrame(() => {
        frameId = null;
        surface?.resize(Math.floor(width), Math.floor(h));
      });
    });

    observer.observe(el);
    return () => {
      if (frameId !== null) {
        cancelAnimationFrame(frameId);
      }
      observer.disconnect();
    };
  });

  // Main render lifecycle effect: resolves VSeed -> builds VChart/VTable spec -> mounts/updates Canvas.
  $effect(() => {
    const el = canvasContainer;
    const activeBuilder = builder;
    const activeDsl = dsl;
    const activeRows = rows;
    const activeSchema = schema;
    const activeSeed = vseed;
    const activeTheme = themeMode;
    const activeLocale = locale;
    const activeReducedMotion = reducedMotion;
    // Track reactive triggers cleanly.
    const _rev = revision + internalBuilderVersion;
    void _rev;

    if (!el) return;

    const currentRun = ++renderSeq;
    const abortController = new AbortController();
    let ownedContext: InMemoryVbiContext | null = null;

    const runRender = async () => {
      isLoading = true;
      errorMessage = null;
      warningMessages = [];
      isEmpty = false;

      try {
        let resolvedSeed: VSeed | null = null;

        if (activeSeed) {
          resolvedSeed = activeSeed;
        } else if (activeBuilder) {
          const builtDsl = activeBuilder.build();
          const validation = validateVbiChartDSL(builtDsl);
          if (!validation.ok) {
            releaseSurface();
            reportError(validation.error);
            return;
          }
          warningMessages = validation.warnings;
          if (activeBuilder.isEmpty()) {
            releaseSurface();
            isEmpty = true;
            return;
          }
          resolvedSeed = (await activeBuilder.buildVSeed({
            signal: abortController.signal,
          })) as VSeed;
        } else if (activeDsl) {
          const validation = validateVbiChartDSL(activeDsl);
          if (!validation.ok) {
            releaseSurface();
            reportError(validation.error);
            return;
          }
          warningMessages = validation.warnings;
          const datasetRows = activeRows ?? [];
          if (datasetRows.length === 0) {
            releaseSurface();
            isEmpty = true;
            return;
          }
          ownedContext = createInMemoryVbiContext({
            rows: datasetRows,
            schema: activeSchema,
          });
          const tempBuilder = ownedContext.createBuilder(validation.dsl);
          resolvedSeed = (await tempBuilder.buildVSeed({
            signal: abortController.signal,
          })) as VSeed;
        } else {
          releaseSurface();
          isEmpty = true;
          return;
        }

        if (currentRun !== renderSeq || abortController.signal.aborted) {
          return;
        }

        const dataset = Array.isArray(resolvedSeed.dataset)
          ? resolvedSeed.dataset
          : [];
        if (dataset.length === 0) {
          releaseSurface();
          isEmpty = true;
          return;
        }

        const built = buildVbiRenderSpec(resolvedSeed, {
          themeMode: activeTheme,
          locale: activeLocale,
          reducedMotion: activeReducedMotion,
        });

        if (currentRun !== renderSeq || abortController.signal.aborted) {
          return;
        }

        // Reuse surface only when the renderer kind matches; otherwise cleanly release & remount.
        if (surface && surface.kind === built.kind) {
          await surface.update(built.spec);
        } else {
          releaseSurface();
          const mounted = await mountVbiSurface(el, built);
          if (currentRun !== renderSeq || abortController.signal.aborted) {
            mounted.release();
            return;
          }
          surface = mounted;
        }

        onRendered?.({
          chartType: String(resolvedSeed.chartType ?? "unknown"),
          rendererKind: built.kind,
          rowCount: dataset.length,
        });
      } catch (error) {
        if (abortController.signal.aborted || currentRun !== renderSeq) {
          return;
        }
        releaseSurface();
        const msg =
          error instanceof Error ? error.message : "Failed to render VBI chart";
        reportError(msg);
      } finally {
        if (ownedContext) {
          void ownedContext.dispose();
          ownedContext = null;
        }
        if (currentRun === renderSeq) {
          isLoading = false;
        }
      }
    };

    void runRender();

    return () => {
      abortController.abort();
      if (ownedContext) {
        void ownedContext.dispose();
        ownedContext = null;
      }
    };
  });

  // Final guaranteed release on component destroy.
  $effect(() => {
    return () => {
      untrack(() => releaseSurface());
    };
  });
</script>

<div
  class="vbi-chart-canvas relative flex flex-col w-full min-h-[240px] overflow-hidden rounded-md bg-surface-subtle {className}"
  style:height
  data-testid="vbi-chart-canvas"
  data-theme-mode={themeMode}
>
  {#if warningMessages.length > 0 && !errorMessage}
    <div
      class="px-2.5 py-1 text-[11px] bg-yellow-50 dark:bg-yellow-950/40 text-yellow-800 dark:text-yellow-200 border-b border-yellow-200 dark:border-yellow-800/60"
      data-testid="vbi-canvas-warnings"
    >
      {warningMessages.join(" · ")}
    </div>
  {/if}

  <div class="relative flex-1 min-h-0 w-full">
    <div
      bind:this={canvasContainer}
      class="size-full"
      class:opacity-0={!!errorMessage || isEmpty}
      aria-label="VBI visualization canvas"
    ></div>

    {#if isLoading && !errorMessage}
      <div
        class="pointer-events-none absolute inset-0 flex items-center justify-center bg-surface-subtle/60"
        data-testid="vbi-canvas-loading"
      >
        <div
          class="flex items-center gap-2 rounded-md border border-border bg-surface-card px-3 py-1.5 text-xs text-fg-secondary shadow-sm"
        >
          <span
            class="inline-block size-3 animate-spin rounded-full border-2 border-accent-primary border-t-transparent"
          ></span>
          <span>Rendering VBI canvas…</span>
        </div>
      </div>
    {/if}

    {#if errorMessage}
      <div
        class="absolute inset-0 flex items-center justify-center p-4"
        role="alert"
        data-testid="vbi-canvas-error"
      >
        <div
          class="max-w-md rounded-md border border-destructive/30 bg-surface-card p-3.5 text-xs shadow-sm"
        >
          <div class="font-semibold text-destructive mb-1">
            Unable to render VBI chart
          </div>
          <p class="text-fg-secondary break-words leading-relaxed">
            {errorMessage}
          </p>
        </div>
      </div>
    {:else if isEmpty && !isLoading}
      <div
        class="absolute inset-0 flex items-center justify-center p-4 text-xs text-fg-muted"
        data-testid="vbi-canvas-empty"
      >
        No data or fields configured for this VBI visualization.
      </div>
    {/if}
  </div>
</div>
