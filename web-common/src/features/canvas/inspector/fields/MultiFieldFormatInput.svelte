<script lang="ts">
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import {
    conditionalFormatSpecToMeasureFormatting,
    type PivotCanvasComponent,
    type PivotSpec,
    type TableSpec,
  } from "@rilldata/web-common/features/canvas/components/pivot";
  import {
    fieldConfigs,
    fieldNames,
    mergeFieldList,
    type ColumnSettings,
    type PivotFieldEntry,
    type PivotFieldListKey,
  } from "@rilldata/web-common/features/canvas/components/pivot/field-config";
  import type { PivotMeasureFormatting } from "@rilldata/web-common/features/dashboards/pivot/types";
  import {
    readPropertyControl,
    setPickedFields,
    type PropertyInput,
  } from "../../controls/control-edit";
  import { applyCanvasEdit } from "../BlockEditor.svelte";
  import FieldControlRow from "../FieldControlRow.svelte";
  import type { AllKeys, FieldType } from "../types";
  import MultiFieldInput from "./MultiFieldInput.svelte";

  export let component: PivotCanvasComponent;
  export let canvasName: string;
  export let metricName: string;
  export let label: string;
  // The spec key holding the selected fields ("columns", "measures",
  // "row_dimensions" or "col_dimensions").
  export let id: string;
  // Entries are field names or objects carrying per-column overrides.
  export let selectedItems: PivotFieldEntry[] = [];
  export let types: FieldType[];
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;
  // The property behind the list, if viewers can pick its fields, and whether they do.
  // When they do, the chips are the fields on offer, each with a toggle for showing at the
  // start: the chips carry settings per column, so they stay instead of moving into a popover.
  export let property: PropertyInput | null = null;
  export let controlled = false;
  export let onLetViewersPick: (() => void) | undefined = undefined;

  $: ({ parsedContent } = component.parent);
  $: itemPath = component.pathInYAML.slice(0, -1);
  $: shown = fieldNames(selectedItems);
  $: control =
    controlled && property
      ? readPropertyControl($parsedContent, itemPath, property.target)
      : null;
  $: options = control
    ? Array.isArray(control.control.options)
      ? control.control.options.map(String)
      : []
    : undefined;

  function setPicked(nextOptions: string[], nextShown: string[]) {
    const { fileArtifact } = component.parent;
    if (!fileArtifact || !property) return;
    const target = property;
    void applyCanvasEdit(fileArtifact, true, (doc) =>
      setPickedFields(doc, itemPath, target, nextOptions, nextShown),
    );
  }

  // From the add menu or the chips. A field that is added shows at the start, and when the
  // last field that shows is removed, the first one left shows instead.
  function updateOptions(items: string[]) {
    if (!options || !items.length) return;
    const added = items.filter((item) => !options.includes(item));
    const kept = shown.filter((item) => items.includes(item));
    const nextShown = [...kept, ...added];
    setPicked(items, nextShown.length ? nextShown : [items[0]]);
  }

  function toggleShown(item: string) {
    if (!options) return;
    const next = shown.includes(item)
      ? shown.filter((field) => field !== item)
      : [...shown, item];
    if (next.length) setPicked(options, next);
  }

  $: spec = component.specStore;
  $: listKey = id as PivotFieldListKey;
  $: measureFormatting = conditionalFormatSpecToMeasureFormatting(
    $spec.conditional_format,
  );
  $: columnSettings = {
    listKey,
    configs: fieldConfigs($spec),
    adhocNames: new Set(
      ($spec.adhoc_measures ?? []).map((measure) => measure.name),
    ),
    onChange: (name, patch) => component.setFieldConfig(listKey, name, patch),
  } satisfies ColumnSettings;
</script>

<MultiFieldInput
  {canvasName}
  {metricName}
  {label}
  {id}
  selectedItems={options ?? shown}
  {types}
  {ephemeralMeasures}
  {component}
  onLetViewersPick={options ? undefined : onLetViewersPick}
  shownAtStart={options ? shown : undefined}
  onToggleShown={toggleShown}
  onMultiSelect={(items) => {
    if (options) {
      updateOptions(items);
      return;
    }
    void component.updateProperty(
      id as AllKeys<PivotSpec | TableSpec>,
      // Surviving entries keep their objects, so overrides follow reorders.
      mergeFieldList(selectedItems, items),
    );
  }}
  {measureFormatting}
  setMeasureFormatting={(
    measureName: string,
    fmt: PivotMeasureFormatting | null,
  ) => component.setMeasureFormatting(measureName, fmt)}
  {columnSettings}
>
  <svelte:fragment slot="control">
    {#if options && property}
      <FieldControlRow
        {component}
        {property}
        metricsView={metricName}
        {ephemeralMeasures}
        fieldsInline
      />
    {/if}
  </svelte:fragment>
</MultiFieldInput>
