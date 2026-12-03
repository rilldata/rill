<script lang="ts">
  import { applyControlFilters } from "@rilldata/web-common/features/canvas/controls/apply-filters";
  import ComponentError from "@rilldata/web-common/features/components/ComponentError.svelte";
  import { splitPivotChips } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
  import PivotColumnTruncationNotice from "@rilldata/web-common/features/dashboards/pivot/PivotColumnTruncationNotice.svelte";
  import PivotEmpty from "@rilldata/web-common/features/dashboards/pivot/PivotEmpty.svelte";
  import PivotError from "@rilldata/web-common/features/dashboards/pivot/PivotError.svelte";
  import PivotTable from "@rilldata/web-common/features/dashboards/pivot/PivotTable.svelte";
  import { getPivotSorting } from "@rilldata/web-common/features/dashboards/pivot/pivot-sort";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store";
  import type {
    PivotDataStore,
    PivotDataStoreConfig,
    PivotState,
  } from "@rilldata/web-common/features/dashboards/pivot/types";
  import type { PivotCanvasComponent } from "./index";
  import {
    resolveColumnStyles,
    sortingToSpec,
    WRAP_LINES_DEFAULT,
    wrapLinesFromSpec,
  } from "./field-config";
  import {
    createPivotClickToFilter,
    type PivotClickToFilterResult,
  } from "./pivot-click-to-filter";

  import type { PrecisionChipProps } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import {
    canvasExactMeasureContext,
    canvasPrecisionChip,
  } from "../exact-measures";
  import { onDestroy } from "svelte";
  import { derived, get, type Readable, type Writable } from "svelte/store";

  export let schema: {
    isValid: boolean;
    error?: string;
  };
  export let pivotDataStore: PivotDataStore | undefined;
  export let pivotConfig: Readable<PivotDataStoreConfig> | undefined;
  export let pivotState: Writable<PivotState>;
  export let widthScopeKey: string;
  export let hasHeader = false;
  export let component: PivotCanvasComponent;
  export let editable = false;

  // The space left for the table. A short row leaves little of it,
  // so the loading, empty and error states adapt to its height.
  let contentRect: DOMRectReadOnly | undefined;

  // Column drags and initial field sorts are written back to YAML only in
  // the editor. Without a file artifact `updateYAML` is a no-op but the spec
  // store would still drift from the file, so both conditions are required.
  $: persistToYaml = editable && !!component.parent.fileArtifact;

  $: measureNameSet = new Set(
    ($pivotConfig?.allMeasures ?? []).map((measure) => measure.name as string),
  );
  $: isMeasure = (name: string) => measureNameSet.has(name);
  // The spec store value is undefined on the first reactive pass.
  $: columnStyles = $spec ? resolveColumnStyles($spec, isMeasure) : {};
  $: wrapLines = $spec ? wrapLinesFromSpec($spec) : WRAP_LINES_DEFAULT;

  $: pivotColumns = splitPivotChips($pivotState.columns);

  $: columnTruncation = $pivotDataStore?.columnTruncation;

  $: hasColumnAndNoMeasure =
    pivotColumns.dimension.length > 0 &&
    pivotColumns.measure.length === 0 &&
    splitPivotChips($pivotState.rows).measure.length === 0;

  // FilterManager and metrics view for filter application
  $: canvasEntity = component.parent;
  $: filterManager = canvasEntity.expressionFilterManager;

  $: spec = component.viewSpecStore;
  $: textScale = component.textScale;
  $: metricsViewName = $spec?.metrics_view;
  $: selfFilteredDimensions = component.selfFilteredDimensions;

  // The filter bar's filter, with the filter controls in effect for this widget applied, so
  // a selection made through a control shows like one made through the filter bar.
  $: whereFilterStore = derived(
    [
      filterManager.exprByMetricsViewStore,
      component.controls,
      canvasEntity._metricsViews,
    ],
    ([filterMap, controls, metricsViews]) => {
      if (!metricsViewName) return undefined;
      const dimensions =
        metricsViews[metricsViewName]?.state?.validSpec?.dimensions;
      // Until the metrics view loads, every control applies, with its values as written.
      return applyControlFilters(
        filterMap[metricsViewName],
        controls,
        (name) =>
          dimensions ? dimensions.find((d) => d.name === name) : { name },
      );
    },
  );

  // Create click-to-filter orchestration; recreated when inputs become available
  let clickToFilter: PivotClickToFilterResult | undefined;

  $: {
    clickToFilter?.destroy();
    clickToFilter = undefined;

    if (pivotDataStore && pivotConfig && metricsViewName) {
      const componentId = component.id;
      clickToFilter = createPivotClickToFilter({
        pivotConfig,
        pivotDataStore,
        filterManager: component,
        componentId,
        activeComponent: canvasEntity.activeComponent,
        selfFilteredDimensions,
        whereFilterStore,
        onBecomeActive: () => canvasEntity.setActiveComponent(componentId),
        onBecomeInactive: () => {
          if (get(canvasEntity.activeComponent) === componentId) {
            canvasEntity.clearActiveComponent();
          }
        },
      });
    }
  }

  onDestroy(() => clickToFilter?.destroy());

  // `click_to_filter: false` only detaches the handlers and the selection
  // highlight. Recreating the orchestration above when the spec toggles throws
  // inside the Svelte runtime, so it stays in place.
  $: clickToFilterEnabled = $spec?.click_to_filter !== false;
  $: activeClickToFilter = clickToFilterEnabled ? clickToFilter : undefined;
  // Turned off after a click: the table would otherwise keep ignoring the
  // filters it applied.
  $: if (!clickToFilterEnabled) component.releaseClickToFilter();

  // Unwrap stores from the factory result for template use
  $: clickSelectionStore = activeClickToFilter?.clickSelection;
  $: clickSelection = clickSelectionStore ? $clickSelectionStore : undefined;

  $: rowSelectionStateStore = activeClickToFilter?.rowSelectionState;
  $: rowSelectionState = rowSelectionStateStore
    ? $rowSelectionStateStore
    : undefined;

  // Keep semantic defaults out of the mutable pivot state. The table only
  // needs a current accessor to render its sort indicator and handle clicks.
  $: displayPivotState =
    pivotDataStore && pivotConfig
      ? derived(
          [pivotState, pivotDataStore, pivotConfig],
          ([state, data, config]) => ({
            ...state,
            sorting: getPivotSorting(config, data.columnDimensionAxes),
          }),
        )
      : pivotState;
  // Precision chips from the exact selection of this component. Declared
  // after the stores they read (`spec`, `pivotConfig`, `pivotDataStore`): a
  // `$:` block must not read a store above its declaration.
  $: exactContextStore = canvasExactMeasureContext(
    canvasEntity,
    component.id,
    $spec?.metrics_view ?? "",
  );
  $: precisionFor = (measureName: string): PrecisionChipProps | undefined =>
    canvasPrecisionChip(
      measureName,
      $pivotConfig?.allMeasures.find((m) => m.name === measureName)
        ?.displayName || measureName,
      $exactContextStore,
      !!$pivotDataStore?.isFetching,
      undefined,
      () => canvasEntity.toggleExactMeasure(component.id, measureName),
    );
