<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import { Chip } from "@rilldata/web-common/components/chip";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import ArrowDown from "@rilldata/web-common/components/icons/ArrowDown.svelte";
  import ChevronRight from "@rilldata/web-common/components/icons/ChevronRight.svelte";
  import {
    decodePivotSort,
    encodePivotSort,
    pivotSortTargetsEqual,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-sort";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { PivotCanvasComponent } from "../components/pivot";
  import { getSortChips } from "../components/pivot/default-sort";

  export let component: PivotCanvasComponent;
  export let label: string;

  $: ({ pivotState, config, pivotDataStore, specStore } = component);

  $: storedDefault = $config?.defaultSort;
  $: hasStoredDefault = $specStore?.default_sort !== undefined;

  // Field header clicks in the editor also update the initial sort settings.
  $: activeSort =
    $pivotState.sorting[0] ??
    (storedDefault ? undefined : $config.initialSorting?.[0]);

  $: columnDimensionAxes = $pivotDataStore?.columnDimensionAxes ?? {};

  $: activeTarget = activeSort
    ? decodePivotSort([activeSort], $config, columnDimensionAxes)
    : undefined;

  $: unsupportedActiveSort =
    $config?.measuresOnRows && !!activeSort && !activeTarget;

  // Show the active sort while the user is sorting; otherwise the stored default.
  // The stored default is not shown under an unsupported sort, as it isn't what the table shows.
  $: shownSort = unsupportedActiveSort
    ? undefined
    : (activeTarget ?? storedDefault);

  // A saved column value can leave the axes with the filters or time range, and a pivoted
  // column has no target with measures on rows; the table then falls back to its normal order.
  $: storedDefaultUnavailable =
    !activeSort &&
    !!storedDefault &&
    !!$pivotDataStore &&
    !$pivotDataStore.isFetching &&
    !encodePivotSort(storedDefault, $config, columnDimensionAxes).length;

  $: chips = shownSort ? getSortChips(shownSort, $config) : [];

  $: canMakeDefault =
    !!activeTarget && !pivotSortTargetsEqual(storedDefault, activeTarget);

  function makeDefault() {
    if (!activeTarget) return;
    void component.updateProperties({
      default_sort: activeTarget,
      sort_by: undefined,
      sort_dir: undefined,
      sort_comparison: undefined,
    });
  }

  function clearDefault() {
    component.updateProperty("default_sort", undefined);
  }
</script>

<div class="flex flex-col gap-y-2 py-1">
  <InputLabel small {label} id="default_sort" />

  {#if shownSort}
    <div
      class="flex items-center gap-1 flex-wrap"
      class:opacity-50={storedDefaultUnavailable}
    >
      {#each chips as chip, i (i)}
        {#if i > 0}
          <span class="text-fg-disabled shrink-0">
            <ChevronRight size="12px" />
          </span>
        {/if}
        <Chip readOnly compact type={chip.type} label={chip.label}>
          <span class="font-bold truncate" slot="body">{chip.label}</span>
        </Chip>
      {/each}
      <span
        class="ml-0.5 text-fg-secondary transition-transform"
        class:-rotate-180={!shownSort.desc}
        title={shownSort.desc
          ? m.canvas_default_sort_descending()
          : m.canvas_default_sort_ascending()}
      >
        <ArrowDown size="14px" />
      </span>
    </div>
  {:else if !hasStoredDefault && !unsupportedActiveSort}
    <span class="text-xs text-fg-disabled">
      {m.canvas_default_sort_empty()}
    </span>
  {/if}

  {#if unsupportedActiveSort}
    <span class="text-xs text-fg-disabled">
      {m.canvas_default_sort_measures_on_rows_unsupported()}
    </span>
  {/if}

  {#if storedDefaultUnavailable}
    <span class="text-xs text-fg-disabled">
      {m.canvas_default_sort_unavailable()}
    </span>
  {/if}

  {#if hasStoredDefault && !storedDefault}
    <span class="text-xs text-fg-disabled">
      {m.canvas_default_sort_invalid()}
    </span>
  {/if}

  {#if shownSort || hasStoredDefault}
    <div class="flex items-center justify-between">
      {#if shownSort}
        <Button type="text" disabled={!canMakeDefault} onclick={makeDefault}>
          {m.canvas_default_sort_set()}
        </Button>
      {/if}
      {#if hasStoredDefault}
        <Button type="text" onclick={clearDefault}
          >{m.canvas_default_sort_clear()}</Button
        >
      {/if}
    </div>
  {/if}
</div>
