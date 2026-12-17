<script lang="ts">
  import PillGroup from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/PillGroup.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import Label from "@rilldata/web-common/components/forms/Label.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import {
    TimeComparisonOption,
    TimeRangePreset,
  } from "@rilldata/web-common/lib/time/types.ts";
  import { TIME_COMPARISON } from "@rilldata/web-common/lib/time/config.ts";
  import {
    MinSupportedGrain,
    V1TimeGrainToDateTimeUnit,
  } from "@rilldata/web-common/lib/time/new-grains.ts";
  import RangeDisplay from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/RangeDisplay.svelte";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import CalendarPlusDateInput from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/CalendarPlusDateInput.svelte";
  import type { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
  import type { Interval } from "luxon";
  import type { TimeFiltersConfig } from "@rilldata/web-common/features/dashboards/time-controls/time-filters-config.ts";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import InheritTimeRangeOption from "@rilldata/web-common/features/dashboards/time-controls/super-pill/new-time-dropdown/InheritTimeRangeOption.svelte";
  import { INHERIT_TIME_RANGE_ALIAS } from "@rilldata/web-common/features/dashboards/time-controls/new-time-controls.ts";

  let {
    timeFilterManager,
    metricsViewsProvider,
    config,
  }: {
    timeFilterManager: TimeFilterManager;
    metricsViewsProvider: MetricsViewsProvider;
    config: TimeFiltersConfig;
  } = $props();
  let {
    showFullRange = true,
    allowCustomTimeRange = true,
    showInheritRange = false,
    side = "bottom",
  } = $derived(config);

  let {
    timeRange,
    timeGrain,
    timeZone,
    minDate,
    maxDate,
    urlComparisonTimeRange,
    comparisonTimeRange,
    isCustomComparison,
    showComparison,
    comparisonTimeRangeOptions,
    comparisonInterval,

    parent,
  } = $derived(timeFilterManager);

  let { largestMinTimeGrain } = $derived(metricsViewsProvider);

  let open = $state(false);
  let showSelector = $state(false);

  let disabled = $derived(timeRange === TimeRangePreset.ALL_TIME || undefined);

  let firstOption = $derived(comparisonTimeRangeOptions[0]);
  let label = $derived(
    TIME_COMPARISON[
      (comparisonTimeRange ?? firstOption?.name) as TimeComparisonOption
    ]?.label ?? m.time_custom_range(),
  );
  let selectedLabel = $derived(
    comparisonTimeRange ?? firstOption?.name ?? m.time_custom_range(),
  );

  let inheritedComparisonTimeRange = $derived(
    urlComparisonTimeRange === INHERIT_TIME_RANGE_ALIAS,
  );
  let inheritedComparisonDesc = $derived(
    parent?.showComparison
      ? (TIME_COMPARISON[parent?.comparisonTimeRange as TimeComparisonOption]
          ?.label ?? m.time_custom_range())
      : m.canvas_comparison_off(),
  );

  function applyCustomRange(range: Interval<true>) {
    // In UTC since the rill time parser does not accept zone offsets.
    onSelectComparisonRange(
      `${range.start.toJSDate().toISOString()} to ${range.end.toJSDate().toISOString()}`,
    );
  }

  function onSelectComparisonRange(range: string) {
    open = false;
    timeFilterManager.onSelectComparisonRange(range);
  }
</script>

<PillGroup
  title={disabled
    ? "Comparison not available when viewing all time range"
    : undefined}
>
  <button
    {disabled}
    class="flex gap-x-1.5 cursor-pointer"
    onclick={() => timeFilterManager.onToggleShowComparison()}
    type="button"
    aria-label={m.dashboard_toggle_time_comparison_aria()}
  >
    <div class="pointer-events-none flex items-center gap-x-1.5">
      <Switch
        checked={showComparison}
        id="comparing"
        small
        disabled={disabled ?? false}
      />

      <Label class="font-normal text-xs cursor-pointer" for="comparing">
        <span class:opacity-50={disabled}>{m.time_comparing()}</span>
      </Label>
    </div>
  </button>
  {#if timeGrain && comparisonInterval}
    <DropdownMenu.Root
      bind:open
      onOpenChange={() => {
        showSelector = isCustomComparison && showComparison;
      }}
    >
      <DropdownMenu.Trigger {disabled}>
        {#snippet child({ props })}
          <button
            {...props}
            {disabled}
            aria-disabled={disabled}
            aria-label={m.dashboard_select_time_comparison_aria()}
            type="button"
            class="rounded-r-full"
          >
            <div class="gap-x-2 flex" class:opacity-50={!showComparison}>
              {#if inheritedComparisonTimeRange && showInheritRange}
                <b class="line-clamp-1">{m.canvas_inherit_from_canvas()}</b>
                <span class="line-clamp-1 text-fg-secondary">
                  · {inheritedComparisonDesc}
                </span>
              {:else if !comparisonTimeRangeOptions.length && !showComparison}
                <!-- No preset fits the range, but a custom period can still be picked from the dropdown. -->
                <p>
                  {allowCustomTimeRange
                    ? m.time_select_comparison_period()
                    : m.time_no_comparison_period()}
                </p>
              {:else}
                <b class="line-clamp-1">{label}</b>
                {#if comparisonInterval?.isValid && showFullRange}
                  <RangeDisplay interval={comparisonInterval} {timeGrain} />
                {/if}
              {/if}
            </div>
            <span
              class="flex-none transition-transform"
              class:-rotate-180={open}
              class:opacity-50={!showComparison}
            >
              <CaretDownIcon />
            </span>
          </button>
        {/snippet}
      </DropdownMenu.Trigger>

      <DropdownMenu.Content
        align="start"
        {side}
        class="p-0 overflow-hidden max-w-[calc(100vw-2rem)]"
      >
        <!-- Side-by-side panels overflow phones; they stack and scroll instead. -->
        <div
          class="flex flex-col sm:flex-row max-h-[70vh] sm:max-h-none overflow-y-auto sm:overflow-y-visible"
        >
          <div
            class="flex flex-col border-b sm:border-b-0 sm:border-r w-full sm:w-48 p-1"
          >
            {#if showInheritRange}
              <InheritTimeRangeOption
                inherited={inheritedComparisonTimeRange}
                onSelect={onSelectComparisonRange}
              />
            {/if}

            {#each comparisonTimeRangeOptions as option (option.name)}
              {@const preset = TIME_COMPARISON[option.name]}
              {@const selected = selectedLabel === option.name}
              <DropdownMenu.Item
                class="flex gap-x-2"
                onclick={() => onSelectComparisonRange(option.name)}
              >
                <span class:font-bold={selected}>
                  {preset?.label || option.name}
                </span>
              </DropdownMenu.Item>
              {#if option.name === TimeComparisonOption.CONTIGUOUS && comparisonTimeRangeOptions.length > 2}
                <DropdownMenu.Separator />
              {/if}
            {/each}
            {#if allowCustomTimeRange}
              {#if comparisonTimeRangeOptions.length}
                <DropdownMenu.Separator />
              {/if}

              <DropdownMenu.Item
                data-range="custom"
                closeOnSelect={false}
                onclick={() => {
                  showSelector = !showSelector;
                }}
              >
                <span class:font-bold={isCustomComparison && showComparison}>
                  {m.time_custom()}
                </span>
              </DropdownMenu.Item>
            {/if}
          </div>
          {#if showSelector}
            <div class="bg-surface-background flex flex-col w-full sm:w-60 p-3">
              {#if !comparisonInterval || comparisonInterval?.isValid}
                <CalendarPlusDateInput
                  minTimeGrain={V1TimeGrainToDateTimeUnit[
                    largestMinTimeGrain ?? MinSupportedGrain
                  ]}
                  {maxDate}
                  {minDate}
                  interval={comparisonInterval}
                  zone={timeZone}
                  onApply={applyCustomRange}
                  closeMenu={() => (open = false)}
                />
              {/if}
            </div>
          {/if}
        </div>
      </DropdownMenu.Content>
    </DropdownMenu.Root>

    <style lang="postcss">
      button {
        @apply gap-x-1;
      }
    </style>
  {/if}
</PillGroup>
