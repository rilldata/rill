<script lang="ts">
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import { derived } from "svelte/store";
  import {
    controlFieldLabels,
    controlLabel,
    controlText,
    inheritedTime,
  } from "./control-labels";
  import {
    ControlKind,
    controlMetricsViews,
    type AppliedControl,
  } from "./controls";
  import ControlInput from "./ControlInput.svelte";
  import FilterControl from "./FilterControl.svelte";
  import TimeControl from "./TimeControl.svelte";

  // The viewer controls declared on one level (an item, a container or a tab).
  let {
    controls,
    canvasEntity,
    metricsViewName = undefined,
    timeFilters = undefined,
  }: {
    controls: AppliedControl[];
    canvasEntity: CanvasEntity;
    // Set for an item's own controls: its filter controls read values from this metrics view.
    metricsViewName?: string;
    // Set for an item's own controls: the item's time filters, which tell what a time control
    // that isn't set inherits. The controls of a container or tab inherit from the canvas.
    timeFilters?: TimeFilterManager;
  } = $props();

  let enabled = $derived(canvasEntity.controls.enabled);
  let exportMode = $derived(canvasEntity.exportMode);
  let metricsViews = $derived(canvasEntity._metricsViews);
  let components = $derived(canvasEntity.componentsStore);
  let controlViews = $derived.by(() => {
    const instances = [...$components.values()];
    return derived(
      instances.map((c) => c.controls),
      (controls) =>
        controlMetricsViews(
          instances.map((c, i) => ({
            metricsViewName: c.metricsViewName,
            controls: controls[i],
          })),
        ),
    );
  });
  // Filter controls search their values within the canvas time range, like the filter bar.
  let { timeStart, timeEnd } = $derived(canvasEntity.timeFilterManager);

  // The first widget each control applies to. Its time filters tell what a time control that
  // isn't set inherits, and which grains the range in effect allows.
  let controlWidgets = $derived.by(() => {
    const instances = [...$components.values()];
    return derived(
      instances.map((c) => c.controls),
      (controls) => {
        const first = new Map<string, TimeFilterManager>();
        instances.forEach((component, i) => {
          for (const control of controls[i]) {
            if (!first.has(control.urlKey)) {
              first.set(control.urlKey, component.localTimeFilterManager);
            }
          }
        });
        return first;
      },
    );
  });
  function timeFor(control: AppliedControl): TimeFilterManager {
    return (
      timeFilters ??
      $controlWidgets.get(control.urlKey) ??
      canvasEntity.timeFilterManager
    );
  }
  // Display names of the measures and dimensions of the canvas's metrics views.
  let fieldLabels = $derived(controlFieldLabels($metricsViews));

  function fieldLabel(name: string): string {
    return fieldLabels.get(name) ?? name;
  }

  // The metrics views a filter control reads its values from: those of the widgets it applies
  // to that have its dimension.
  function metricsViewsFor(control: AppliedControl): string[] {
    if (metricsViewName) return [metricsViewName];
    return ($controlViews.get(control.urlKey) ?? []).filter((view) =>
      $metricsViews[view]?.state?.validSpec?.dimensions?.some(
        (d) => d.name === control.control.target,
      ),
    );
  }

  // In exports there is nothing to click, so a control reads as text: "Metric: Impressions".
  function staticText(control: AppliedControl): string {
    return controlText(
      { ...control, values: control.values ?? control.shownValues ?? null },
      fieldLabel,
      inheritedTime(timeFor(control)),
    );
  }
</script>

{#snippet inputs()}
  {#each controls as control (control.urlKey)}
    <!-- Pointing at a control of a level shows which widgets it changes (see CanvasComponent). -->
    <div
      class="min-w-0 max-w-full"
      role="presentation"
      onmouseenter={() => {
        if (control.level !== "item") {
          canvasEntity.controls.hovered.set(control.urlKey);
        }
      }}
      onmouseleave={() => canvasEntity.controls.hovered.set(null)}
    >
      {#if control.control.kind === ControlKind.Filter}
        <FilterControl
          {control}
          label={controlLabel(control.control, fieldLabel)}
          metricsViewNames={metricsViewsFor(control)}
          otherFilters={(view) =>
            canvasEntity.expressionFilterManager.getOtherDimensionsFilter(
              control.control.target ?? "",
              view,
            )}
          dimensionType={(view) =>
            $metricsViews[view]?.state?.validSpec?.dimensions?.find(
              (d) => d.name === control.control.target,
            )?.dataType?.code}
          {timeStart}
          {timeEnd}
          onChange={(filter) =>
            canvasEntity.controls.set(control, { values: null, filter })}
        />
      {:else if control.control.kind === ControlKind.Property}
        <ControlInput
          {control}
          {fieldLabel}
          onChange={(values) => canvasEntity.controls.set(control, { values })}
        />
      {:else}
        <TimeControl
          {control}
          {canvasEntity}
          timeFilterManager={timeFor(control)}
          onChange={(values) => canvasEntity.controls.set(control, { values })}
        />
      {/if}
    </div>
  {/each}
{/snippet}

{#if $enabled && controls.length}
  {#if $exportMode}
    <div class="static-controls">
      {#each controls as control (control.urlKey)}
        <span>{staticText(control)}</span>
      {/each}
    </div>
  {:else}
    <!-- Controls that don't fit on one line wrap onto the next, like the filter bar's chips,
         so what is applied always stays in view. In the editor, pressing a widget's bar selects
         the widget, as pressing anywhere else on it does. -->
    <div class="control-bar">
      {@render inputs()}
    </div>
  {/if}
{/if}

<style lang="postcss">
  .control-bar {
    @apply flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5;
  }

  .static-controls {
    @apply flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-fg-secondary;
  }
</style>
