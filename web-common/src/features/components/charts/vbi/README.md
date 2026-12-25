# Headless VBI Visualization Module (`charts/vbi`)

Opt-in Canvas visualization & interactive Visual Query / PivotTable workbench built on **Headless VBI** (`@visactor/vbi`, `@visactor/vquery`, `@visactor/vseed`, `@visactor/vchart`, `@visactor/vtable`).

This module is strictly isolated from Rill's default Vega-Lite (`Chart.svelte` / `ChartContainer.svelte` / `builder.ts`) and Flint (`FlintChartRenderer.svelte`) rendering pipelines, and is lazily code-split so core Rill bundles incur zero overhead unless opted into.

## Architecture

- [`dsl.ts`](./dsl.ts) — Typed, Zod-validated `VBIChartDSL` adapter (`validateVbiChartDSL`, `isVbiChartDSL`), native Rill `V1StructType` / `TypeCode` schema mapper (`mapRillStructTypeToVbiSchema`), full-row schema inference with safe numeric string coercion (`inferSchemaFromRows`, `parseSafeNumericString`), recursive dimension/measure tree flattening, default DSL generation, and opt-in `extractVbiPayloadFromChartSpec`.
- [`rill-connector.ts`](./rill-connector.ts) — First-class Rill MetricsView `VBIConnector` (`createRillMetricsViewVbiConnector`) reusing Rill's `RuntimeClient`, `queryServiceMetricsViewSchema`, `queryServiceMetricsViewAggregation`, and `queryServiceMetricsViewRows` (for `queryMode: "detail"`) with native `timeRange`, `baseWhere`, `security`, `V1TimeGrain`, `V1Expression`, and `AbortSignal` support.
- [`connector.ts`](./connector.ts) — Isolated `createVBI()` contexts (`createVbiContextFromConnector` for any `VBIConnector`, `createInMemoryVbiContext` backed by `@visactor/vquery`'s `InMemoryQueryAdapter`) plus native DuckDB SQL compilation (`compileVbiQueryToDuckDBSql`, `dialect: "duckdb"`).
- [`filter-tree-model.ts`](./filter-tree-model.ts) — Pure recursive AND/OR filter tree operations, field-type-aware operator catalog, SQL-style parenthesized expression preview, and atomic Yjs syncing for `whereFilter` and `havingFilter`.
- [`VbiFilterTree.svelte`](./VbiFilterTree.svelte) & [`VbiFilterTreeNode.svelte`](./VbiFilterTreeNode.svelte) — Recursive Nested AND/OR Tree Filter editor with visual logic rails, distinct-value multi-select chips, range inputs, and `WHERE` / `HAVING` tabs.
- [`VbiChannelShelves.svelte`](./VbiChannelShelves.svelte) — Chart-specific Visual Channel Mapping shelves (`xAxis`, `yAxis`, `primaryYAxis`, `secondaryYAxis`, `color`, `size`, `angle`, `radius`, `row`, `column`, `hierarchy`, `source`, `target`, `player`), date granularities (`toYear`..`toDay`), statistical aggregations (`sum/avg/count/countDistinct/min/max/median/quantile/stddev`), number formatting presets, sort order, `Aggregate`/`Detail` queryMode, and row limit.
- [`render.ts`](./render.ts) — Pure VSeed-to-VChart/VTable Canvas compiler (`buildVbiRenderSpec`, `mountVbiSurface`) with lazy imports of `@visactor/vchart` & `@visactor/vtable`, idempotent registration of all 36 VSeed types + light/dark themes, and deterministic `release()` teardown.
- [`VbiChartCanvas.svelte`](./VbiChartCanvas.svelte) — Svelte 5 Canvas renderer separating async VQuery resolution from synchronous theme/locale/motion spec updates (zero flicker on Light/Dark toggle), `ResizeObserver`, PNG export, and deterministic `release()` + `Y.Doc.destroy()` cleanup.
- [`VbiChartWorkbench.svelte`](./VbiChartWorkbench.svelte) — Full native Rill-styled Svelte 5 interactive workbench integrating all modules above plus Yjs `UndoManager` Undo/Redo and live DuckDB SQL + `VBIChartDSL` inspection.

## Zod v3 / v4 Isolation

`web-common` depends on `zod@^3.24.0`, while `@visactor/vbi` and `@visactor/vseed` bundle `zod@4.1.8` in their nested `node_modules/`. All DSL validation runs through `@visactor/vbi`'s exported `zVBIChartDSL` without importing `zod` directly here, keeping host Zod v3 types untouched.

## Verification

Run unit tests for the module:

```bash
npm run test -w web-common -- src/features/components/charts/vbi
```
