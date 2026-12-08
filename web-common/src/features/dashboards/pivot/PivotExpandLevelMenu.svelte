<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ListTree } from "lucide-svelte";
  import type { ExpandedState, SortingState } from "tanstack-table-8-svelte-5";
  import {
    PIVOT_ROW_HEADER_KEY,
    PIVOT_ROW_LIMIT_OPTIONS,
  } from "./pivot-constants";
  import { PivotChipType, type PivotChipData } from "./types";

  // How far the row dimensions open, and how many rows each level lists.
  let {
    rows,
    expandLevel,
    expanded,
    rowLimit,
    sorting,
    hasMeasures,
    closedByBudget,
    setExpandLevel,
    setRowLimit,
  }: {
    // The row dimensions.
    rows: PivotChipData[];
    expandLevel: number;
    // Rows toggled by hand against the level.
    expanded: ExpandedState;
    rowLimit: number | undefined;
    sorting: SortingState;
    hasMeasures: boolean;
    // Whether the row budget left loaded groups closed that the level would open.
    closedByBudget: boolean;
    setExpandLevel: (level: number) => void;
    setRowLimit: (limit: number | undefined) => void;
  } = $props();

  let open = $state(false);
  // Rows of the last dimension have nothing to open, so a level kept from a
  // deeper pivot stops at the last one.
  let level = $derived(Math.min(expandLevel, Math.max(rows.length - 1, 0)));
  // Rows opened or closed by hand leave no level fully in effect.
  let custom = $derived(
    expanded === true || Object.keys(expanded ?? {}).length > 0,
  );

  let label = $derived(
    custom
      ? m.dashboard_expand_custom()
      : level > 0
        ? m.dashboard_expanded_to({ dimension: rows[level].title })
        : m.dashboard_expand_levels(),
  );
  let limitLabel = $derived(
    rowLimit === undefined || !rows.length
      ? undefined
      : listsTopRows(rows[0])
        ? m.dashboard_row_limit_top_n({ count: rowLimit })
        : m.dashboard_row_limit_first_n({ count: rowLimit }),
  );

  const rowLimitOptions: { value: number | undefined; label: string }[] = [
    ...PIVOT_ROW_LIMIT_OPTIONS.map((limit) => ({
      value: limit,
      label: String(limit),
    })),
    { value: undefined, label: m.dashboard_all() },
  ];

  // Whether the rows of the dimension are the largest ones.
  // Unsorted, nested rows are ordered by the first measure, largest first,
  // except time, which runs oldest first.
  function listsTopRows(dimension: PivotChipData) {
    const sort = sorting[0];
    if (!sort) return hasMeasures && dimension.type !== PivotChipType.Time;
    // The row header column sorts by name; with measures on rows it has its own id.
    const header = rows[0];
    const sortsByHeader =
      sort.id === PIVOT_ROW_HEADER_KEY ||
      sort.id === header?.id ||
      sort.id.endsWith(`_rill_${header?.id}`);
    return sort.desc && !sortsByHeader;
  }
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger disabled={!rows.length}>
    {#snippet child({ props })}
      <Tooltip
        location="bottom"
        alignment="end"
        distance={8}
        suppress={open || (rows.length > 0 && !closedByBudget)}
      >
        <!-- The only control whose label grows, so it is the one that truncates. -->
        <Button
          {...props}
          type="toolbar"
          class="!min-w-0 !shrink"
          disabled={!rows.length}
          label={limitLabel ? `${label} · ${limitLabel}` : label}
        >
          <ListTree size="16px" class="shrink-0" />
          <span class="toolbar-label max-w-48 truncate">{label}</span>
          {#if limitLabel}
            <span class="toolbar-label shrink-0 text-fg-muted">
              · {limitLabel}
            </span>
          {/if}
          <CaretDownIcon
            className="shrink-0 transition-transform {open && '-rotate-180'}"
            size="10px"
          />
        </Button>
        <TooltipContent slot="tooltip-content" maxWidth="260px">
          {rows.length
            ? m.dashboard_expand_levels_closed_by_budget()
            : m.dashboard_expand_needs_row_dimension()}
        </TooltipContent>
      </Tooltip>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="end" class="min-w-56 max-w-80">
    {#if rows.length > 1}
      <DropdownMenu.Group>
        <DropdownMenu.Label
          >{m.dashboard_expand_open_rows_to()}</DropdownMenu.Label
        >
        <!-- Level 0 collapses every row. Picking the checked level again also
             clears rows toggled by hand and "Show more" limits since it was picked. -->
        {#each rows as row, i (row.id)}
          <DropdownMenu.CheckboxItem
            checked={!custom && level === i}
            onSelect={() => setExpandLevel(i)}
          >
            <span class="truncate">
              {i === 0
                ? m.dashboard_expand_level_only({ dimension: row.title })
                : m.dashboard_expand_to({ dimension: row.title })}
            </span>
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.Group>
      {#if closedByBudget}
        <p class="px-2 py-1.5 text-xs text-fg-secondary">
          {m.dashboard_expand_levels_closed_by_budget()}
        </p>
      {/if}
      <DropdownMenu.Separator />
    {/if}
    <DropdownMenu.Sub>
      <DropdownMenu.SubTrigger class="gap-x-2">
        <span class="flex flex-1 justify-between gap-x-4">
          {m.dashboard_row_limit()}
          <span class="text-fg-secondary">{rowLimit ?? m.dashboard_all()}</span>
        </span>
      </DropdownMenu.SubTrigger>
      <DropdownMenu.SubContent class="min-w-24">
        {#each rowLimitOptions as option (option.label)}
          <DropdownMenu.CheckboxItem
            checked={option.value === rowLimit}
            onSelect={() => setRowLimit(option.value)}
          >
            {option.label}
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.SubContent>
    </DropdownMenu.Sub>
  </DropdownMenu.Content>
</DropdownMenu.Root>
