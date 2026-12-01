<script lang="ts">
  import * as Popover from "@rilldata/web-common/components/popover";
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { derived } from "svelte/store";
  import { SlidersHorizontal } from "lucide-svelte";
  import {
    controlFieldLabels,
    controlKindLabel,
    controlLabel,
    controlSummary,
    inheritedTime,
  } from "./control-labels";
  import {
    ControlKind,
    controlMetricsViews,
    offeredTimeGrains,
    serializeControlValue,
    type AppliedControl,
  } from "./controls";
  import ControlInput from "./ControlInput.svelte";
  import FilterControl from "./FilterControl.svelte";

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
  let inherited = $derived(
    inheritedTime(timeFilters ?? canvasEntity.timeFilterManager),
  );

  let changed = $derived(canvasEntity.controls.changed);
  let changedCount = $derived(
    controls.filter((c) => $changed.some((d) => d.urlKey === c.urlKey)).length,
  );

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

  // A grain control offers only the grains the canvas's metrics views offer, which can change
  // after the control was written.
  let availableTimeGrains = $derived(
    canvasEntity.dashboardProvider.metricsViewsProvider.availableTimeGrains,
  );
  function withOfferedGrains(control: AppliedControl): AppliedControl {
    if (control.control.kind !== ControlKind.TimeGrain) return control;
    const options = control.control.options ?? [];
    const offered = offeredTimeGrains(options, availableTimeGrains);
    if (!offered.length || offered.length === options.length) return control;
    return { ...control, control: { ...control.control, options: offered } };
  }

  // In exports there is nothing to click, so a control reads as text: "Metric: Impressions".
  function staticText(control: AppliedControl): string {
    const label =
      controlLabel(control.control, fieldLabel) ||
      controlKindLabel(control.control.kind);
    const summary = controlSummary(
      { ...control, values: control.values ?? control.shownValues ?? null },
      fieldLabel,
      inherited,
    );
    return `${label}: ${summary}`;
  }

  // When the controls don't fit on one line they collapse into an "Adjust (n)" menu.
  // The inline row is measured while it's shown; the width it needed decides when to bring it back.
  let width = $state(0);
  let row = $state<HTMLElement | undefined>(undefined);
  let neededWidth = $state(0);
  let collapsed = $state(false);
  let keys = $derived(controls.map((c) => c.urlKey).join("|"));
  // What the controls are set to, since a pick can make a control wider.
  let stateKey = $derived(
    controls.map((c) => serializeControlValue(c.control, c) ?? "").join("|"),
  );

  $effect(() => {
    // A different set of controls needs a new measurement.
    void keys;
    collapsed = false;
    neededWidth = 0;
  });

  $effect(() => {
    void keys;
    void stateKey;
    if (width === 0) return;
    if (!collapsed) {
      if (row && row.scrollWidth > row.clientWidth + 1) {
        neededWidth = row.scrollWidth;
        collapsed = true;
      }
    } else if (width >= neededWidth) {
      collapsed = false;
    }
  });
</script>

{#snippet inputs()}
  {#each controls as control (control.urlKey)}
    <!-- Pointing at a control of a level shows which widgets it changes (see CanvasComponent). -->
    <div
      class="flex-none"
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
          {timeStart}
          {timeEnd}
          onChange={(filter) =>
            canvasEntity.controls.set(control, { values: null, filter })}
        />
      {:else}
        <ControlInput
          control={withOfferedGrains(control)}
          {fieldLabel}
          inherited={inherited[control.control.kind ?? ""]}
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
    <div
      class="w-full min-w-0"
      role="presentation"
      bind:clientWidth={width}
      onmousedown={(e) => e.stopPropagation()}
    >
      {#if collapsed}
        <Popover.Root>
          <Popover.Trigger>
            {#snippet child({ props })}
              <button
                {...props}
                type="button"
                class="adjust"
                class:changed={changedCount > 0}
              >
                <SlidersHorizontal size="12px" />
                {m.canvas_controls_adjust({ count: controls.length })}
              </button>
            {/snippet}
          </Popover.Trigger>
          <Popover.Content align="start" class="w-fit max-w-sm p-3">
            <div class="flex flex-col items-start gap-y-2">
              {@render inputs()}
            </div>
          </Popover.Content>
        </Popover.Root>
      {:else}
        <div class="control-bar" bind:this={row}>
          {@render inputs()}
        </div>
      {/if}
    </div>
  {/if}
{/if}

<style lang="postcss">
  .control-bar {
    @apply flex items-center gap-x-3 min-w-0 overflow-hidden;
  }

  .static-controls {
    @apply flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-fg-secondary;
  }

  .adjust {
    @apply flex items-center gap-x-1 h-6 px-2 text-xs whitespace-nowrap;
    @apply border rounded-sm bg-surface-background text-fg-primary;
  }

  .adjust:hover {
    @apply bg-surface-hover;
  }

  .adjust.changed {
    @apply border-primary-400 text-primary-700;
  }
</style>
