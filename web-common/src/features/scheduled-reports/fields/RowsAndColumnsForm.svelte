<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types.ts";
  import FieldList from "@rilldata/web-common/features/scheduled-reports/fields/FieldList.svelte";
  import { getFieldsForExplore } from "@rilldata/web-common/features/scheduled-reports/fields/selectors.ts";
  import type { ReportValues } from "@rilldata/web-common/features/scheduled-reports/utils.ts";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import type { ValidationErrors } from "sveltekit-superforms";

  export let rows: string[];
  export let columns: string[];
  export let columnErrors: ValidationErrors<ReportValues>["columns"];
  export let exploreName: string;
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;

  const runtimeClient = useRuntimeClient();

  $: selectedFields = new Set([...rows, ...columns]);

  $: fieldsForExplore = getFieldsForExplore(
    runtimeClient,
    exploreName,
    ephemeralMeasures,
  );
  $: ({ displayMap, allowedRows, allowedColumns } = $fieldsForExplore ?? {});

  // Keep these below the store reads above: Svelte orders `$:` statements by
  // the variables they assign, and a `$store` read doesn't count, so a
  // statement reading `displayMap` above them would run before the store is set.
  // Measures are one axis of the pivot: once a measure is in one zone, the other zone takes none.
  $: measuresInRows = rows.some((r) => displayMap?.[r]?.type === "measure");
  $: measuresInColumns = columns.some(
    (c) => displayMap?.[c]?.type === "measure",
  );
  $: allowedRowFields =
    allowedRows?.filter(
      (r) =>
        !selectedFields.has(r) &&
        !(measuresInColumns && displayMap[r]?.type === "measure"),
    ) ?? [];
  $: allowedColumnFields =
    allowedColumns?.filter(
      (c) =>
        !selectedFields.has(c) &&
        !(measuresInRows && displayMap[c]?.type === "measure"),
    ) ?? [];

  $: hasSomeRow = rows.length > 0;
  // If there are some rows then we need force measures last.
  // So we need to disable drag drop and sort existing columns.
  $: disableColumnDragDrop = hasSomeRow;
  $: if (hasSomeRow) sortColumnsMeasuresLast();

  $: hasColumnErrors = Boolean(columnErrors?._errors?.length);

  // Measures are the innermost level of the pivot, after the dimensions: in
  // the rows always, and in the columns once there are rows.
  function withMeasuresLast(fields: string[]) {
    const isMeasure = (field: string) => displayMap[field]?.type === "measure";
    return [
      ...fields.filter((field) => !isMeasure(field)),
      ...fields.filter(isMeasure),
    ];
  }

  function sortColumnsMeasuresLast() {
    columns = withMeasuresLast(columns);
  }

  function handleColumnUpdate(newColumns: string[]) {
    columns = newColumns;
    if (hasSomeRow) sortColumnsMeasuresLast();
  }
</script>

{#if displayMap}
  <FieldList
    bind:fields={rows}
    allowedFields={allowedRowFields}
    {displayMap}
    label={m.report_form_rows()}
    onUpdate={(newRows) => (rows = withMeasuresLast(newRows))}
  >
    <div slot="empty-fields" class="text-fg-secondary">
      {m.report_form_no_rows_selected()}
    </div>
  </FieldList>

  <FieldList
    bind:fields={columns}
    allowedFields={allowedColumnFields}
    {displayMap}
    label={m.report_form_columns()}
    disableDragDrop={disableColumnDragDrop}
    onUpdate={handleColumnUpdate}
  >
    <div
      slot="empty-fields"
      class={hasColumnErrors ? "text-red-600" : "text-fg-secondary"}
    >
      <!-- With the measures in the rows, the pivot needs no column. -->
      {measuresInRows
        ? m.report_form_no_columns_selected()
        : m.report_form_must_select_one_column()}
    </div>
  </FieldList>
{/if}
