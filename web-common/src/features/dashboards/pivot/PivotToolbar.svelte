<script context="module" lang="ts">
  export const lastNestState = writable<PivotChipData[] | null>(null);
</script>

<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import Checkbox from "@rilldata/web-common/components/forms/Checkbox.svelte";
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import Column from "@rilldata/web-common/components/icons/Column.svelte";
  import PivotPanel from "@rilldata/web-common/components/icons/PivotPanel.svelte";
  import Row from "@rilldata/web-common/components/icons/Row.svelte";
  import {
    PIVOT_ROW_LIMIT_OPTIONS,
    pivotTimeColumnOrderOptions,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
  import {
    flattenPivotChips,
    splitPivotChips,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils.ts";
  import Spinner from "@rilldata/web-common/features/entity-management/Spinner.svelte";
  import { EntityStatus } from "@rilldata/web-common/features/entity-management/types";
  import { UnfoldHorizontal } from "lucide-svelte";
  import { writable } from "svelte/store";
  import Collapse from "../../../components/icons/Collapse.svelte";
  import Pivot from "../../../components/icons/Pivot.svelte";
  import Tooltip from "../../../components/tooltip/Tooltip.svelte";
  import TooltipContent from "../../../components/tooltip/TooltipContent.svelte";
  import TableIcon from "../../canvas/icons/TableIcon.svelte";
  import PivotExpandLevelMenu from "./PivotExpandLevelMenu.svelte";
  import {
    PivotChipType,
    type PivotChipData,
    type PivotState,
    type PivotTableMode,
    type PivotTimeColumnOrder,
    type PivotTotalsRowPosition,
  } from "./types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let pivotState: PivotState;
  export let showPanels = true;
  export let isFetching = false;
  export let setTableMode: (
    tableMode: PivotTableMode,
    rows: PivotChipData[],
    columns: PivotChipData[],
  ) => void;
  export let setRowLimit: (limit: number | undefined) => void;
  export let setShowTotals: (
    totals: Pick<PivotState, "showTotalsColumn" | "showTotalsRow">,
  ) => void;
  export let setTotalsRowPosition: (position: PivotTotalsRowPosition) => void;
  export let setExpandLevel: (level: number) => void;
  // Whether the expand level's row budget left loaded groups closed.
  export let closedByBudget = false;
  // Moves the measures between the columns and the rows (see pivot-row-levels.ts).
  export let setMeasuresOnRows: (onRows: boolean) => void = () => {};
  export let collapseAll: () => void;
  export let setTimeColumnOrder: (order: PivotTimeColumnOrder) => void;
  export let fitToWidth: () => void;
  export let canFitToWidth = true;

  $: ({
    rows,
    columns,
    tableMode,
    expanded,
    expandLevel = 0,
    sorting,
    rowLimit,
    showTotalsColumn,
    showTotalsRow,
    totalsRowPosition = "top",
    timeColumnOrder = "asc",
  } = pivotState);
  $: splitColumns = splitPivotChips(columns);
  $: splitRows = splitPivotChips(rows);
  $: isFlat = tableMode === "flat";
  $: measuresOnRows = !isFlat && splitRows.measure.length > 0;
  $: rowDimensionCount = isFlat
    ? splitColumns.dimension.length
    : splitRows.dimension.length;
  $: colDimensionCount = isFlat ? 0 : splitColumns.dimension.length;
  $: measureCount = splitColumns.measure.length + splitRows.measure.length;
  // A grand total across measures is meaningless, so measures on rows have no
  // totals row; their rows do get a totals column.
  $: canShowTotalRow =
    !measuresOnRows && rowDimensionCount > 0 && measureCount > 0;
  // The order applies to every time dimension pivoted into columns.
  $: hasTimeColumns =
    !isFlat &&
    splitColumns.dimension.some((chip) => chip.type === PivotChipType.Time);
  $: canShowTotalColumn =
    !isFlat &&
    (measuresOnRows || rowDimensionCount > 0) &&
    colDimensionCount > 0 &&
    measureCount > 0;

  // Row limit options - uses shared constants to ensure sync with URL validation
  const rowLimitOptions: { value: string; label: string }[] = [
    ...PIVOT_ROW_LIMIT_OPTIONS.map((limit) => ({
      value: limit.toString(),
      label: limit.toString(),
    })),
    { value: "all", label: m.dashboard_all() },
  ];

  // Convert rowLimit to string for Select component binding
  $: rowLimitValue = rowLimit === undefined ? "all" : rowLimit.toString();

  const totalsRowPositionOptions: {
    value: PivotTotalsRowPosition;
    label: string;
  }[] = [
    { value: "top", label: m.dashboard_totals_row_position_top() },
    { value: "bottom", label: m.dashboard_totals_row_position_bottom() },
  ];

  const timeColumnOrderOptions = pivotTimeColumnOrderOptions();

  function handleRowLimitChange(value: string) {
    if (value === "all") {
      setRowLimit(undefined);
    } else {
      const limit = parseInt(value, 10);
      setRowLimit(limit);
    }
  }

  /**
   * This method stores the previous nest state and passes it to
   * dashboard store when toggling back from `flat` to `nest`
   */
  function togglePivotType(newJoinState: PivotTableMode) {
    if (newJoinState === tableMode) return;

    if (newJoinState === "flat") {
      // A flat table has no measure axis: measures on rows become columns, and
      // return to the rows when switching back
      lastNestState.set(rows);
      setTableMode("flat", [], flattenPivotChips(rows, columns));
      return;
    }

    // Handle nest state
    const updatedRows = $lastNestState ?? splitColumns.dimension;
    const rowIds = new Set(updatedRows.map((d) => d.id));

    setTableMode("nest", updatedRows, [
      ...($lastNestState
        ? splitColumns.dimension.filter((d) => !rowIds.has(d.id))
        : []),
      ...splitColumns.measure.filter((m) => !rowIds.has(m.id)),
    ]);
  }

  function blurCurrentTarget(e: MouseEvent) {
    (e.currentTarget as HTMLButtonElement | null)?.blur();
  }
</script>

<div class="flex items-center gap-x-4 select-none pointer-events-none">
  <Tooltip location="bottom" alignment="start" distance={8}>
    <Button
      square
      type="secondary"
      theme
      selected={showPanels}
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

  <!-- Controls wrap to a second line rather than squeeze their labels or run off the edge. -->
  <div
    class="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-1 whitespace-nowrap"
  >
    <div
      class="flex h-6 shrink-0 overflow-hidden rounded-sm border border-gray-200 bg-input pointer-events-auto"
      role="group"
      aria-label={m.dashboard_table_mode()}
    >
      <Tooltip location="bottom" alignment="start" distance={8}>
        <button
          type="button"
          class="pivot-mode-button"
          class:selected={!isFlat}
          aria-pressed={!isFlat}
          onclick={(e) => {
            togglePivotType("nest");
            blurCurrentTarget(e);
          }}
        >
          <Pivot size="16px" />
          <span>{m.dashboard_pivot()}</span>
        </button>
        <TooltipContent slot="tooltip-content">
          {!isFlat ? m.dashboard_currently_pivot() : m.dashboard_switch_pivot()}
        </TooltipContent>
      </Tooltip>
      <Tooltip location="bottom" alignment="start" distance={8}>
        <button
          type="button"
          class="pivot-mode-button border-l border-gray-200"
          class:selected={isFlat}
          aria-pressed={isFlat}
          onclick={(e) => {
            togglePivotType("flat");
            blurCurrentTarget(e);
          }}
        >
          <TableIcon size="16px" color="currentColor" />
          <span>{m.dashboard_flat()}</span>
        </button>
        <TooltipContent slot="tooltip-content">
          {isFlat ? m.dashboard_currently_flat() : m.dashboard_switch_flat()}
        </TooltipContent>
      </Tooltip>
    </div>

    {#if !isFlat && measureCount > 0}
      <div class="flex items-center gap-x-2 pointer-events-auto">
        <span class="text-fg-secondary pl-2">{m.dashboard_measures_on()}</span>
        <div
          class="flex h-6 overflow-hidden rounded-sm border border-gray-200 bg-input"
          role="group"
          aria-label={m.dashboard_measures_on()}
        >
          <Tooltip location="bottom" alignment="start" distance={8}>
            <button
              type="button"
              class="pivot-mode-button"
              class:selected={!measuresOnRows}
              aria-pressed={!measuresOnRows}
              onclick={(e) => {
                setMeasuresOnRows(false);
                blurCurrentTarget(e);
              }}
            >
              <Column size="16px" />
              <span>{m.dashboard_columns()}</span>
            </button>
            <TooltipContent slot="tooltip-content">
              {m.dashboard_measures_on_columns_tooltip()}
            </TooltipContent>
          </Tooltip>
          <Tooltip location="bottom" alignment="start" distance={8}>
            <button
              type="button"
              class="pivot-mode-button border-l border-gray-200"
              class:selected={measuresOnRows}
              aria-pressed={measuresOnRows}
              onclick={(e) => {
                setMeasuresOnRows(true);
                blurCurrentTarget(e);
              }}
            >
              <Row size="16px" />
              <span>{m.dashboard_rows()}</span>
            </button>
            <TooltipContent slot="tooltip-content">
              {m.dashboard_measures_on_rows_tooltip()}
            </TooltipContent>
          </Tooltip>
        </div>
      </div>
    {/if}

    {#if !isFlat && rowDimensionCount > 1}
      <PivotExpandLevelMenu
        rows={splitRows.dimension}
        {expandLevel}
        {rowLimit}
        {sorting}
        hasMeasures={measureCount > 0}
        measureRows={measuresOnRows ? splitRows.measure.length : 0}
        {closedByBudget}
        {setExpandLevel}
      />
    {/if}

    <Button
      type="toolbar"
      onClick={collapseAll}
      disabled={!expandLevel && Object.keys(expanded).length === 0}
    >
      <Collapse size="16px" />
      {m.dashboard_collapse_all()}
    </Button>

    <Tooltip location="bottom" alignment="start" distance={8}>
      <Button type="toolbar" onClick={fitToWidth} disabled={!canFitToWidth}>
        <UnfoldHorizontal size="16px" />
        {m.dashboard_fit_to_width()}
      </Button>
      <TooltipContent slot="tooltip-content" maxWidth="260px">
        {m.dashboard_fit_to_width_tooltip()}
      </TooltipContent>
    </Tooltip>

    {#if !isFlat}
      <div class="flex items-center gap-x-2 pointer-events-auto">
        <Tooltip location="bottom" alignment="start" distance={8}>
          <span class="text-fg-secondary pl-2">{m.dashboard_row_limit()}</span>
          <TooltipContent slot="tooltip-content">
            {m.dashboard_row_limit_tooltip()}
          </TooltipContent>
        </Tooltip>
        <Select
          id="pivot-row-limit"
          value={rowLimitValue}
          options={rowLimitOptions}
          onChange={handleRowLimitChange}
          size="sm"
          width={80}
          placeholder={m.dashboard_row_limit()}
        />
      </div>
    {/if}

    {#if hasTimeColumns}
      <div class="flex items-center gap-x-2 pointer-events-auto">
        <span class="text-fg-secondary pl-2">{m.dashboard_time_columns()}</span>
        <Select
          id="pivot-time-column-order"
          ariaLabel={m.dashboard_time_columns()}
          value={timeColumnOrder}
          options={timeColumnOrderOptions}
          onChange={(value) =>
            setTimeColumnOrder(value as PivotTimeColumnOrder)}
          size="sm"
          width={112}
        />
      </div>
    {/if}

    {#if canShowTotalRow || canShowTotalColumn}
      <div class="flex items-center gap-x-3 pl-2 pointer-events-auto">
        {#if canShowTotalRow}
          <Checkbox
            id="pivot-show-total-row"
            checked={showTotalsRow}
            onCheckedChange={(checked) => {
              setShowTotals({
                showTotalsColumn,
                showTotalsRow: Boolean(checked),
              });
            }}
            label={m.dashboard_total_row()}
            labelClass="text-xs leading-snug font-normal text-fg-secondary"
          />
          {#if showTotalsRow}
            <Select
              id="pivot-totals-row-position"
              ariaLabel={m.dashboard_totals_row_position()}
              value={totalsRowPosition}
              options={totalsRowPositionOptions}
              onChange={(value) =>
                setTotalsRowPosition(value as PivotTotalsRowPosition)}
              size="sm"
              width={88}
            />
          {/if}
        {/if}
        {#if canShowTotalColumn}
          <Checkbox
            id="pivot-show-total-column"
            checked={showTotalsColumn}
            onCheckedChange={(checked) => {
              setShowTotals({
                showTotalsColumn: Boolean(checked),
                showTotalsRow,
              });
            }}
            label={m.dashboard_total_column()}
            labelClass="text-xs leading-snug font-normal text-fg-secondary"
          />
        {/if}
      </div>
    {/if}

    <slot name="export-menu" />

    {#if isFetching}
      <Spinner size="18px" status={EntityStatus.Running} />
    {/if}
  </div>
</div>

<style lang="postcss">
  .pivot-mode-button {
    @apply flex h-full min-w-[64px] items-center justify-center gap-x-1.5 px-2;
    @apply text-xs font-normal text-fg-secondary hover:bg-gray-600/15;
  }

  .pivot-mode-button.selected {
    @apply bg-gray-600/15;
  }
</style>
