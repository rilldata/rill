<script lang="ts">
  import AggregationGrainSelector from "@rilldata/web-common/features/dashboards/time-controls/AggregationGrainSelector.svelte";
  import PillGroup from "@rilldata/web-common/features/dashboards/time-controls/super-pill/components/PillGroup.svelte";
  import TimeRangePicker from "@rilldata/web-common/features/dashboards/time-controls/super-pill/TimeRangePicker.svelte";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import {
    DateTimeUnitToV1TimeGrain,
    V1TimeGrainToDateTimeUnit,
  } from "@rilldata/web-common/lib/time/new-grains";
  import type { V1TimeGrain } from "@rilldata/web-common/runtime-client";
  import type { DateTimeUnit } from "luxon";
  import type { CanvasEntity } from "../stores/canvas-entity";
  import { ControlKind, type AppliedControl } from "./controls";

  // A time range or time grain control, shown as the filter bar's own time range pill or grain
  // picker with only the control's options and "Inherit from canvas". They show the time and
  // grain the control's widgets use, read from `timeFilterManager`.
  let {
    control,
    canvasEntity,
    timeFilterManager,
    onChange,
  }: {
    control: AppliedControl;
    canvasEntity: CanvasEntity;
    // The time filters of a widget the control applies to.
    timeFilterManager: TimeFilterManager;
    // Null resets the control, so its widgets inherit the range or grain again.
    onChange: (values: string[] | null) => void;
  } = $props();

  let { metricsViewsProvider, yamlConfigProvider } = $derived(
    canvasEntity.dashboardProvider,
  );
  let options = $derived(control.control.options ?? []);
  let inherits = $derived(control.values === null);
  // A control with a default of its own has no inherited range or grain to go back to.
  let offersInherit = $derived(!control.control.default?.length);

  let grains = $derived(
    options
      .map((option) => DateTimeUnitToV1TimeGrain[option as DateTimeUnit])
      .filter((grain): grain is V1TimeGrain => !!grain),
  );
</script>

<div class="time-control">
  {#if control.control.label}
    <span class="control-label">{control.control.label}</span>
  {/if}
  {#if control.control.kind === ControlKind.TimeRange}
    <PillGroup>
      <TimeRangePicker
        {timeFilterManager}
        {metricsViewsProvider}
        {yamlConfigProvider}
        context={control.urlKey}
        config={{ showFullRange: false, showInheritRange: offersInherit }}
        choices={{
          ranges: options,
          inherits,
          onSelect: (range) => onChange(range === null ? null : [range]),
        }}
      />
    </PillGroup>
  {:else}
    <AggregationGrainSelector
      {timeFilterManager}
      choices={{
        grains,
        canInherit: offersInherit,
        inherits,
        onSelect: (grain) =>
          onChange(grain === null ? null : [V1TimeGrainToDateTimeUnit[grain]]),
      }}
    />
  {/if}
</div>

<style lang="postcss">
  .time-control {
    @apply flex items-center gap-x-1.5 text-xs min-w-0 max-w-full;
  }

  .control-label {
    @apply text-fg-secondary font-medium whitespace-nowrap;
  }
</style>
