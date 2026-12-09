<script lang="ts">
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import Column from "@rilldata/web-common/components/icons/Column.svelte";
  import Row from "@rilldata/web-common/components/icons/Row.svelte";
  import {
    Popover,
    PopoverContent,
    PopoverTrigger,
  } from "@rilldata/web-common/components/popover";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
  import { isGrainBigger } from "@rilldata/web-common/lib/time/grains";
  import { translateGrainName } from "@rilldata/web-common/lib/time/new-grains";
  import type { AvailableTimeGrain } from "@rilldata/web-common/lib/time/types";
  import type { V1TimeGrain } from "@rilldata/web-common/runtime-client";
  import { Palette, Pencil, Trash2 } from "lucide-svelte";
  import type { HTMLButtonAttributes } from "svelte/elements";
  import { capitalizeFirstChar } from "@rilldata/web-common/features/dashboards/url-state/time-ranges/RillTime";
  import MeasureFormattingControls from "./MeasureFormattingControls.svelte";
  import { pivotTimeColumnOrderOptions } from "./pivot-constants";
  import PivotChip from "./PivotChip.svelte";
  import {
    PivotChipType,
    type PivotChipData,
    type PivotMeasureFormatting,
    type PivotTimeColumnOrder,
  } from "./types";

  // A pill in the rows or the columns: a click opens the field's settings.
  // Settings of the field live here; settings of the whole table live on the toolbar.
  // Reordering and removing stay on the pill itself: drag it, or select its ✕.
  let {
    item,
    zone,
    onmousedown,
    onRemove,
    onMoveMeasures,
    timeGrains = [],
    onTimeGrainSelect,
    timeColumnOrder,
    setTimeColumnOrder,
    fmt,
    lowerIsBetter = false,
    onFormatChange,
    ephemeral = false,
    onEditEphemeral,
    onDeleteEphemeral,
  }: {
    item: PivotChipData;
    zone: "rows" | "columns";
    // Starts a drag; a click without a drag opens the menu.
    onmousedown: (e: MouseEvent) => void;
    onRemove: () => void;
    // Moves every measure to the other zone; set on measure pills outside a flat table.
    onMoveMeasures?: () => void;
    // The grains no other time pill uses.
    timeGrains?: V1TimeGrain[];
    onTimeGrainSelect?: (grain: V1TimeGrain) => void;
    // Set when the order applies: a time pill in the columns of a nested table.
    timeColumnOrder?: PivotTimeColumnOrder;
    setTimeColumnOrder?: (order: PivotTimeColumnOrder) => void;
    fmt?: PivotMeasureFormatting;
    lowerIsBetter?: boolean;
    // Set when the measure takes conditional formatting.
    onFormatChange?: (fmt: PivotMeasureFormatting | null) => void;
    // An adhoc measure: an fx marker on the pill and Edit and Delete actions.
    ephemeral?: boolean;
    onEditEphemeral?: () => void;
    onDeleteEphemeral?: () => void;
  } = $props();

  let open = $state(false);
  // The whole pill, which the menu lines up with; its body button is the trigger.
  let anchor = $state<HTMLElement | null>(null);
  let isMeasure = $derived(item.type === PivotChipType.Measure);
  let isTime = $derived(item.type === PivotChipType.Time);
  let formattable = $derived(isMeasure && !!onFormatChange);
  let title = $derived(isTime ? m.pivot_time_prefix() : item.title);

  // The pill's own grain is in use, so it joins the free ones in grain order.
  let grainOptions = $derived(
    [...new Set([...timeGrains, item.id as V1TimeGrain])]
      .sort((a, b) => (isGrainBigger(a, b) ? 1 : isGrainBigger(b, a) ? -1 : 0))
      .map((grain) => {
        const label = translateGrainName(
          TIME_GRAIN[grain as AvailableTimeGrain]?.label ?? grain,
        );
        return { value: grain, label: capitalizeFirstChar(label) };
      }),
  );
  const timeColumnOrderOptions = pivotTimeColumnOrderOptions();

  let canChooseGrain = $derived(
    isTime && grainOptions.length > 1 && !!onTimeGrainSelect,
  );
  let canOrderColumns = $derived(
    isTime && !!timeColumnOrder && !!setTimeColumnOrder,
  );
  let canEditEphemeral = $derived(
    ephemeral && (!!onEditEphemeral || !!onDeleteEphemeral),
  );
  // A pill with nothing to set, such as a dimension, has no menu.
  let hasMenu = $derived(
    canChooseGrain ||
      canOrderColumns ||
      formattable ||
      canEditEphemeral ||
      !!onMoveMeasures,
  );

  let moveMeasuresLabel = $derived(
    zone === "rows"
      ? m.dashboard_pivot_move_measures_to_columns()
      : m.dashboard_pivot_move_measures_to_rows(),
  );

  function close(then?: () => void) {
    open = false;
    then?.();
  }
