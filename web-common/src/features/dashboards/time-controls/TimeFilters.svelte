<script lang="ts">
  import * as Tooltip from "@rilldata/web-common/components/tooltip-v2";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import { Nudge } from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components";
  import TimeRangePicker from "@rilldata/web-common/features/dashboards/time-controls/super-pill/TimeRangePicker.svelte";
  import type { TimeFiltersConfig } from "@rilldata/web-common/features/dashboards/time-controls/time-filters-config.ts";
  import Calendar from "@rilldata/web-common/components/icons/Calendar.svelte";
  import Metadata from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/Metadata.svelte";
  import ComparisonTimeRangePicker from "@rilldata/web-common/features/dashboards/time-controls/comparison-pill/ComparisonTimeRangePicker.svelte";
  import type { YAMLConfigProvider } from "@rilldata/web-common/features/dashboards/providers/YAMLConfigProvider.svelte.ts";
  import type { MetricsViewsProvider } from "@rilldata/web-common/features/metrics-views/providers/MetricsViewsProvider.svelte.ts";
  import AggregationGrainSelector from "@rilldata/web-common/features/dashboards/time-controls/AggregationGrainSelector.svelte";
  import PillGroup from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/PillGroup.svelte";

  let {
    timeFilterManager,
    metricsViewsProvider,
    yamlConfigProvider,
    context,
    config,
    enableComparisonShortcut = false,
  }: {
    timeFilterManager: TimeFilterManager;
    metricsViewsProvider: MetricsViewsProvider;
    yamlConfigProvider: YAMLConfigProvider;
    context: string;
    config: TimeFiltersConfig;
    enableComparisonShortcut?: boolean;
  } = $props();

  let {
    hidePan = false,
    showComparisonSelector = true,
    showGrainPicker = false,
  } = $derived(config);

  let { timeZone, minDate, maxDate, canPanLeft, canPanRight } =
    $derived(timeFilterManager);
</script>

<div
  class="flex flex-row flex-wrap gap-x-2 gap-y-1.5 items-center pointer-events-auto"
>
  <Tooltip.Root delayDuration={0}>
    <Tooltip.Trigger class="cursor-default text-fg-secondary">
      <Calendar size="16px" />
    </Tooltip.Trigger>
    <Tooltip.Content side="bottom" sideOffset={10}>
      <Metadata
        {timeZone}
        timeStart={minDate?.toJSDate()}
        timeEnd={maxDate?.toJSDate()}
      />
    </Tooltip.Content>
  </Tooltip.Root>

  <PillGroup>
    {#if !hidePan}
      <Nudge
        {canPanLeft}
        {canPanRight}
        onPan={(dir) => timeFilterManager.onPan(dir)}
        direction="left"
      />
      <Nudge
        {canPanLeft}
        {canPanRight}
        onPan={(dir) => timeFilterManager.onPan(dir)}
        direction="right"
      />
    {/if}

    <TimeRangePicker
      {timeFilterManager}
      {metricsViewsProvider}
      {yamlConfigProvider}
      {context}
      {config}
    />
  </PillGroup>

  {#if showComparisonSelector}
    <ComparisonTimeRangePicker
      {enableComparisonShortcut}
      {timeFilterManager}
      {metricsViewsProvider}
      {config}
    />
  {/if}

  {#if showGrainPicker}
    <AggregationGrainSelector {timeFilterManager} />
  {/if}
</div>