</script>

<div
  bind:contentRect
  class="size-full overflow-hidden flex flex-col gap-y-1"
  style:max-height="inherit"
  class:p-4={hasHeader}
  class:pt-1={hasHeader}
>
  {#if !schema.isValid}
    <ComponentError error={schema.error} />
  {:else if pivotDataStore && $pivotDataStore && pivotConfig && $pivotConfig}
    {#if $pivotDataStore?.error?.length}
      <PivotError
        errors={$pivotDataStore.error}
        availableHeight={contentRect?.height}
      />
    {:else if !$pivotDataStore?.data || $pivotDataStore?.data?.length === 0}
      <PivotEmpty
        assembled={$pivotDataStore.assembled}
        isFetching={$pivotDataStore.isFetching}
        {hasColumnAndNoMeasure}
        isEmbedded={EmbedStore.isEmbedded()}
        availableHeight={contentRect?.height}
      />
    {:else}
      {#if columnTruncation}
        <PivotColumnTruncationNotice {columnTruncation} />
      {/if}
      <PivotTable
        {widthScopeKey}
        border={hasHeader}
        rounded={hasHeader}
        {pivotDataStore}
        config={pivotConfig}
        pivotState={displayPivotState}
        {precisionFor}
        {rowSelectionState}
        {clickSelection}
        fillWidth
        enableClickToFilter={clickToFilterEnabled}
        {columnStyles}
        textScale={$textScale}
        fitToWidth={$spec?.fit_to_width === true}
        wrapText={$spec?.wrap === true}
        wrapHeaders={$spec?.wrap_headers === true}
        {wrapLines}
        onColumnResizeEnd={persistToYaml
          ? (columnId, width) => component.setColumnWidth(columnId, width)
          : undefined}
        setPivotExpanded={(expanded) => {
          pivotState.update((state) => ({
            ...state,
            expanded,
          }));
        }}
        setPivotSort={(sorting) => {
          pivotState.update((state) => ({
            ...state,
            sorting,
            rowPage: 1,
            expanded: {},
          }));
          if (persistToYaml && $spec && !$pivotConfig?.defaultSort) {
            const next = sortingToSpec(sorting, $spec);
            if (next) void component.updateProperties(next);
          }
        }}
        setPivotRowPage={(page) => {
          pivotState.update((state) => ({
            ...state,
            rowPage: page,
          }));
        }}
        setPivotOutermostRowLimit={(limit) => {
          pivotState.update((state) => ({
            ...state,
            outermostRowLimit: limit,
            activeCell: null,
          }));
        }}
        setPivotRowLimitForExpanded={(expandIndex, limit) => {
          pivotState.update((state) => ({
            ...state,
            nestedRowLimits: {
              ...state.nestedRowLimits,
              [expandIndex]: limit,
            },
            activeCell: null,
          }));
        }}
        onCellClickToFilter={activeClickToFilter?.handleCellClickToFilter}
        onColumnHeaderClick={activeClickToFilter?.handleColumnHeaderClick}
      />
    {/if}
  {/if}
</div>
