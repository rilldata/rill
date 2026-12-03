<script lang="ts">
  import { Chip } from "@rilldata/web-common/components/chip";
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Search from "@rilldata/web-common/components/search/Search.svelte";
  import type { BaseCanvasComponent } from "@rilldata/web-common/features/canvas/components/BaseCanvasComponent";
  import { getCanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
  import CreateEphemeralMeasureButton from "@rilldata/web-common/features/dashboards/ephemeral-measures/CreateEphemeralMeasureButton.svelte";
  import { ephemeralMeasuresFirst } from "@rilldata/web-common/features/dashboards/ephemeral-measures/measure-mapping";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { MetricsViewSpecDimensionType } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { PencilIcon } from "lucide-svelte";
  import { useMetricFieldData } from "../selectors";
  import { canvasEphemeralMeasureEditor } from "./ephemeral-editor-store";
  import LetViewersPickItem from "./LetViewersPickItem.svelte";

  const client = useRuntimeClient();

  export let metricName: string;
  export let label: string | undefined = undefined;
  export let id: string;
  export let selectedItem: string | undefined = undefined;
  export let type: "measure" | "dimension";
  export let includeTime = false;
  // Restricts a dimension picker to time fields: the special "Time" item (see includeTime)
  // and time-typed dimensions. Used by the time_dimension param of custom viz components.
  export let timeFieldsOnly = false;
  export let canvasName: string;
  export let searchableItems: string[] | undefined = undefined;
  export let excludedValues: string[] | undefined = undefined;
  export let ephemeralMeasures: EphemeralMeasureDef[] | undefined = undefined;
  // Component owning the spec; when set (and this is a measure field), the
  // selector offers creating and editing ephemeral measures.
  export let component: BaseCanvasComponent | undefined = undefined;
  export let isRemovable = false;
  export let geoOnly = false;
  export let onSelect: (item: string, displayName: string) => void = () => {};
  export let onRemove: () => void = () => {};
  // When set, the menu ends with "Let viewers pick…" (see FieldControlRow).
  export let onLetViewersPick: (() => void) | undefined = undefined;

  let open = false;
  let searchValue = "";

  $: ephemeralEnabled = !!component && type === "measure";

  // Opens the editor mounted once at the inspector root (see ComponentsEditor).
  function openEphemeralEditor(editingDef: EphemeralMeasureDef | null) {
    if (!component) return;
    open = false;
    canvasEphemeralMeasureEditor.set({
      component,
      canvasName,
      metricName,
      editingDef,
      onCreated: (name, displayName) => onSelect(name, displayName || name),
    });
  }

  $: ephemeralDefsByName = new Map(
    (ephemeralMeasures ?? []).map((def) => [def.name, def]),
  );

  $: ctx = getCanvasStore(canvasName, client.instanceId);
  $: ({ getTimeDimensionForMetricView } = ctx.canvasEntity.metricsView);

  $: timeDimension = getTimeDimensionForMetricView(metricName);

  $: isTimeSelected = $timeDimension && selectedItem === $timeDimension;
  $: metricsViewQuery =
    ctx.canvasEntity.metricsView.getMetricsViewFromName(metricName);
  $: nonTimeDimensions = timeFieldsOnly
    ? ($metricsViewQuery.metricsView?.dimensions ?? [])
        .filter(
          (d) => d.type !== MetricsViewSpecDimensionType.DIMENSION_TYPE_TIME,
        )
        .map((d) => d.name || (d.column as string))
    : [];
  $: effectiveExcludedValues = [
    ...(excludedValues ?? []),
    ...(type === "dimension" && !includeTime && $timeDimension
      ? [$timeDimension]
      : []),
    ...nonTimeDimensions,
  ];
  $: fieldData = useMetricFieldData(
    ctx,
    metricName,
    [type],
    searchableItems,
    searchValue,
    effectiveExcludedValues,
    type === "measure" ? ephemeralMeasures : undefined,
    geoOnly,
  );
  // Ephemeral measures first, newest first, like in the other measure pickers.
  $: items = ephemeralMeasuresFirst(
    $fieldData.filteredItems,
    (item) => item,
    ephemeralDefsByName.keys(),
  );
</script>

<div class="flex flex-col gap-y-2 pt-1">
  <div class="flex items-center gap-x-2">
    {#if label}
      <InputLabel small {label} {id} />
    {/if}
  </div>

  <DropdownMenu.Root bind:open>
    <DropdownMenu.Trigger>
      {#snippet child({ props })}
        <Chip
          {...props}
          fullWidth
          caret
          removable={isRemovable && !!selectedItem}
          {onRemove}
          type={isTimeSelected ? "time" : type}
        >
          <span
            class="font-bold truncate inline-flex items-center gap-x-1"
            class:text-fg-tertiary={!selectedItem}
            slot="body"
          >
            {#if isTimeSelected}
              {m.canvas_field_time()}
            {:else if selectedItem}
              {$fieldData.displayMap[selectedItem]?.label || selectedItem}
              {#if ephemeralDefsByName.has(selectedItem)}
                <span class="flex-none text-[10px] font-semibold italic">
                  ƒx
                </span>
              {/if}
            {:else}
              {m.canvas_field_choose_field()}
            {/if}
          </span>
        </Chip>
      {/snippet}
    </DropdownMenu.Trigger>

    <DropdownMenu.Content class="p-0" sameWidth>
      <!-- Wraps so the create action's full-width note can sit below the search. -->
      <div class="flex flex-wrap items-center gap-2 p-3 pb-1">
        <div class="flex-1 min-w-[140px]">
          <Search bind:value={searchValue} autofocus={false} />
        </div>
        {#if ephemeralEnabled}
          <CreateEphemeralMeasureButton
            count={ephemeralDefsByName.size}
            onCreate={() => openEphemeralEditor(null)}
          />
        {/if}
      </div>
      <div class="max-h-64 overflow-y-auto pb-2">
        {#if type == "dimension" && includeTime && $timeDimension}
          <DropdownMenu.Item
            class="pl-8 mx-1"
            onclick={() => {
              onSelect($timeDimension, m.canvas_field_time());
              open = false;
            }}
          >
            {m.canvas_field_time()}
          </DropdownMenu.Item>
          <DropdownMenu.Separator />
        {/if}
        {#each items as item (item)}
          {#if item !== selectedItem}
            {@const ephemeralDef = ephemeralDefsByName.get(item)}
            <DropdownMenu.Item
              class="pl-8 mx-1"
              onclick={() => {
                onSelect(item, $fieldData.displayMap[item]?.label || item);
                open = false;
              }}
            >
              <slot {item}>
                <span
                  class="inline-flex w-full items-center gap-x-1"
                  title={ephemeralDef?.expression}
                >
                  {$fieldData.displayMap[item]?.label || item}
                  {#if ephemeralDef}
                    <span class="text-[10px] font-semibold italic">ƒx</span>
                    {#if ephemeralEnabled}
                      <button
                        class="ml-auto flex-none text-fg-secondary hover:text-fg-primary"
                        type="button"
                        aria-label={m.dashboard_pivot_ephemeral_edit_title()}
                        onpointerdown={(e) => e.stopPropagation()}
                        onpointerup={(e) => e.stopPropagation()}
                        onclick={(e) => {
                          e.stopPropagation();
                          openEphemeralEditor(ephemeralDef);
                        }}
                      >
                        <PencilIcon size="12px" />
                      </button>
                    {/if}
                  {/if}
                </span>
              </slot>
            </DropdownMenu.Item>
          {/if}
        {:else}
          {#if searchValue}
            <div class="text-fg-disabled text-center p-2 w-full">
              {m.canvas_field_no_results()}
            </div>
          {/if}
        {/each}
      </div>
      {#if onLetViewersPick}
        <LetViewersPickItem
          onSelect={() => {
            open = false;
            onLetViewersPick?.();
          }}
        />
      {/if}
    </DropdownMenu.Content>
  </DropdownMenu.Root>
</div>
