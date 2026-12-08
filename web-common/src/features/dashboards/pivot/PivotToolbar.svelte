<script module lang="ts">
  import { writable } from "svelte/store";
  import type { PivotChipData } from "./types";

  export const lastNestState = writable<PivotChipData[] | null>(null);
</script>

<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import PivotPanel from "@rilldata/web-common/components/icons/PivotPanel.svelte";
  import {
    flattenPivotChips,
    splitPivotChips,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils.ts";
  import Spinner from "@rilldata/web-common/features/entity-management/Spinner.svelte";
  import { EntityStatus } from "@rilldata/web-common/features/entity-management/types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { UnfoldHorizontal } from "lucide-svelte";
  import type { Snippet } from "svelte";
  import { get } from "svelte/store";
  import Pivot from "../../../components/icons/Pivot.svelte";
  import Tooltip from "../../../components/tooltip/Tooltip.svelte";
  import TooltipContent from "../../../components/tooltip/TooltipContent.svelte";
  import TableIcon from "../../canvas/icons/TableIcon.svelte";
  import PivotExpandLevelMenu from "./PivotExpandLevelMenu.svelte";
  import PivotTotalsMenu from "./PivotTotalsMenu.svelte";
  import type {
    PivotState,
    PivotTableMode,
    PivotTotalsRowPosition,
  } from "./types";

  // Settings of the whole table. Settings of one field live in its pill (see PivotPillMenu).
  let {
    pivotState,
    showPanels = $bindable(true),
    isFetching = false,
    setTableMode,
    setRowLimit,
    setShowTotals,
    setTotalsRowPosition,
    setExpandLevel,
    closedByBudget = false,
    fitToWidth,
    canFitToWidth = true,
    exportMenu,
  }: {
    pivotState: PivotState;
    showPanels?: boolean;
    isFetching?: boolean;
    setTableMode: (
      tableMode: PivotTableMode,
      rows: PivotChipData[],
      columns: PivotChipData[],
    ) => void;
    setRowLimit: (limit: number | undefined) => void;
    setShowTotals: (
      totals: Pick<PivotState, "showTotalsColumn" | "showTotalsRow"> &
        Pick<Partial<PivotState>, "totalsRowPosition">,
    ) => void;
    setTotalsRowPosition: (position: PivotTotalsRowPosition) => void;
    setExpandLevel: (level: number) => void;
    // Whether the expand level's row budget left loaded groups closed.
    closedByBudget?: boolean;
    fitToWidth: () => void;
    canFitToWidth?: boolean;
    exportMenu?: Snippet;
  } = $props();

  let splitColumns = $derived(splitPivotChips(pivotState.columns));
  let splitRows = $derived(splitPivotChips(pivotState.rows));
  let isFlat = $derived(pivotState.tableMode === "flat");
  let measuresOnRows = $derived(!isFlat && splitRows.measure.length > 0);
  let rowDimensionCount = $derived(
    isFlat ? splitColumns.dimension.length : splitRows.dimension.length,
  );
  let colDimensionCount = $derived(isFlat ? 0 : splitColumns.dimension.length);
  let measureCount = $derived(
    splitColumns.measure.length + splitRows.measure.length,
  );

  // A grand total across measures is meaningless, so measures on rows have no
  // totals row; their rows do get a totals column.
  let totalRowUnavailable = $derived(
    measuresOnRows
      ? m.dashboard_total_row_measures_on_rows()
      : rowDimensionCount > 0 && measureCount > 0
        ? undefined
        : isFlat
          ? m.dashboard_total_row_needs_fields_flat()
          : m.dashboard_total_row_needs_fields(),
  );
  let totalColumnUnavailable = $derived(
    isFlat
      ? m.dashboard_total_column_flat()
      : (measuresOnRows || rowDimensionCount > 0) &&
          colDimensionCount > 0 &&
          measureCount > 0
        ? undefined
        : m.dashboard_total_column_needs_fields(),
  );

  /**
   * Stores the nested rows when switching to `flat`
   * and restores them when switching back to `nest`.
   */
  function togglePivotType(newJoinState: PivotTableMode) {
    if (newJoinState === pivotState.tableMode) return;

    if (newJoinState === "flat") {
      // A flat table has no measure axis: measures on rows become columns, and
      // return to the rows when switching back
      lastNestState.set(pivotState.rows);
      setTableMode(
        "flat",
        [],
        flattenPivotChips(pivotState.rows, pivotState.columns),
      );
      return;
    }

    const lastRows = get(lastNestState);
    const updatedRows = lastRows ?? splitColumns.dimension;
    const rowIds = new Set(updatedRows.map((d) => d.id));

    setTableMode("nest", updatedRows, [
      ...(lastRows
        ? splitColumns.dimension.filter((d) => !rowIds.has(d.id))
        : []),
      ...splitColumns.measure.filter((m) => !rowIds.has(m.id)),
    ]);
  }

  function blurCurrentTarget(e: MouseEvent) {
    (e.currentTarget as HTMLButtonElement | null)?.blur();
  }
</script>

<!-- Clicks between the controls reach the table area behind, which clears the active cell. -->
<div class="pivot-toolbar">
  <Tooltip location="bottom" alignment="start" distance={8}>
    <Button
      square
      type="secondary"
      theme
      selected={showPanels}
      label={showPanels ? m.dashboard_hide_panels() : m.dashboard_show_panels()}
      onClick={(e) => {
        showPanels = !showPanels;
        blurCurrentTarget(e);
      }}
    >
      <PivotPanel size="18px" open={showPanels} colorClass="fill-theme-800" />
    </Button>
    <TooltipContent slot="tooltip-content">
      {showPanels ? m.dashboard_hide_panels() : m.dashboard_show_panels()}
    </TooltipContent>
  </Tooltip>

  <div
    class="flex h-6 shrink-0 overflow-hidden rounded-sm border border-gray-200 bg-input"
    role="group"
    aria-label={m.dashboard_table_mode()}
  >
    <Tooltip location="bottom" alignment="start" distance={8}>
      <button
        type="button"
        class={["pivot-mode-button", !isFlat && "selected"]}
        aria-pressed={!isFlat}
        aria-label={m.dashboard_pivot()}
        onclick={(e) => {
          togglePivotType("nest");
          blurCurrentTarget(e);
        }}
      >
        <Pivot size="16px" />
        <span class="mode-label">{m.dashboard_pivot()}</span>
      </button>
      <TooltipContent slot="tooltip-content">
        {!isFlat ? m.dashboard_currently_pivot() : m.dashboard_switch_pivot()}
      </TooltipContent>
    </Tooltip>
    <Tooltip location="bottom" alignment="start" distance={8}>
      <button
        type="button"
        class={[
          "pivot-mode-button border-l border-gray-200",
          isFlat && "selected",
        ]}
        aria-pressed={isFlat}
        aria-label={m.dashboard_flat()}
        onclick={(e) => {
          togglePivotType("flat");
          blurCurrentTarget(e);
        }}
      >
        <TableIcon size="16px" color="currentColor" />
        <span class="mode-label">{m.dashboard_flat()}</span>
      </button>
      <TooltipContent slot="tooltip-content">
        {isFlat ? m.dashboard_currently_flat() : m.dashboard_switch_flat()}
      </TooltipContent>
    </Tooltip>
  </div>

  <!-- A fixed slot, so the spinner never shifts the controls. -->
  <span class="flex size-[18px] shrink-0 items-center justify-center">
    {#if isFetching}
      <Spinner size="18px" status={EntityStatus.Running} />
    {/if}
  </span>

  <div class="ml-auto flex min-w-0 items-center gap-x-1 whitespace-nowrap">
    {#if !isFlat}
      <PivotExpandLevelMenu
        rows={splitRows.dimension}
        expandLevel={pivotState.expandLevel ?? 0}
        expanded={pivotState.expanded}
        rowLimit={pivotState.rowLimit}
        sorting={pivotState.sorting}
        hasMeasures={measureCount > 0}
        {closedByBudget}
        {setExpandLevel}
        {setRowLimit}
      />
    {/if}

    <PivotTotalsMenu
      showTotalsRow={pivotState.showTotalsRow}
      showTotalsColumn={pivotState.showTotalsColumn}
      totalsRowPosition={pivotState.totalsRowPosition ?? "top"}
      {totalRowUnavailable}
      {totalColumnUnavailable}
      {setShowTotals}
      {setTotalsRowPosition}
    />

    <Tooltip location="bottom" alignment="end" distance={8}>
      <Button
        type="toolbar"
        onClick={fitToWidth}
        disabled={!canFitToWidth}
        label={m.dashboard_fit_to_width()}
      >
        <UnfoldHorizontal size="16px" />
        <span class="fit-label">{m.dashboard_fit_to_width()}</span>
      </Button>
      <TooltipContent slot="tooltip-content" maxWidth="260px">
        {m.dashboard_fit_to_width_tooltip()}
      </TooltipContent>
    </Tooltip>

    {@render exportMenu?.()}
  </div>
</div>

<style lang="postcss">
  .pivot-toolbar {
    @apply flex w-full items-center gap-x-2 select-none pointer-events-none;
    /* The labels give way to icons as the toolbar narrows, whatever narrows it:
       the window, the sidebar, the panels or an embedding iframe. */
    container: pivot-toolbar / inline-size;
  }

  .pivot-toolbar > :global(*) {
    @apply pointer-events-auto;
  }

  .pivot-mode-button {
    @apply flex h-full min-w-[64px] items-center justify-center gap-x-1.5 px-2;
    @apply text-xs font-normal text-fg-secondary hover:bg-gray-600/15;
  }

  .pivot-mode-button.selected {
    @apply bg-gray-600/15;
  }

  @container pivot-toolbar (max-width: 760px) {
    .fit-label {
      @apply hidden;
    }
  }

  @container pivot-toolbar (max-width: 700px) {
    .pivot-toolbar :global(.totals-summary) {
      @apply hidden;
    }
  }

  @container pivot-toolbar (max-width: 640px) {
    .pivot-toolbar :global(.export-label) {
      @apply hidden;
    }
  }

  @container pivot-toolbar (max-width: 560px) {
    .mode-label {
      @apply hidden;
    }

    .pivot-mode-button {
      @apply min-w-0;
    }
  }

  @container pivot-toolbar (max-width: 480px) {
    .pivot-toolbar :global(.toolbar-label) {
      @apply hidden;
    }
  }
</style>
