<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import ChevronRight from "@rilldata/web-common/components/icons/ChevronRight.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { DropdownMenu as DropdownMenuPrimitive } from "bits-ui";
  import { Check, ListTree } from "lucide-svelte";
  import type { ExpandedState } from "tanstack-table-8-svelte-5";
  import { PIVOT_ROW_LIMIT_OPTIONS } from "./pivot-constants";
  import { getDeepestExpandLevel } from "./pivot-expand-level";
  import type { PivotChipData } from "./types";

  // How far the row dimensions open, and how many rows each level lists.
  let {
    rows,
    expandLevel,
    expanded,
    nestedRowLimits,
    rowLimit,
    closedByBudget,
    setExpandLevel,
    setRowLimit,
  }: {
    // The row dimensions.
    rows: PivotChipData[];
    expandLevel: number;
    // Rows toggled by hand against the level.
    expanded: ExpandedState;
    // "Show more" limits of rows the level opened.
    nestedRowLimits: Record<string, number> | undefined;
    rowLimit: number | undefined;
    // Whether the row budget left loaded groups closed that the level would open.
    closedByBudget: boolean;
    setExpandLevel: (level: number) => void;
    setRowLimit: (limit: number | undefined) => void;
  } = $props();

  let open = $state(false);
  let limitOpen = $state(false);
  let limitTrigger = $state<HTMLElement | null>(null);
  let limitBox = $state<HTMLElement | null>(null);
  let limitList = $state<HTMLElement | null>(null);
  // Rows of the last dimension have nothing to open, so a level kept from a
  // deeper pivot stops at the last one; past MAX_EXPAND_LEVELS, rows open by hand.
  let deepest = $derived(getDeepestExpandLevel(rows.length));
  let level = $derived(Math.min(expandLevel, deepest));
  // Rows opened or closed by hand leave no level fully in effect.
  let custom = $derived(
    expanded === true || Object.keys(expanded ?? {}).length > 0,
  );
  // Picking a level clears hand toggles and "Show more" limits,
  // so the links stay available while either is set.
  let changed = $derived(
    custom || Object.keys(nestedRowLimits ?? {}).length > 0,
  );
  // The level the tree shows as open: hand toggles keep the level's,
  // except when every row is open by hand.
  let openLevel = $derived(expanded === true ? Infinity : level);

  // A level shows as its place in the tree: dimension names can be long.
  let label = $derived(
    custom
      ? m.dashboard_expand_custom()
      : level > 0
        ? m.dashboard_expanded_levels({ count: level + 1 })
        : m.dashboard_expand_levels(),
  );
  // The limit does nothing without row dimensions, so a kept one stays off the button.
  let limitLabel = $derived(
    rowLimit === undefined || !rows.length
      ? undefined
      : m.dashboard_row_limit_n({ count: rowLimit }),
  );

  // Drawn as links, like Show all and Hide all in the explore field pickers.
  const linkClass =
    "cursor-pointer select-none rounded-sm text-xs font-medium text-theme-500 outline-none hover:text-theme-600 hover:underline data-[highlighted]:text-theme-600 data-[highlighted]:underline data-[disabled]:cursor-default data-[disabled]:text-fg-muted data-[disabled]:no-underline";

  // Each level sits further in by the indent of nested rows in the table.
  const TREE_INDENT = 14;

  const rowLimitOptions = [
    ...PIVOT_ROW_LIMIT_OPTIONS.map((limit) => ({
      value: String(limit),
      label: String(limit),
    })),
    { value: "all", label: m.dashboard_all() },
  ];
  let limitValue = $derived(rowLimit === undefined ? "all" : String(rowLimit));

  function pickRowLimit(value: string) {
    // Close only the list, and put focus back on its row; bits-ui leaves it on the body.
    limitOpen = false;
    limitTrigger?.focus();
    // Setting the limit closes rows opened by hand, so picking the current one does nothing.
    if (value !== limitValue) {
      setRowLimit(value === "all" ? undefined : Number(value));
    }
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
    <!-- Links for the two ends, level 0 and the deepest level, then the rows each level lists.
         Each link stays available while rows toggled by hand or "Show more" differ from it.
         With one row dimension there is no level to open, so a note takes their place. -->
    <div class="flex items-center gap-x-4 px-2 py-0.5">
      {#if deepest > 0}
        <DropdownMenuPrimitive.Item
          class={linkClass}
          disabled={!changed && level === 0}
          onSelect={() => setExpandLevel(0)}
        >
          {m.dashboard_collapse_all()}
        </DropdownMenuPrimitive.Item>
        <DropdownMenuPrimitive.Item
          class={linkClass}
          disabled={!changed && level === deepest}
          onSelect={() => setExpandLevel(deepest)}
        >
          {m.dashboard_expand_all()}
        </DropdownMenuPrimitive.Item>
      {:else}
        <span class="text-xs text-fg-secondary">
          {m.dashboard_expand_needs_another_row_dimension()}
        </span>
      {/if}
      <!-- A submenu drawn as a select, so the menu's arrow keys reach it. -->
      <DropdownMenu.Sub bind:open={limitOpen}>
        <!-- Opens on click and closes on a second one, like a select:
             opening on hover would drop the list over the levels below. -->
        <DropdownMenuPrimitive.SubTrigger
          bind:ref={limitTrigger}
          class="group ml-auto flex cursor-pointer select-none items-center gap-x-2 rounded-sm text-xs text-fg-primary outline-none"
          onpointermove={(e) => {
            e.preventDefault();
            if (!limitOpen) e.currentTarget.focus();
          }}
          onclick={(e) => {
            if (!limitOpen) return;
            e.preventDefault();
            limitOpen = false;
          }}
        >
          {m.dashboard_row_limit()}
          <span
            bind:this={limitBox}
            class="flex h-6 w-20 items-center justify-between rounded-[2px] border bg-input px-2 group-data-[highlighted]:border-primary-400 group-data-[state=open]:border-primary-400"
          >
            {rowLimitOptions.find((option) => option.value === limitValue)
              ?.label}
            <CaretDownIcon
              className="transition-transform {limitOpen && '-rotate-180'}"
              size="10px"
            />
          </span>
        </DropdownMenuPrimitive.SubTrigger>
        <!-- Opens on the current value, like a select, however it opened;
             after bits-ui's own focus, which takes the first item from the keyboard. -->
        <DropdownMenu.SubContent
          customAnchor={limitBox}
          side="bottom"
          align="end"
          class="min-w-20"
          onOpenAutoFocus={(e: Event) => {
            e.preventDefault();
            requestAnimationFrame(() =>
              limitList
                ?.querySelector<HTMLElement>('[data-state="checked"]')
                ?.focus(),
            );
          }}
        >
          <DropdownMenuPrimitive.RadioGroup
            bind:ref={limitList}
            value={limitValue}
          >
            {#each rowLimitOptions as option (option.value)}
              <!-- Ticked like the levels above, rather than the shared radio item's dot. -->
              <DropdownMenuPrimitive.RadioItem
                value={option.value}
                closeOnSelect={false}
                class="flex cursor-pointer select-none items-center gap-x-2 rounded-sm px-2 py-1.5 text-xs text-fg-primary outline-none data-[highlighted]:bg-popover-accent data-[highlighted]:text-fg-accent"
                onSelect={() => pickRowLimit(option.value)}
              >
                {#snippet children({ checked })}
                  <span
                    class="flex h-3.5 w-3.5 flex-none items-center justify-center"
                  >
                    {#if checked}
                      <Check class="h-4 w-4 text-fg-primary" />
                    {/if}
                  </span>
                  {option.label}
                {/snippet}
              </DropdownMenuPrimitive.RadioItem>
            {/each}
          </DropdownMenuPrimitive.RadioGroup>
        </DropdownMenu.SubContent>
      </DropdownMenu.Sub>
    </div>
    {#if deepest > 1}
      <DropdownMenu.Separator />
      <DropdownMenu.Group>
        <DropdownMenu.Label>{m.dashboard_expand_to()}</DropdownMenu.Label>
        <!-- The levels, drawn as a tree; the first and last match the links.
             Picking the checked level again also clears rows toggled by hand
             and "Show more" limits since it was picked. -->
        {#each rows.slice(0, deepest + 1) as row, i (row.id)}
          <DropdownMenu.CheckboxItem
            class="group"
            checked={!custom && level === i}
            onSelect={() => setExpandLevel(i)}
          >
            <span
              class="flex min-w-0 items-center"
              style:padding-left="{i * TREE_INDENT}px"
            >
              <!-- The table's row chevron: turned down where the level opens the rows;
                   rows of the last dimension have nothing to open. -->
              <span
                class={[
                  "flex w-3.5 flex-none text-gray-400 transition-transform",
                  i < openLevel && "rotate-90",
                ]}
              >
                {#if i < rows.length - 1}
                  <ChevronRight size="14px" />
                {/if}
              </span>
              <!-- Greyed where the table doesn't show the dimension. -->
              <span
                class={[
                  "ml-1 truncate",
                  i > openLevel &&
                    "text-fg-muted group-data-[highlighted]:text-fg-accent",
                ]}
              >
                {row.title}
              </span>
            </span>
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.Group>
    {/if}
    {#if closedByBudget}
      <DropdownMenu.Separator />
      <p class="px-2 py-1.5 text-xs text-fg-secondary">
        {m.dashboard_expand_levels_closed_by_budget()}
      </p>
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>
