<!--
  Canvas renderer for Headless VBI (`@visactor/vbi` + `@visactor/vseed` + `@visactor/vchart` / `@visactor/vtable`).
  Separates async VQuery (`VSeed`) resolution from synchronous theme/locale/motion spec updates
  so toggling Light/Dark mode updates the Canvas smoothly with zero VQuery re-execution or flicker.
  Guarantees deterministic `release()`, `UndoManager.destroy()`, and `Y.Doc.destroy()` on teardown.
-->
<script lang="ts">
  import type {
    VBIChartBuilder,
    VBIChartDSLInput,
    VBIConnector,
  } from "@visactor/vbi";
  import type { Locale, VSeed } from "@visactor/vseed";
  import { untrack } from "svelte";
  import {
    createInMemoryVbiContext,
    createVbiContextFromConnector,
    type InMemoryVbiContext,
    type VbiConnectorContext,
  } from "./connector";
  import { validateVbiChartDSL } from "./dsl";
  import { buildVbiRenderSpec, mountVbiSurface } from "./render";
  import type {
    VbiMountedSurface,
    VbiRenderEvent,
    VbiRow,
    VbiSchemaInput,
  } from "./types";

  interface Props {
    /** Live VBIChartBuilder instance (preferred when paired with VbiChartWorkbench). */
    builder?: VBIChartBuilder;
    /** Revision counter incremented by parent whenever builder mutations occur. */
    revision?: number;
    /** Standalone VBIChartDSL payload (Zod-validated before execution). */
    dsl?: VBIChartDSLInput;
    /** Optional live VBIConnector (e.g. `createRillMetricsViewVbiConnector`) for standalone `dsl` mode. */
    connector?: VBIConnector;
    /** In-memory rows queried when rendering from a standalone `dsl`. */
    rows?: readonly VbiRow[];
    /** Optional explicit schema (`VbiColumnSchema[]` or Rill `V1StructType`) for standalone `dsl` mode. */
    schema?: VbiSchemaInput;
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
    connector = undefined,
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
  let resolvedSeed = $state.raw<VSeed | null>(null);
  let isLoading = $state(false);
  let errorMessage = $state<string | null>(null);
  let warningMessages = $state<string[]>([]);
  let isEmpty = $state(false);

  let surface: VbiMountedSurface | null = null;
  let querySeq = 0;
  let paintSeq = 0;
  let lastQueryKey: {
    builder: VBIChartBuilder | undefined;
    dsl: VBIChartDSLInput | undefined;
    connector: VBIConnector | undefined;
    rows: readonly VbiRow[] | undefined;
    schema: VbiSchemaInput | undefined;
    vseed: VSeed | undefined;
    rev: number;
  } | null = null;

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

  // Effect 1: Resolve/cache `VSeed` via VQuery ONLY when data, DSL, or builder state changes.
  $effect(() => {
    const activeBuilder = builder;
    const activeDsl = dsl;
    const activeConnector = connector;
    const activeRows = rows;
    const activeSchema = schema;
    const activeSeed = vseed;
    const activeRev = revision + internalBuilderVersion;

    // Guard against parent prop-spread / shallow proxy updates (e.g. toggling themeMode)
    // that re-notify prop getters without changing any query input.
    if (
      lastQueryKey &&
      lastQueryKey.builder === activeBuilder &&
      lastQueryKey.dsl === activeDsl &&
      lastQueryKey.connector === activeConnector &&
      lastQueryKey.rows === activeRows &&
      lastQueryKey.schema === activeSchema &&
      lastQueryKey.vseed === activeSeed &&
      lastQueryKey.rev === activeRev
    ) {
      return;
    }
    lastQueryKey = {
      builder: activeBuilder,
      dsl: activeDsl,
      connector: activeConnector,
      rows: activeRows,
      schema: activeSchema,
      vseed: activeSeed,
      rev: activeRev,
    };

    const currentQuery = ++querySeq;
    const abortController = new AbortController();
    let ownedContext: InMemoryVbiContext | VbiConnectorContext | null = null;
    let ownedBuilder: VBIChartBuilder | null = null;

    const cleanupOwned = () => {
      if (ownedBuilder) {
        try {
          ownedBuilder.undoManager.destroy();
          ownedBuilder.doc.destroy();
        } catch {
          // Ignore teardown errors on already-destroyed Y.Doc.
        }
        ownedBuilder = null;
      }
      if (ownedContext) {
        void ownedContext.dispose();
        ownedContext = null;
      }
    };

    const resolveQuery = async () => {
      isLoading = true;
      errorMessage = null;
      warningMessages = [];
      isEmpty = false;

      try {
        let nextSeed: VSeed | null = null;

        if (activeSeed) {
          nextSeed = activeSeed;
        } else if (activeBuilder) {
          const builtDsl = activeBuilder.build();
          const validation = validateVbiChartDSL(builtDsl);
          if (!validation.ok) {
            resolvedSeed = null;
            releaseSurface();
            reportError(validation.error);
            return;
          }
          warningMessages = validation.warnings;
          if (activeBuilder.isEmpty()) {
            resolvedSeed = null;
            releaseSurface();
            isEmpty = true;
            return;
          }
          nextSeed = (await activeBuilder.buildVSeed({
            signal: abortController.signal,
          })) as VSeed;
        } else if (activeDsl) {
          const validation = validateVbiChartDSL(activeDsl);
          if (!validation.ok) {
            resolvedSeed = null;
            releaseSurface();
            reportError(validation.error);
            return;
          }
          warningMessages = validation.warnings;
          if (activeConnector) {
            ownedContext = createVbiContextFromConnector({
              connector: activeConnector,
              schema: activeSchema,
            });
          } else {
            const datasetRows = activeRows ?? [];
            if (datasetRows.length === 0) {
              resolvedSeed = null;
              releaseSurface();
              isEmpty = true;
              return;
            }
            ownedContext = createInMemoryVbiContext({
              rows: datasetRows,
              schema: activeSchema,
            });
          }
          ownedBuilder = ownedContext.createBuilder(validation.dsl);
          nextSeed = (await ownedBuilder.buildVSeed({
            signal: abortController.signal,
          })) as VSeed;
        } else {
          resolvedSeed = null;
          releaseSurface();
          isEmpty = true;
          return;
        }

        if (currentQuery !== querySeq || abortController.signal.aborted) {
          return;
        }

        const dataset = Array.isArray(nextSeed.dataset) ? nextSeed.dataset : [];
        if (dataset.length === 0) {
          resolvedSeed = null;
          releaseSurface();
          isEmpty = true;
          return;
        }

        resolvedSeed = nextSeed;
      } catch (error) {
        if (abortController.signal.aborted || currentQuery !== querySeq) {
          return;
        }
        resolvedSeed = null;
        releaseSurface();
        const msg =
          error instanceof Error ? error.message : "Failed to query chart";
        reportError(msg);
      } finally {
        cleanupOwned();
        if (currentQuery === querySeq) {
          isLoading = false;
        }
      }
    };

    void resolveQuery();

    return () => {
      abortController.abort();
      cleanupOwned();
    };
  });

  // Effect 2: Build concrete VChart/VTable spec and mount/update Canvas.
  // Theme, locale, and motion toggles run strictly here with zero VQuery re-execution or flicker.
  $effect(() => {
    const el = canvasContainer;
    const seed = resolvedSeed;
    const activeTheme = themeMode;
    const activeLocale = locale;
    const activeReducedMotion = reducedMotion;

    if (!el || !seed) return;

    const currentPaint = ++paintSeq;
    const abortController = new AbortController();

    const paintSurface = async () => {
      try {
        const built = buildVbiRenderSpec(seed, {
          themeMode: activeTheme,
          locale: activeLocale,
          reducedMotion: activeReducedMotion,
        });

        if (currentPaint !== paintSeq || abortController.signal.aborted) {
          return;
        }

        if (surface && surface.kind === built.kind) {
          await surface.update(built.spec);
          if (currentPaint !== paintSeq || abortController.signal.aborted) {
            return;
          }
        } else {
          releaseSurface();
          const mounted = await mountVbiSurface(el, built);
          if (currentPaint !== paintSeq || abortController.signal.aborted) {
            mounted.release();
            return;
          }
          surface = mounted;
        }

        const rowCount = Array.isArray(seed.dataset) ? seed.dataset.length : 0;
        onRendered?.({
          chartType: String(seed.chartType ?? "unknown"),
          rendererKind: built.kind,
          rowCount,
        });
      } catch (error) {
        if (abortController.signal.aborted || currentPaint !== paintSeq) {
          return;
        }
        releaseSurface();
        const msg =
          error instanceof Error ? error.message : "Failed to render chart";
        reportError(msg);
      }
    };

    void paintSurface();

    return () => {
      abortController.abort();
    };
  });

  // Final guaranteed Canvas release on component destroy.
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
      aria-label="Visualization"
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
          <span>Rendering visualization…</span>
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
            Unable to render chart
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
        No data or fields configured for this visualization.
      </div>
    {/if}
  </div>
</div>
