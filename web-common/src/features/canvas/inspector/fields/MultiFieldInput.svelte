<script lang="ts">
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import type { BaseCanvasComponent } from "@rilldata/web-common/features/canvas/components/BaseCanvasComponent";
  import { getCanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
  import type { ColumnSettings } from "@rilldata/web-common/features/canvas/components/pivot/field-config";
  import type { PivotMeasureFormatting } from "@rilldata/web-common/features/dashboards/pivot/types";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { PlusIcon } from "lucide-svelte";
  import { useMetricFieldData } from "../selectors";
  import type { FieldType } from "../types";
  import { canvasEphemeralMeasureEditor } from "./ephemeral-editor-store";
  import FieldChips from "./FieldChips.svelte";
  import FieldSelectorDropdown from "./FieldSelectorDropdown.svelte";

  export let canvasName: string;
  export let metricName: string;
  export let label: string;
  export let id: string;
  export let selectedItems: string[] = [];
  export let types: FieldType[];
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;
  // Component owning the spec; when set (and the field accepts measures), the
  // selector offers creating and editing ephemeral measures.
  export let component: BaseCanvasComponent | undefined = undefined;
  export let onMultiSelect: (items: string[]) => void = () => {};
  // When set, the add menu ends with "Let viewers pick…" (see FieldControlRow).
  export let onLetViewersPick: (() => void) | undefined = undefined;
  // When provided, measure chips expose per-measure conditional formatting
  // controls in a dropdown on the chip.
  export let measureFormatting:
    | Record<string, PivotMeasureFormatting>
    | undefined = undefined;
  export let setMeasureFormatting:
    | ((measureName: string, fmt: PivotMeasureFormatting | null) => void)
    | undefined = undefined;
  // When provided, every chip exposes per-column settings (label, width,
  // wrap, alignment, number format) in a dropdown on the chip.
  export let columnSettings: ColumnSettings | undefined = undefined;
  // See ChipDragList: set when the chips are the fields viewers pick from. The `control` slot
  // then holds the control's row, between the label and the chips.
  export let shownAtStart: string[] | undefined = undefined;
  export let onToggleShown: ((item: string) => void) | undefined = undefined;

  const client = useRuntimeClient();

  let open = false;
  let searchValue = "";

  $: ephemeralEnabled = !!component && types.includes("measure");

  // Opens the editor mounted once at the inspector root (see ComponentsEditor).
  function openEphemeralEditor(editingDef: EphemeralMeasureDef | null) {
    if (!component) return;
    canvasEphemeralMeasureEditor.set({
      component,
      canvasName,
      metricName,
      editingDef,
      onCreated: (name) => onMultiSelect([...selectedItems, name]),
    });
  }

  $: ctx = getCanvasStore(canvasName, client.instanceId);
  $: fieldData = useMetricFieldData(
    ctx,
    metricName,
    types,
    undefined,
    "",
    undefined,
    ephemeralMeasures,
  );

  $: metricsViewStore =
    ctx.canvasEntity.metricsView.getMetricsViewFromName(metricName);
  $: lowerIsBetterMap = Object.fromEntries(
    ($metricsViewStore.metricsView?.measures ?? []).map((m) => [
      m.name as string,
      m.lowerIsBetter ?? false,
    ]),
  );
</script>

<div class="flex flex-col gap-y-2 pt-1">
  <FieldSelectorDropdown
    {canvasName}
    {metricName}
    {selectedItems}
    {types}
    {ephemeralMeasures}
    {onMultiSelect}
    {onLetViewersPick}
    onCreateEphemeral={ephemeralEnabled
      ? () => openEphemeralEditor(null)
      : undefined}
    onEditEphemeral={ephemeralEnabled
      ? (name) => {
          const def = ephemeralMeasures?.find((d) => d.name === name);
          if (def) openEphemeralEditor(def);
        }
      : undefined}
    bind:open
    bind:searchValue
  >
    <svelte:fragment slot="trigger">
      <DropdownMenu.Trigger>
        {#snippet child({ props })}
          <div {...props} class="flex justify-between gap-x-2">
            <InputLabel small {label} {id} />
            <button
              aria-label={`Add ${types.join(", ")} fields`}
              class="text-sm px-2 h-6"
            >
              <PlusIcon size="14px" />
            </button>
          </div>
        {/snippet}
      </DropdownMenu.Trigger>
    </svelte:fragment>
  </FieldSelectorDropdown>

  <slot name="control" />

  <FieldChips
    items={selectedItems}
    displayMap={$fieldData.displayMap}
    onUpdate={onMultiSelect}
    {measureFormatting}
    {setMeasureFormatting}
    {lowerIsBetterMap}
    {columnSettings}
    {shownAtStart}
    {onToggleShown}
  />
</div>
