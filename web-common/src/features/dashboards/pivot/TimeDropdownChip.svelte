<script context="module" lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
  import type { AvailableTimeGrain } from "@rilldata/web-common/lib/time/types";
  import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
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
  export let availableGrains: V1TimeGrain[] = [];
  export let onTimeGrainSelect: (timeGrain: V1TimeGrain) => void = () => {};
  // Set for a time chip whose values become columns: the dropdown then also
  // offers the order of those columns.
  export let timeColumnOrder: PivotTimeColumnOrder = "asc";
  export let onTimeColumnOrderSelect:
    | ((order: PivotTimeColumnOrder) => void)
    | undefined = undefined;
  export let onRemove: () => void = () => {};
  export let onmousedown: ((e: MouseEvent) => void) | undefined = undefined;
  export let onclick: ((e: MouseEvent) => void) | undefined = undefined;

  let dropdownOpen = false;

  $: timeGrainOptions = availableGrains.map((grain) => ({
    main: TIME_GRAIN[grain as AvailableTimeGrain]?.label || grain,
    key: grain,
  }));

  const timeColumnOrderOptions: {
    key: PivotTimeColumnOrder;
    label: string;
  }[] = [
    { key: "asc", label: m.dashboard_time_columns_oldest_first() },
    { key: "desc", label: m.dashboard_time_columns_newest_first() },
  ];

  function handleTimeGrainSelect(timeGrain: V1TimeGrain) {
    onTimeGrainSelect(timeGrain);
    dropdownOpen = false;
  }

  function handleTimeColumnOrderSelect(order: PivotTimeColumnOrder) {
    onTimeColumnOrderSelect?.(order);
    dropdownOpen = false;
  }
</script>

{#if timeGrainOptions.length > 0 || onTimeColumnOrderSelect}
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
      {#if onTimeColumnOrderSelect}
        {#if timeGrainOptions.length > 0}
          <DropdownMenu.Separator />
        {/if}
        <DropdownMenu.Group>
          <DropdownMenu.Label>
            {m.dashboard_time_columns_order()}
          </DropdownMenu.Label>
          {#each timeColumnOrderOptions as option (option.key)}
            <DropdownMenu.CheckboxItem
              checkRight
              checked={option.key === timeColumnOrder}
              class="text-xs cursor-pointer"
              onclick={() => handleTimeColumnOrderSelect(option.key)}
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
