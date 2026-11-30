<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ListTree } from "lucide-svelte";
  import { EXPAND_LEVEL_CHILD_LIMIT } from "./pivot-expand-level";
  import type { PivotChipData } from "./types";

  let {
    rows,
    expandLevel,
    setExpandLevel,
  }: {
    rows: PivotChipData[];
    expandLevel: number;
    setExpandLevel: (level: number) => void;
  } = $props();

  let open = $state(false);
  // Rows of the last dimension have nothing to open, so a level kept from a
  // deeper pivot stops at the last one.
  let level = $derived(Math.min(expandLevel, rows.length - 1));
  let expandedTo = $derived(
    level > 0
      ? m.dashboard_expanded_to({ dimension: rows[level].title })
      : undefined,
  );
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      <Tooltip location="bottom" alignment="start" distance={8} suppress={open}>
        <!-- The toolbar is tight, so an open level shows only its dimension;
             the tooltip and accessible name spell it out. -->
        <Button
          {...props}
          type="toolbar"
          selected={level > 0}
          label={expandedTo}
        >
          <ListTree size="16px" />
          <span class="max-w-32 truncate">
            {level > 0 ? rows[level].title : m.dashboard_expand_levels()}
          </span>
          <CaretDownIcon
            className="transition-transform {open && '-rotate-180'}"
            size="10px"
          />
        </Button>
        <TooltipContent slot="tooltip-content" maxWidth="260px">
          {expandedTo ??
            m.dashboard_expand_levels_tooltip({
              count: EXPAND_LEVEL_CHILD_LIMIT,
            })}
        </TooltipContent>
      </Tooltip>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="start" class="min-w-56">
    <DropdownMenu.RadioGroup value={String(level)}>
      <DropdownMenu.Label>
        {m.dashboard_expand_levels_heading()}
      </DropdownMenu.Label>
      {#each rows as row, i (row.id)}
        <!-- onSelect also fires for the checked level, which clears rows
             toggled by hand since it was picked. -->
        <DropdownMenu.RadioItem
          value={String(i)}
          onSelect={() => setExpandLevel(i)}
        >
          <div class="flex min-w-0 flex-col" style:padding-left="{i * 12}px">
            <span class="truncate">{row.title}</span>
            <span class="text-xs text-fg-secondary">
              {i === 0
                ? m.dashboard_collapse_all()
                : m.dashboard_expand_level_top_n({
                    count: EXPAND_LEVEL_CHILD_LIMIT,
                    dimension: rows[i - 1].title,
                  })}
            </span>
          </div>
        </DropdownMenu.RadioItem>
      {/each}
    </DropdownMenu.RadioGroup>
  </DropdownMenu.Content>
</DropdownMenu.Root>
