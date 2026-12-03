<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ListTree } from "lucide-svelte";
  import type { SortingState } from "tanstack-table-8-svelte-5";
  import { PIVOT_ROW_HEADER_KEY } from "./pivot-constants";
  import { getExpandLevelRowLimit } from "./pivot-expand-level";
  import { PivotChipType, type PivotChipData } from "./types";

  let {
    rows,
    expandLevel,
    rowLimit,
    sorting,
    hasMeasures,
    measureRows,
    closedByBudget,
    setExpandLevel,
  }: {
    rows: PivotChipData[];
    expandLevel: number;
    rowLimit: number | undefined;
    sorting: SortingState;
    hasMeasures: boolean;
    // The rows each value of the last row dimension lists: one per measure on rows.
    measureRows: number;
    // Whether the row budget left loaded groups closed that the level would open.
    closedByBudget: boolean;
    setExpandLevel: (level: number) => void;
  } = $props();

  let open = $state(false);
  // Rows of the last dimension have nothing to open, so a level kept from a
  // deeper pivot stops at the last one.
  let level = $derived(Math.min(expandLevel, rows.length - 1));
  // The children each row lists when the level opens down to rows[index].
  function count(index: number) {
    const last = index === rows.length - 1;
    return getExpandLevelRowLimit({ rowLimit }, last ? 1 + measureRows : 1);
  }

  // Whether the rows a level opens are the largest ones.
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
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      <Tooltip location="bottom" alignment="start" distance={8} suppress={open}>
        <Button {...props} type="toolbar">
          <ListTree size="16px" />
          {m.dashboard_expand_levels()}
          <CaretDownIcon
            className="transition-transform {open && '-rotate-180'}"
            size="10px"
          />
        </Button>
        <TooltipContent slot="tooltip-content" maxWidth="260px">
          {closedByBudget
            ? m.dashboard_expand_levels_closed_by_budget()
            : m.dashboard_expand_levels_tooltip()}
        </TooltipContent>
      </Tooltip>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="start" class="min-w-56 max-w-80">
    {#each rows.slice(1) as row, i (row.id)}
      <!-- Picking the checked level again also clears rows toggled by hand
           and "Show more" limits since it was picked. -->
      <DropdownMenu.CheckboxItem
        checked={level === i + 1}
        onSelect={() => setExpandLevel(i + 1)}
      >
        <div class="flex min-w-0 flex-col">
          <span class="truncate">
            {m.dashboard_expand_to({ dimension: row.title })}
          </span>
          <span class="truncate text-fg-secondary">
            {listsTopRows(row)
              ? m.dashboard_expand_level_top_n({
                  count: count(i + 1),
                  dimension: rows[i].title,
                })
              : m.dashboard_expand_level_first_n({
                  count: count(i + 1),
                  dimension: rows[i].title,
                })}
          </span>
        </div>
      </DropdownMenu.CheckboxItem>
    {/each}
    {#if closedByBudget}
      <DropdownMenu.Separator />
      <p class="px-2 py-1.5 text-xs text-fg-secondary">
        {m.dashboard_expand_levels_closed_by_budget()}
      </p>
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>
