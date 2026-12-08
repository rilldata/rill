<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { Sigma } from "lucide-svelte";
  import type { PivotState, PivotTotalsRowPosition } from "./types";

  // The grand totals of the table: a totals row at the top or the bottom, and a totals column.
  let {
    showTotalsRow,
    showTotalsColumn,
    totalsRowPosition,
    // Why a totals row or column is unavailable; undefined when it is available.
    totalRowUnavailable,
    totalColumnUnavailable,
    setShowTotals,
    setTotalsRowPosition,
  }: {
    showTotalsRow: boolean;
    showTotalsColumn: boolean;
    totalsRowPosition: PivotTotalsRowPosition;
    totalRowUnavailable: string | undefined;
    totalColumnUnavailable: string | undefined;
    setShowTotals: (
      totals: Pick<PivotState, "showTotalsColumn" | "showTotalsRow">,
    ) => void;
    setTotalsRowPosition: (position: PivotTotalsRowPosition) => void;
  } = $props();

  let open = $state(false);
  let totalRow = $derived(!totalRowUnavailable && showTotalsRow);
  let totalColumn = $derived(!totalColumnUnavailable && showTotalsColumn);
  let summary = $derived(
    [
      totalRow && m.dashboard_totals_summary_row(),
      totalColumn && m.dashboard_totals_summary_column(),
    ]
      .filter(Boolean)
      .join(", ") || m.dashboard_totals_off(),
  );

  const positionOptions: { value: PivotTotalsRowPosition; label: string }[] = [
    { value: "top", label: m.dashboard_totals_row_position_top() },
    { value: "bottom", label: m.dashboard_totals_row_position_bottom() },
  ];
</script>

{#snippet totalItem(
  label: string,
  checked: boolean,
  unavailable: string | undefined,
  onCheckedChange: (checked: boolean) => void,
)}
  <!-- Stays open, so turning the totals row on shows its position below. -->
  <DropdownMenu.CheckboxItem
    {checked}
    disabled={!!unavailable}
    closeOnSelect={false}
    {onCheckedChange}
  >
    <div class="flex min-w-0 flex-col">
      <span>{label}</span>
      {#if unavailable}
        <span class="text-fg-secondary">{unavailable}</span>
      {/if}
    </div>
  </DropdownMenu.CheckboxItem>
{/snippet}

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      <Button {...props} type="toolbar" label={m.dashboard_totals()}>
        <Sigma size="14px" />
        <span class="toolbar-label">{m.dashboard_totals()}</span>
        <span class="totals-summary text-fg-muted">{summary}</span>
        <CaretDownIcon
          className="transition-transform {open && '-rotate-180'}"
          size="10px"
        />
      </Button>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="end" class="min-w-52 max-w-72">
    {@render totalItem(
      m.dashboard_total_row(),
      totalRow,
      totalRowUnavailable,
      (checked) => setShowTotals({ showTotalsRow: checked, showTotalsColumn }),
    )}
    {@render totalItem(
      m.dashboard_total_column(),
      totalColumn,
      totalColumnUnavailable,
      (checked) => setShowTotals({ showTotalsRow, showTotalsColumn: checked }),
    )}
    {#if totalRow}
      <DropdownMenu.Separator />
      <DropdownMenu.Group>
        <DropdownMenu.Label>
          {m.dashboard_totals_row_position()}
        </DropdownMenu.Label>
        {#each positionOptions as option (option.value)}
          <DropdownMenu.CheckboxItem
            checked={option.value === totalsRowPosition}
            onSelect={() => setTotalsRowPosition(option.value)}
          >
            {option.label}
          </DropdownMenu.CheckboxItem>
        {/each}
      </DropdownMenu.Group>
    {/if}
  </DropdownMenu.Content>
</DropdownMenu.Root>