</script>

{#snippet pill(triggerProps?: HTMLButtonAttributes)}
  <div bind:this={anchor}>
    <PivotChip
      {item}
      grab
      removable
      caret={hasMenu}
      active={open}
      {onmousedown}
      {onRemove}
      {triggerProps}
    >
      <div class="flex items-center gap-x-1" slot="body">
        {#if ephemeral}
          <span class="text-[10px] font-semibold italic">ƒx</span>
        {/if}
        {#if fmt}
          <Palette size="12px" />
        {/if}
      </div>
    </PivotChip>
  </div>
{/snippet}

{#if hasMenu}
  <Popover bind:open>
    <PopoverTrigger>
      {#snippet child({ props })}
        {@render pill(props)}
      {/snippet}
    </PopoverTrigger>
    <PopoverContent
      customAnchor={anchor}
      align="start"
      side="bottom"
      class="{formattable ? 'w-[340px]' : 'w-60'} p-0"
    >
      <div class="flex items-center gap-x-1.5 px-3 pb-2 pt-2.5">
        {#if ephemeral}
          <span class="text-xs font-semibold italic">ƒx</span>
        {/if}
        <span class="truncate text-sm font-semibold" title={item.title}>
          {title}
        </span>
      </div>

      {#if canChooseGrain || canOrderColumns}
        <div class="flex flex-col gap-y-2 px-3 pb-3">
          {#if canChooseGrain && onTimeGrainSelect}
            <div class="setting">
              <span>{m.dashboard_grain()}</span>
              <Select
                id="pivot-pill-grain-{zone}-{item.id}"
                ariaLabel={m.dashboard_grain()}
                value={item.id}
                options={grainOptions}
                onChange={(grain) => onTimeGrainSelect(grain as V1TimeGrain)}
                size="sm"
                width={120}
              />
            </div>
          {/if}
          {#if canOrderColumns && timeColumnOrder && setTimeColumnOrder}
            <!-- One order for the whole table, though a time pill sets it. -->
            <div class="flex flex-col gap-y-1">
              <div class="setting">
                <span>{m.dashboard_pivot_column_order()}</span>
                <Select
                  id="pivot-pill-time-order-{item.id}"
                  ariaLabel={m.dashboard_pivot_column_order()}
                  value={timeColumnOrder}
                  options={timeColumnOrderOptions}
                  onChange={(order) =>
                    setTimeColumnOrder(order as PivotTimeColumnOrder)}
                  size="sm"
                  width={120}
                />
              </div>
              <p class="text-xs text-fg-secondary">
                {m.dashboard_pivot_column_order_all_time_columns()}
              </p>
            </div>
          {/if}
        </div>
      {/if}

      {#if formattable && onFormatChange}
        <div class="flex flex-col gap-y-1.5 px-3 pb-3">
          <span class="text-xs text-fg-secondary">
            {m.dashboard_pivot_conditional_formatting()}
          </span>
          <MeasureFormattingControls
            id="{zone}-{item.id}"
            {fmt}
            {lowerIsBetter}
            onChange={onFormatChange}
          />
        </div>
      {/if}

      {#if canEditEphemeral}
        <div class="actions">
          {#if onEditEphemeral}
            <button type="button" onclick={() => close(onEditEphemeral)}>
              <Pencil size="14px" />
              {m.dashboard_pivot_edit_measure()}
            </button>
          {/if}
          {#if onDeleteEphemeral}
            <button
              type="button"
              class="text-destructive"
              onclick={() => close(onDeleteEphemeral)}
            >
              <Trash2 size="14px" />
              {m.dashboard_pivot_delete_measure()}
            </button>
          {/if}
        </div>
      {/if}

      {#if onMoveMeasures}
        <div class="actions">
          <button type="button" onclick={() => close(onMoveMeasures)}>
            {#if zone === "rows"}
              <Column size="14px" />
            {:else}
              <Row size="14px" />
            {/if}
            {moveMeasuresLabel}
          </button>
        </div>
      {/if}
    </PopoverContent>
  </Popover>
{:else}
  {@render pill()}
{/if}

<style lang="postcss">
  .setting {
    @apply flex items-center justify-between gap-x-2 text-xs;
  }

  .actions {
    @apply flex flex-col border-t py-1;
  }

  .actions button {
    @apply flex w-full items-center gap-x-2 px-3 py-1.5 text-left text-xs;
    @apply outline-none;
  }

  .actions button:hover,
  .actions button:focus-visible {
    @apply bg-popover-accent;
  }
</style>
