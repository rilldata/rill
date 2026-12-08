<script context="module" lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
  import { isGrainBigger } from "@rilldata/web-common/lib/time/grains";
  import { translateGrainName } from "@rilldata/web-common/lib/time/new-grains";
  import type { AvailableTimeGrain } from "@rilldata/web-common/lib/time/types";
  import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
  import { pivotTimeColumnOrderOptions } from "./pivot-constants";
  import PivotChip from "./PivotChip.svelte";
  import type { PivotChipData, PivotTimeColumnOrder } from "./types";
</script>

<script lang="ts">
  export let item: PivotChipData;
  export let removable = false;
  export let grab = false;
  export let slideDuration = 150;
  export let active = false;
  export let fullWidth = false;
  // The grains no other time pill uses.
  export let availableGrains: V1TimeGrain[] = [];
  export let onTimeGrainSelect: (timeGrain: V1TimeGrain) => void = () => {};
  // Set when the order applies: a time pill in the columns of a nested table.
  export let timeColumnOrder: PivotTimeColumnOrder | undefined = undefined;
  export let setTimeColumnOrder:
    | ((order: PivotTimeColumnOrder) => void)
    | undefined = undefined;
  export let onRemove: () => void = () => {};
  export let onmousedown: ((e: MouseEvent) => void) | undefined = undefined;
  export let onclick: ((e: MouseEvent) => void) | undefined = undefined;

  let dropdownOpen = false;

  // The pill's own grain is in use, so it joins the free ones in grain order.
  $: timeGrainOptions = [
    ...new Set([...availableGrains, item.id as V1TimeGrain]),
  ]
    .sort((a, b) => (isGrainBigger(a, b) ? 1 : isGrainBigger(b, a) ? -1 : 0))
    .map((grain) => ({
      main: translateGrainName(
        TIME_GRAIN[grain as AvailableTimeGrain]?.label ?? grain,
      ),
      key: grain,
    }));
  $: canOrderColumns = !!timeColumnOrder && !!setTimeColumnOrder;

  const timeColumnOrderOptions = pivotTimeColumnOrderOptions();

  function handleTimeGrainSelect(timeGrain: V1TimeGrain) {
    onTimeGrainSelect(timeGrain);
    dropdownOpen = false;
  }
</script>

{#if timeGrainOptions.length > 1 || canOrderColumns}
  <DropdownMenu.Root bind:open={dropdownOpen}>
    <DropdownMenu.Trigger>
      {#snippet child({ props })}
        <div {...props}>
          <PivotChip
            {item}
            {removable}
            {grab}
            {active}
            {slideDuration}
            {fullWidth}
            {onmousedown}
            {onclick}
            {onRemove}
          >
            <div class="grain-dropdown" slot="body">
              <span
                class="flex-none transition-transform"
                class:-rotate-180={dropdownOpen}
              >
                <CaretDownIcon size="12px" />
              </span>
            </div>
          </PivotChip>
        </div>
      {/snippet}
    </DropdownMenu.Trigger>
    <DropdownMenu.Content class="min-w-52" align="start">
      <DropdownMenu.Group>
        {#if canOrderColumns}
          <DropdownMenu.Label>{m.dashboard_grain()}</DropdownMenu.Label>
        {/if}
        {#each timeGrainOptions as option (option.key)}
          <DropdownMenu.CheckboxItem
            checkRight
            checked={option.key === item.id}
            class="text-xs cursor-pointer capitalize"
            onclick={() => handleTimeGrainSelect(option.key)}
          >
            {option.main}
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.Group>
      {#if canOrderColumns}
        <DropdownMenu.Separator />
        <DropdownMenu.Group>
          <DropdownMenu.Label>
            {m.dashboard_pivot_column_order()}
          </DropdownMenu.Label>
          {#each timeColumnOrderOptions as option (option.value)}
            <DropdownMenu.CheckboxItem
              checkRight
              checked={option.value === timeColumnOrder}
              class="text-xs cursor-pointer"
              onclick={() => setTimeColumnOrder?.(option.value)}
            >
              {option.label}
            </DropdownMenu.CheckboxItem>
          {/each}
        </DropdownMenu.Group>
      {/if}
    </DropdownMenu.Content>
  </DropdownMenu.Root>
{:else}
  <PivotChip
    {item}
    {removable}
    {grab}
    {active}
    {slideDuration}
    {fullWidth}
    {onmousedown}
    {onclick}
    {onRemove}
  />
{/if}
