# Headless VBI Visualization Module (`charts/vbi`)

Opt-in Canvas visualization & interactive Pivot/Chart workbench built on **Headless VBI** (`@visactor/vbi`, `@visactor/vquery`, `@visactor/vseed`, `@visactor/vchart`, `@visactor/vtable`).

This module is strictly isolated from Rill's default Vega-Lite (`Chart.svelte` / `ChartContainer.svelte` / `builder.ts`) and Flint (`FlintChartRenderer.svelte`) rendering pipelines.

## Architecture

- [`dsl.ts`](./dsl.ts) — Typed, Zod-validated `VBIChartDSL` adapter (`validateVbiChartDSL`, `isVbiChartDSL`), schema inference from query result rows (`inferSchemaFromRows`), default DSL generation (`createDefaultVbiDSLFromRows`), and opt-in `extractVbiPayloadFromChartSpec` guard.
- [`connector.ts`](./connector.ts) — Isolated `createVBI()` context backed by `@visactor/vquery`'s `VQuery` (`InMemoryQueryAdapter`) plus native DuckDB SQL compilation (`compileVbiQueryToDuckDBSql`) using `@visactor/vquery`'s `duckdb` dialect.
- [`render.ts`](./render.ts) — Pure VSeed-to-VChart/VTable Canvas compiler (`buildVbiRenderSpec`, `mountVbiSurface`) with idempotent registration of all 36 VSeed chart/table types, light/dark themes, and deterministic `release()` teardown.
- [`chart-catalog.ts`](./chart-catalog.ts) — Categorized chart catalog and channel-compatibility checker powered by VBI's `transitionDimensionEncodings`, `transitionMeasureEncodings`, and `getMissingRequiredChannels`.
- [`VbiChartCanvas.svelte`](./VbiChartCanvas.svelte) — Svelte 5 Canvas renderer with light/dark theme sync, `ResizeObserver`, PNG export, and error/empty boundaries.
- [`VbiChartWorkbench.svelte`](./VbiChartWorkbench.svelte) — Native Rill-styled Svelte 5 interactive explorer with instant Chart / `PivotTable` / `Table` switching, 36-type Canvas picker, Yjs `UndoManager` Undo/Redo, field/aggregation/filter controls, and a live DuckDB SQL + `VBIChartDSL` inspector.

## Zod v3 / v4 Isolation

`web-common` depends on `zod@^3.24.0`, while `@visactor/vbi` and `@visactor/vseed` bundle `zod@4.1.8` in their nested `node_modules/`. All DSL validation runs through `@visactor/vbi`'s exported `zVBIChartDSL` without importing `zod` directly here, keeping host Zod v3 types untouched.

## Verification & Local Preview

Run unit tests for the module:

```bash
npm run test -w web-common -- src/features/components/charts/vbi
```

Launch the standalone Vite preview harness (no Go backend required):

```bash
npm run preview:vbi -w web-common
```
