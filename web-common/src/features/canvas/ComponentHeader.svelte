<script lang="ts">
  import InfoCircle from "@rilldata/web-common/components/icons/InfoCircle.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import type { BaseCanvasComponent } from "@rilldata/web-common/features/canvas/components/BaseCanvasComponent";
  import { resolveTimeFilters } from "@rilldata/web-common/features/canvas/components/time-filters";
  import type { ComponentFilterProperties } from "@rilldata/web-common/features/canvas/components/types";
  import { reportHeaderHeight } from "@rilldata/web-common/features/canvas/ItemWrapper.svelte";
  import LocalFiltersHeader from "@rilldata/web-common/features/canvas/LocalFiltersHeader.svelte";
  import type { PrecisionChipProps } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import PrecisionChip from "@rilldata/web-common/features/dashboards/exact-measures/PrecisionChip.svelte";
  import {
    controlFieldLabels,
    fillControlPlaceholders,
    filterBarCondition,
    inheritedTime,
  } from "@rilldata/web-common/features/canvas/controls/control-labels";
  import { onDestroy, onMount } from "svelte";

  // The title and description as written; `{control_name}` in them shows that control's value.
  let rawTitle: string | undefined = undefined;
  let rawDescription: string | undefined = undefined;
  export { rawTitle as title, rawDescription as description };
  export let showDescriptionAsTooltip: boolean | undefined = false;
  export let filters: ComponentFilterProperties | undefined = undefined;
  export let faint: boolean = false;
  export let component: BaseCanvasComponent<any>;
  // The chip of a component with one precision control for all its measures
  // (charts), shown right of the title.
  export let precisionChip: PrecisionChipProps | undefined = undefined;

  const WIDTH_THRESHOLD = 480;

  let container: HTMLDivElement;
  let wide = false;
  let resizeObserver: ResizeObserver;

  $: ({
    specStore,
    textControls: controls,
    parent: { _metricsViews },
  } = component);

  // A time control that isn't set reads the time range or grain the widget shows, and a filter
  // control that isn't set reads what the filter bar filters on its dimension.
  $: timeControls = component.localTimeFilterManager.getTimeControlStore();
  $: inherited = inheritedTime($timeControls);
  $: filterBar =
    component.parent.expressionFilterManager.getExprStoreForMetricsView(
      component.metricsViewName,
    );
  $: inheritedFilter = (dimension: string) =>
    filterBarCondition($filterBar.expr, dimension);
  $: fieldLabels = controlFieldLabels($_metricsViews);
  $: fieldLabel = (name: string) => fieldLabels.get(name) ?? name;
  $: title = fillControlPlaceholders(
    rawTitle,
    $controls,
    $specStore,
    fieldLabel,
    inherited,
    inheritedFilter,
  );
  $: description = fillControlPlaceholders(
    rawDescription,
    $controls,
    $specStore,
    fieldLabel,
    inherited,
    inheritedFilter,
  );

  $: hideLocalFilters = Boolean(
    ($specStore as ComponentFilterProperties).hide_local_filters,
  );

  $: ({ hasLocalTimeRange, comparison, grain } = resolveTimeFilters(
    filters?.time_filters,
  ));

  $: atleastOneFilter =
    !hideLocalFilters &&
    (Boolean(filters?.dimension_filters) ||
      hasLocalTimeRange ||
      comparison.mode === "local" ||
      Boolean(grain));

  onMount(() => {
    resizeObserver = new ResizeObserver(([entry]) => {
      wide = entry.contentRect.width >= WIDTH_THRESHOLD;
    });
    if (container) resizeObserver.observe(container);
  });

  onDestroy(() => {
    if (resizeObserver && container) resizeObserver.unobserve(container);
  });
</script>

{#if title || description}
  <div
    bind:this={container}
    use:reportHeaderHeight
    class="component-header-container w-full h-fit flex flex-col bg-surface-card px-4 pt-2 pb-1 items-start {wide
      ? 'wide'
      : ''}"
  >
    {#if title}
      <div class="header-row">
        <div class="title-group">
          {#if showDescriptionAsTooltip && description}
            <Tooltip location="bottom" alignment="start">
              <div class="title-with-icon">
                <h1 class:faint class="title">{title}</h1>
                <InfoCircle className="text-fg-secondary" size="16px" />
              </div>
              <TooltipContent slot="tooltip-content">
                {description}
              </TooltipContent>
            </Tooltip>
          {:else}
            <h1 class:faint class="title">{title}</h1>
          {/if}
          {#if precisionChip}
            <PrecisionChip {...precisionChip} />
          {/if}
        </div>
        {#if atleastOneFilter}
          <LocalFiltersHeader {component} />
        {/if}
      </div>
    {/if}
    {#if description && !showDescriptionAsTooltip}
      <div class="header-row">
        <h2 class="description">{description}</h2>
        {#if !title && atleastOneFilter}
          <LocalFiltersHeader {component} />
        {/if}
      </div>
    {:else if !title && showDescriptionAsTooltip && description}
      <div class="header-row">
        <Tooltip location="bottom" alignment="start" distance={4}>
          <InfoCircle className="text-fg-secondary" size="16px" />
          <TooltipContent slot="tooltip-content">
            {description}
          </TooltipContent>
        </Tooltip>
        {#if atleastOneFilter}
          <LocalFiltersHeader {component} />
        {/if}
      </div>
    {/if}
  </div>
{:else if atleastOneFilter}
  <div class="w-full px-2 py-1" use:reportHeaderHeight>
    <LocalFiltersHeader {component} />
  </div>
{/if}

<style lang="postcss">
  .header-row {
    @apply flex flex-col items-start gap-y-1 gap-x-2 w-full;
  }

  .component-header-container.wide .header-row {
    @apply flex-row items-center;
  }

  .title-group {
    @apply flex items-center gap-x-1.5 flex-shrink-0;
  }

  .title-with-icon {
    @apply flex items-center gap-x-1 flex-shrink-0;
  }

  /* `--text-scale` is the component's text size preset, set on its card. */
  .title {
    font-size: calc(15px * var(--text-scale, 1));
    line-height: calc(26px * var(--text-scale, 1));
    @apply flex-shrink-0;
    @apply font-medium text-fg-primary truncate;
  }

  .title.faint {
    @apply text-fg-secondary;
  }

  .description {
    font-size: calc(13px * var(--text-scale, 1));
    @apply flex-shrink-0;
    @apply text-fg-secondary font-normal leading-none;
  }
</style>
