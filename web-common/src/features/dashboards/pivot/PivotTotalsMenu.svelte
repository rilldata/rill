<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { Sigma } from "lucide-svelte";
  import PivotMenuSegments from "./PivotMenuSegments.svelte";
  import type { PivotState, PivotTotalsRowPosition } from "./types";

  type TotalRow = "off" | PivotTotalsRowPosition;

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
    // A position given with the totals places the totals row in the same update.
    setShowTotals: (
      totals: Pick<PivotState, "showTotalsColumn" | "showTotalsRow"> &
        Pick<Partial<PivotState>, "totalsRowPosition">,
    ) => void;
    setTotalsRowPosition: (position: PivotTotalsRowPosition) => void;
  } = $props();

  let open = $state(false);
  let totalRow: TotalRow = $derived(
    totalRowUnavailable || !showTotalsRow ? "off" : totalsRowPosition,
  );
  let totalColumn = $derived(
    !totalColumnUnavailable && showTotalsColumn ? "on" : "off",
  );
  let summary = $derived(
    [
      totalRow !== "off" && m.dashboard_totals_summary_row(),
      totalColumn === "on" && m.dashboard_totals_summary_column(),
    ]
      .filter(Boolean)
      .join(", ") || m.dashboard_totals_off(),
  );

  const totalRowOptions: { value: TotalRow; label: string }[] = [
    { value: "off", label: m.dashboard_totals_off() },
    { value: "top", label: m.dashboard_totals_row_position_top() },
    { value: "bottom", label: m.dashboard_totals_row_position_bottom() },
  ];
  const totalColumnOptions: { value: "off" | "on"; label: string }[] = [
    { value: "off", label: m.dashboard_totals_off() },
    { value: "on", label: m.dashboard_totals_on() },
  ];

  function setTotalRow(value: TotalRow) {
    if (value === "off") {
      setShowTotals({ showTotalsRow: false, showTotalsColumn });
      return;
    }
    if (showTotalsRow) {
      setTotalsRowPosition(value);
    } else {
      setShowTotals({
        showTotalsRow: true,
        showTotalsColumn,
        totalsRowPosition: value,
      });
    }
  }
</script>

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

  <DropdownMenu.Content align="end" class="w-64">
    <PivotMenuSegments
      label={m.dashboard_total_row()}
      value={totalRow}
      options={totalRowOptions}
      disabled={!!totalRowUnavailable}
      reason={totalRowUnavailable}
      onChange={(value) => setTotalRow(value as TotalRow)}
    />
    <PivotMenuSegments
      label={m.dashboard_total_column()}
      value={totalColumn}
      options={totalColumnOptions}
      disabled={!!totalColumnUnavailable}
      reason={totalColumnUnavailable}
      onChange={(value) =>
        setShowTotals({ showTotalsRow, showTotalsColumn: value === "on" })}
    />
  </DropdownMenu.Content>
</DropdownMenu.Root>
