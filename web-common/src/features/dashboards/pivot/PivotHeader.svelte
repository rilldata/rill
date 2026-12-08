<script lang="ts">
  import Column from "@rilldata/web-common/components/icons/Column.svelte";
  import Row from "@rilldata/web-common/components/icons/Row.svelte";
  import { splitPivotChips } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils.ts";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import { slide } from "svelte/transition";
  import DragList from "./DragList.svelte";
  import PivotAutoArrangeZone from "./PivotAutoArrangeZone.svelte";
  import { lastNestState } from "./PivotToolbar.svelte";
  import {
    type PivotChipData,
    PivotChipType,
    type PivotMeasureFormatting,
    type PivotState,
    type PivotTimeColumnOrder,
  } from "./types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let pivotState: PivotState;
  export let setRows: (items: PivotChipData[]) => void;
  export let setColumns: (items: PivotChipData[]) => void;
  // Moves the measures between the columns and the rows (see pivot-row-levels.ts).
  export let setMeasuresOnRows: (onRows: boolean) => void;
  // Moves a dimension between the rows and the columns in one update.
  export let moveDimension: (id: string, toRows: boolean) => void;
  export let setTimeColumnOrder: (order: PivotTimeColumnOrder) => void;
  export let setMeasureFormatting:
    | ((measureName: string, fmt: PivotMeasureFormatting | null) => void)
    | undefined = undefined;
  export let lowerIsBetterMap: Record<string, boolean> = {};
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;
  export let onEditEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;
  export let onDeleteEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;

  $: ({
    rows,
    columns,
    tableMode,
    measureFormatting,
    timeColumnOrder = "asc",
  } = pivotState);
  $: ephemeralMeasureNames = new Set(
    ephemeralMeasures?.map((def) => def.name) ?? [],
  );
  $: splitColumns = splitPivotChips(columns);
  $: fullColumns = splitColumns.dimension.concat(splitColumns.measure);
  $: isFlat = tableMode === "flat";
  $: columnsForList = isFlat ? columns : fullColumns;

  function updateColumn(items: PivotChipData[]) {
    // Reset lastNestState when columns are updated
    lastNestState.set(null);
    setColumns(items);
  }

  // Measure chips in the rows put the measures on rows; the store keeps them as
  // one block after the row dimensions and moves the rest of the measures
  // along (see placePivotRows).
  function updateRows(items: PivotChipData[]) {
    setRows(items);
  }

  // The measures are one axis, so a measure takes the rest with it.
  function moveToOtherZone(item: PivotChipData, from: "rows" | "columns") {
    if (item.type === PivotChipType.Measure) {
      setMeasuresOnRows(from === "columns");
      return;
    }
    lastNestState.set(null);
    moveDimension(item.id, from === "columns");
  }
</script>

<div class="header" transition:slide>
  {#if !isFlat}
    <div class="header-row" transition:slide={{ duration: 200, axis: "y" }}>
      <span class="row-label">
        <Row size="16px" />
        {m.dashboard_rows()}
      </span>
      <DragList
        zone="rows"
        {tableMode}
        placeholder={m.dashboard_drag_dimensions_or_measures()}
        items={rows}
        onUpdate={updateRows}
        {measureFormatting}
        {setMeasureFormatting}
        {lowerIsBetterMap}
        {ephemeralMeasureNames}
        {onEditEphemeralMeasure}
        {onDeleteEphemeralMeasure}
        onMoveToOtherZone={(item) => moveToOtherZone(item, "rows")}
      />
    </div>
    <PivotAutoArrangeZone
      {rows}
      columns={columnsForList}
      setRows={updateRows}
      setColumns={updateColumn}
    />
  {/if}
  <div class="header-row">
    <div class="row-label">
      <Column size="16px" />
      {m.dashboard_columns()}
    </div>

    <DragList
      zone="columns"
      {tableMode}
      items={columnsForList}
      placeholder={m.dashboard_drag_dimensions_or_measures()}
      onUpdate={updateColumn}
      {measureFormatting}
      {setMeasureFormatting}
      {lowerIsBetterMap}
      {ephemeralMeasureNames}
      {onEditEphemeralMeasure}
      {onDeleteEphemeralMeasure}
      onMoveToOtherZone={isFlat
        ? undefined
        : (item) => moveToOtherZone(item, "columns")}
      {timeColumnOrder}
      {setTimeColumnOrder}
    />
  </div>
</div>

<style lang="postcss">
  .header {
    @apply flex flex-col border-b select-none;
    @apply bg-surface-background justify-center py-2 gap-y-2;
    @apply flex flex-col flex-none relative overflow-hidden;
    @apply z-0;
    transition-property: height;
    will-change: height;
    @apply select-none;
  }

  .header-row {
    @apply flex items-center gap-x-2 px-2;
  }
  .row-label {
    @apply w-20 flex items-center gap-x-1 flex-shrink-0 text-fg-secondary;
  }
</style>
