<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { DropdownMenu as DropdownMenuPrimitive } from "bits-ui";
  import { ListTree } from "lucide-svelte";
  import type { ExpandedState, SortingState } from "tanstack-table-8-svelte-5";
  import {
    PIVOT_ROW_HEADER_KEY,
    PIVOT_ROW_LIMIT_OPTIONS,
  } from "./pivot-constants";
  import PivotMenuSegments from "./PivotMenuSegments.svelte";
  import { PivotChipType, type PivotChipData } from "./types";

  // How far the row dimensions open, and how many rows each level lists.
  let {
    rows,
    expandLevel,
    expanded,
    rowLimit,
    sorting,
    hasMeasures,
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
    setExpandLevel: (level: number) => void;
    setRowLimit: (limit: number | undefined) => void;
  } = $props();

  let open = $state(false);
  // Rows of the last dimension have nothing to open, so a level kept from a
  // deeper pivot stops at the last one.
  let deepest = $derived(Math.max(rows.length - 1, 0));
  let level = $derived(Math.min(expandLevel, deepest));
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

  // Drawn as links, like Show all and Hide all in the explore field pickers.
  const linkClass =
    "cursor-pointer select-none rounded-sm text-xs font-medium text-theme-500 outline-none hover:text-theme-600 hover:underline data-[highlighted]:text-theme-600 data-[highlighted]:underline data-[disabled]:cursor-default data-[disabled]:text-fg-muted data-[disabled]:no-underline";

  const rowLimitOptions = [
    ...PIVOT_ROW_LIMIT_OPTIONS.map((limit) => ({
      value: String(limit),
      label: String(limit),
    })),
    { value: "all", label: m.dashboard_all() },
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
        suppress={open || rows.length > 0}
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
          {m.dashboard_expand_needs_row_dimension()}
        </TooltipContent>
      </Tooltip>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="end" class="w-80">
    {#if rows.length > 1}
      <!-- Links for the two ends: level 0 and the last row dimension.
           Each stays available while rows toggled by hand differ from it. -->
      <div class="flex items-center gap-x-4 px-2 py-1.5">
        <DropdownMenuPrimitive.Item
          class={linkClass}
          disabled={!custom && level === 0}
          onSelect={() => setExpandLevel(0)}
        >
          {m.dashboard_collapse_all()}
        </DropdownMenuPrimitive.Item>
        <DropdownMenuPrimitive.Item
          class={linkClass}
          disabled={!custom && level === deepest}
          onSelect={() => setExpandLevel(deepest)}
        >
          {m.dashboard_expand_all()}
        </DropdownMenuPrimitive.Item>
      </div>
      {#if rows.length > 2}
        <DropdownMenu.Separator />
        <DropdownMenu.Group>
          <DropdownMenu.Label>{m.dashboard_expand_to()}</DropdownMenu.Label>
          <!-- The levels between the two ends. Picking the checked level again also
               clears rows toggled by hand and "Show more" limits since it was picked. -->
          {#each rows.slice(1, -1) as row, i (row.id)}
            <DropdownMenu.CheckboxItem
              checked={!custom && level === i + 1}
              onSelect={() => setExpandLevel(i + 1)}
            >
              <span class="truncate">{row.title}</span>
            </DropdownMenu.CheckboxItem>
          {/each}
        </DropdownMenu.Group>
      {/if}
      <DropdownMenu.Separator />
    {/if}
    <PivotMenuSegments
      label={m.dashboard_row_limit()}
      value={rowLimit === undefined ? "all" : String(rowLimit)}
      options={rowLimitOptions}
      onChange={(value) =>
        setRowLimit(value === "all" ? undefined : Number(value))}
    />
  </DropdownMenu.Content>
</DropdownMenu.Root>
