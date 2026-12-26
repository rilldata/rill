<script context="module" lang="ts">
  import { Button } from "@rilldata/web-common/components/button";
  import Column from "@rilldata/web-common/components/icons/Column.svelte";
  import Row from "@rilldata/web-common/components/icons/Row.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { V1TimeGrain } from "@rilldata/web-common/runtime-client";
  import { PencilIcon, Trash2 } from "lucide-svelte";
  import { writable } from "svelte/store";
  import { getStateManagers } from "../state-managers/state-managers";
  import { metricsExplorerStore } from "../stores/dashboard-stores";
  import AddField from "./AddField.svelte";
  import PivotChip from "./PivotChip.svelte";
  import PivotPillMenu from "./PivotPillMenu.svelte";
  import PivotPortalItem from "./PivotPortalItem.svelte";
  import { insertPivotChipAt } from "./pivot-chip-utils";
  import { swapListener } from "./swapListener";
  import {
    type PivotChipData,
    PivotChipType,
    type PivotMeasureFormatting,
    type PivotSidebarTarget,
    type PivotTableMode,
    type PivotTimeColumnOrder,
  } from "./types";
  import {
    handleTimeChipClick,
    handleTimeChipDrop,
    isNewTimeChip,
    updateTimeChipGrain,
  } from "@rilldata/web-common/features/dashboards/pivot/time-pill-utils";
  import { timePillSelectors } from "./time-pill-store";

  export type Zone =
    | "rows"
    | "columns"
    | "Time"
    | "Measures"
    | "Dimensions"
    | "tags";

  // When a tag chip is being dragged the drop receivers do a bulk-add instead
  // of the per-chip splice path. The dimensions and measures arrays are
  // precomputed at drag-start so each receiver does not have to re-split.
  export type TagDragPayload = {
    tagName: string;
    dimensions: PivotChipData[];
    measures: PivotChipData[];
  };

  export type DragData = {
    source: Zone;
    width: number;
    chip: PivotChipData;
    tagPayload?: TagDragPayload;
  };

  export const dragDataStore = writable<null | DragData>(null);
  export const controllerStore = writable<AbortController | null>(null);
</script>

<script lang="ts">
  import type { Action } from "svelte/action";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  export let items: PivotChipData[] = [];
  export let placeholder: string | null = null;
  export let zone: Zone;
  export let tableMode: PivotTableMode = "nest";
  export let registerTarget:
    | Action<HTMLElement, PivotSidebarTarget>
    | undefined = undefined;
  export let onUpdate: (items: PivotChipData[]) => void = () => {};
  // When provided, measure chips in drop zones expose per-measure conditional
  // formatting controls in a dropdown on the chip.
  export let measureFormatting:
    | Record<string, PivotMeasureFormatting>
    | undefined = undefined;
  export let setMeasureFormatting:
    | ((measureName: string, fmt: PivotMeasureFormatting | null) => void)
    | undefined = undefined;
  export let lowerIsBetterMap: Record<string, boolean> = {};
  // ephemeral measures: marks their chips with an fx icon and
  // exposes edit/delete actions in the chip popover.
  export let ephemeralMeasureNames: Set<string> = new Set();
  export let onEditEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;
  export let onDeleteEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;
  // Moves every measure to the other zone, from a measure chip's menu.
  // Unset in a flat table, which has no rows.
  export let onMoveMeasures: (() => void) | undefined = undefined;
  // The order of the time columns, set from the time chips in the columns.
  export let timeColumnOrder: PivotTimeColumnOrder = "asc";
  export let setTimeColumnOrder:
    | ((order: PivotTimeColumnOrder) => void)
    | undefined = undefined;

  type FieldTarget = Extract<PivotSidebarTarget, { kind: "field" }>;

  const registerField: Action<
    HTMLElement,
    Pick<FieldTarget, "id" | "action">
  > = (node, field) => {
    if (zone === "Time" || zone === "Measures" || zone === "Dimensions") {
      const registration = registerTarget?.(node, {
        ...field,
        kind: "field",
        section: zone,
      });
      return { destroy: registration?.destroy };
    }
  };

  const isDropLocation = zone === "columns" || zone === "rows";
  const DRAG_START_THRESHOLD_PX = 4;

  const _ghostIndex = writable<number | null>(null);

  let swap = false;
  let container: HTMLDivElement;
  let offset = { x: 0, y: 0 };
  let dragStart = { left: 0, top: 0 };
  let pendingDrag: PendingDragState | null = null;
  let dragActive = false;

  const { exploreName } = getStateManagers();

  $: ghostIndex = $_ghostIndex;
  $: dragData = $dragDataStore;
  $: source = dragData?.source;
  $: dragChip = dragData?.chip;
  $: ghostWidth = dragData?.width;
  $: canMixTypes = zone === "columns" && tableMode === "flat";
  $: zoneStartedDrag = source === zone;
  $: lastDimensionIndex = items.findLastIndex(
    (i) => i.type !== PivotChipType.Measure,
  );

  // Both zones take every chip type. A measure dropped in the rows puts the
  // measures on rows: the store moves the whole measure axis there (see placePivotRows).
  $: isValidDropZone = isDropLocation && dragData;

  // Get available grains from the store
  const availableGrainsStore = timePillSelectors.getAvailableGrains("time");
  $: availableTimeGrains = $availableGrainsStore;

  type PendingDragState = {
    item: PivotChipData;
    index: number;
    width: number;
    left: number;
    top: number;
    offsetX: number;
    offsetY: number;
    startX: number;
    startY: number;
  };

  function handleMouseDown(e: MouseEvent, item: PivotChipData) {
    if (e.button !== 0) return;

    e.preventDefault();

    const dragItem = document.getElementById(item.id);
    if (!dragItem) return;

    const { width, left, top } = dragItem.getBoundingClientRect();

    const index = Number(dragItem.dataset.index);

    pendingDrag = {
      item,
      index,
      width,
      left,
      top,
      offsetX: e.clientX - left,
      offsetY: e.clientY - top,
      startX: e.clientX,
      startY: e.clientY,
    };

    window.addEventListener("mousemove", detectDragStart);
    window.addEventListener("mouseup", handleGlobalMouseUp, {
      once: true,
    });
  }

  function reset() {
    dragActive = false;
    swap = false;
    dragDataStore.set(null);
    _ghostIndex.set(null);
    pendingDrag = null;
    window.removeEventListener("mousemove", detectDragStart);
  }

  function handleDrop(e: MouseEvent) {
    if (zoneStartedDrag)
      $controllerStore?.abort("Drag cancelled - item dropped");

    // Holding CMD (mac) or Ctrl flips the tag drop from append to replace,
    // matching the click-side affordance on the tag row.
    const replace = e.metaKey || e.ctrlKey;

    if (isValidDropZone) {
      if (dragData?.tagPayload) {
        // Bulk-add path for tag drops. Skips ghost-index positioning since
        // we are inserting multiple chips, not a single one. Cross-zone
        // cleanup on replace happens in the auto-arrange zone or the click
        // affordances on the tag row — DragList only manages its own zone.
        const { dimensions, measures } = dragData.tagPayload;
        const newItems =
          zone === "rows" ? dimensions : [...dimensions, ...measures];
        if (newItems.length === 0) {
          // Pure-measure tag dropped on rows, for instance: nothing to do.
        } else if (replace) {
          onUpdate(newItems);
        } else {
          const existing = new Set(items.map((c) => c.id));
          const additions = newItems.filter((c) => !existing.has(c.id));
          if (additions.length > 0) onUpdate([...items, ...additions]);
        }
      } else if (dragChip && ghostIndex !== null) {
        let chipToAdd: PivotChipData | undefined = dragChip;

        if (isNewTimeChip(dragChip)) {
          const timeChipsInZone = items.filter(
            (chip) => chip.type === PivotChipType.Time,
          );

          chipToAdd = handleTimeChipDrop(
            ghostIndex,
            timeChipsInZone,
            availableTimeGrains,
          );
        }

        // Nothing to add when no time grain is available for the time chip.
        if (chipToAdd) {
          // `items` may still hold the dragged chip: the parent resets it from
          // the store whenever the explore state changes mid-drag. Move the
          // chip to the drop position instead of splicing in a second copy.
          items = insertPivotChipAt(items, chipToAdd, ghostIndex);
          onUpdate(items);
        }
      }
      swap = false;
    }
    reset();
  }

  function detectDragStart(e: MouseEvent) {
    if (!pendingDrag || dragActive) return;

    const movedBeyondThreshold =
      Math.abs(e.clientX - pendingDrag.startX) >= DRAG_START_THRESHOLD_PX ||
      Math.abs(e.clientY - pendingDrag.startY) >= DRAG_START_THRESHOLD_PX;

    if (!movedBeyondThreshold) return;

    beginDrag();
  }

  function beginDrag() {
    if (!pendingDrag) return;

    dragActive = true;
    window.removeEventListener("mousemove", detectDragStart);

    const { item, index, width, left, top, offsetX, offsetY } = pendingDrag;

    pendingDrag = null;

    dragStart = { left, top };
    offset = { x: offsetX, y: offsetY };
    _ghostIndex.set(index);

    if (isDropLocation) {
      swap = true;
      const temp = [...items];
      temp.splice(index, 1);
      items = temp;

      // Allow us to abort this update if the pill is dropped to the same location
      // This shouldn't be necessary after state management is updated
      const controller = new AbortController();

      controllerStore.set(controller);

      window.addEventListener(
        "mouseup",
        () => {
          onUpdate(temp);
        },
        {
          once: true,
          signal: controller.signal,
        },
      );
    }

    dragDataStore.set({
      chip: item,
      source: zone,
      width,
    });
  }

  function handleGlobalMouseUp() {
    window.removeEventListener("mousemove", detectDragStart);

    if (!dragActive) {
      pendingDrag = null;
      return;
    }

    reset();
  }

  function handleDragEnter() {
    if (!dragData) return;

    if (!isValidDropZone) return;

    const defaultIndex =
      dragChip?.type === PivotChipType.Measure
        ? items.length
        : lastDimensionIndex + 1;

    _ghostIndex.set(defaultIndex);
    swap = true;
  }

  function handleDragLeave() {
    if (!dragData) return;
    if (zone === "columns" || zone === "rows") {
      _ghostIndex.set(null);
    }

    swap = false;
  }

  function addField(item: PivotChipData, rows: boolean) {
    const itemToAdd =
      item.type === PivotChipType.Time
        ? handleTimeChipClick(availableTimeGrains)
        : item;
    // Nothing to add when no time grain is available for the time chip.
    if (!itemToAdd) return;
    metricsExplorerStore.addPivotField($exploreName, itemToAdd, rows);
  }

  // A time chip's id is its grain, so a time chip is keyed by its place among the time chips:
  // picking another grain keeps the pill, and its menu stays open.
  // The key is a number, which no field id can match.
  function pillKey(list: PivotChipData[], index: number) {
    if (list[index].type !== PivotChipType.Time) return list[index].id;
    return list
      .slice(0, index)
      .filter((chip) => chip.type === PivotChipType.Time).length;
  }

  function handleTimeGrainSelect(item: PivotChipData, timeGrain: V1TimeGrain) {
    const updatedItems = updateTimeChipGrain(items, item, timeGrain);
    items = updatedItems;
    onUpdate(updatedItems);
  }

  function removeItem(item: PivotChipData) {
    items = items.filter((i) => i.id !== item.id);
    onUpdate(items);
  }
</script>

<div
  role="presentation"
  class="dnd-zone group"
  class:valid={isValidDropZone}
  class:horizontal={isDropLocation}
  style:--ghost-width="{ghostWidth ?? 0}px"
  onmouseup={handleDrop}
  onmouseenter={handleDragEnter}
  onmouseleave={handleDragLeave}
  use:swapListener={{
    condition: isDropLocation && swap,
    ghostIndex: _ghostIndex,
    chipType: dragChip?.type,
    canMixTypes,
    orientation: "horizontal",
  }}
  bind:this={container}
  aria-label={m.dashboard_drag_list_zone({ zone })}
>
  {#each items as item, index (pillKey(items, index))}
    <div
      data-pivot-field={!isDropLocation ? item.id : undefined}
      class="item-wrapper gap-x-2"
      class:aligned={zone === "Time" ||
        zone === "Measures" ||
        zone === "Dimensions"}
    >
      {#if index === ghostIndex}
        <span
          class="ghost"
          class:rounded={dragChip?.type !== PivotChipType.Measure}
        ></span>
      {/if}

      <div
        id={item.id}
        data-type={item.type === PivotChipType.Measure
          ? "measure"
          : "dimension"}
        data-index={index}
        class="drag-item w-full max-w-fit truncate"
        class:hidden={dragChip?.id === item.id && zoneStartedDrag}
        class:rounded-full={item.type !== PivotChipType.Measure}
      >
        {#if isDropLocation}
          <PivotPillMenu
            {item}
            zone={zone === "rows" ? "rows" : "columns"}
            onmousedown={(e) => handleMouseDown(e, item)}
            onRemove={() => removeItem(item)}
            onMoveMeasures={item.type === PivotChipType.Measure
              ? onMoveMeasures
              : undefined}
            timeGrains={availableTimeGrains}
            onTimeGrainSelect={(timeGrain) =>
              handleTimeGrainSelect(item, timeGrain)}
            timeColumnOrder={zone === "columns" && tableMode === "nest"
              ? timeColumnOrder
              : undefined}
            {setTimeColumnOrder}
            fmt={measureFormatting?.[item.id]}
            lowerIsBetter={lowerIsBetterMap[item.id] ?? false}
            onFormatChange={setMeasureFormatting
              ? (fmt) => setMeasureFormatting?.(item.id, fmt)
              : undefined}
            ephemeral={ephemeralMeasureNames.has(item.id)}
            onEditEphemeral={onEditEphemeralMeasure
              ? () => onEditEphemeralMeasure?.(item.id)
              : undefined}
            onDeleteEphemeral={onDeleteEphemeralMeasure
              ? () => onDeleteEphemeralMeasure?.(item.id)
              : undefined}
          />
        {:else}
          <PivotChip
            {item}
            registerButton={(node) => {
              const registration = registerField(node, { id: item.id });
              return { destroy: registration?.destroy };
            }}
            grab
            onmousedown={(e) => handleMouseDown(e, item)}
          >
            <svelte:fragment slot="body">
              {#if ephemeralMeasureNames.has(item.id)}
                <span class="text-[10px] font-semibold italic">ƒx</span>
              {/if}
            </svelte:fragment>
          </PivotChip>
        {/if}
      </div>

      {#if zone !== "rows" && zone !== "columns"}
        <div class="icons">
          {#if zone === "Measures" && ephemeralMeasureNames.has(item.id)}
            {#if onEditEphemeralMeasure}
              <Tooltip distance={8} location="top" alignment="start">
                <button
                  class="icon-wrapper"
                  use:registerField={{ id: item.id, action: "edit" }}
                  onclick={() => onEditEphemeralMeasure?.(item.id)}
                  aria-label={m.dashboard_pivot_ephemeral_edit_title()}
                  type="button"
                >
                  <PencilIcon size="14px" />
                </button>
                <TooltipContent slot="tooltip-content">
                  {m.dashboard_pivot_ephemeral_edit_title()}
                </TooltipContent>
              </Tooltip>
            {/if}
            {#if onDeleteEphemeralMeasure}
              <Tooltip distance={8} location="top" alignment="start">
                <button
                  class="icon-wrapper"
                  use:registerField={{ id: item.id, action: "delete" }}
                  onclick={() => onDeleteEphemeralMeasure?.(item.id)}
                  aria-label={m.common_delete()}
                  type="button"
                >
                  <Trash2 size="14px" />
                </button>
                <TooltipContent slot="tooltip-content">
                  {m.common_delete()}
                </TooltipContent>
              </Tooltip>
            {/if}
          {/if}
          {#if (zone === "Time" || zone === "Dimensions" || zone === "Measures") && tableMode === "nest"}
            <Tooltip distance={8} location="top" alignment="start">
              <button
                class="icon-wrapper"
                data-pivot-placement="rows"
                use:registerField={{ id: item.id, action: "rows" }}
                onclick={() => addField(item, true)}
                aria-label={m.dashboard_add_row()}
                type="button"
              >
                <Row size="16px" />
              </button>
              <TooltipContent slot="tooltip-content"
                >{m.dashboard_add_to_rows()}</TooltipContent
              >
            </Tooltip>
          {/if}

          <Tooltip distance={8} location="top" alignment="start">
            <button
              class="icon-wrapper"
              data-pivot-placement="columns"
              use:registerField={{ id: item.id, action: "columns" }}
              onclick={() => addField(item, false)}
              aria-label={m.dashboard_add_column()}
              type="button"
            >
              <Column size="16px" />
            </button>
            <TooltipContent slot="tooltip-content">
              {m.dashboard_add_to_columns()}
            </TooltipContent>
          </Tooltip>
        </div>
      {/if}
    </div>
  {:else}
    {#if ghostIndex === null}
      <p>{placeholder}</p>
    {/if}
  {/each}

  {#if ghostIndex === items.length}
    <span class="ghost" class:rounded={dragChip?.type !== PivotChipType.Measure}
    ></span>
  {/if}

  {#if zone === "columns" || zone === "rows"}
    <AddField {zone} />
    {#if items.length}
      <Button
        type="text"
        onClick={() => {
          onUpdate([]);
        }}
      >
        {m.dashboard_clear()}
      </Button>
    {/if}
  {/if}
</div>

{#if dragChip && zoneStartedDrag}
  <PivotPortalItem
    {offset}
    item={dragChip}
    position={dragStart}
    removable={isDropLocation}
    onRelease={() => dragDataStore.set(null)}
  />
{/if}

<style lang="postcss">
  .ghost {
    @apply bg-gray-100 border rounded-sm pointer-events-none;
    height: 26px;
    width: var(--ghost-width);
  }

  .dnd-zone {
    @apply w-full max-w-full rounded-sm;
    @apply flex flex-col;
    @apply gap-y-2 py-0  text-fg-secondary;
  }

  .horizontal {
    @apply flex flex-row flex-wrap bg-input w-full p-1 px-2 gap-x-2 h-fit;
    @apply items-center;
    @apply border;
    /* Cap the drop zone at ~3 chip rows so a large number of chips scrolls
       within the zone instead of pushing the pivot table out of view. */
    @apply overflow-y-auto;
    max-height: 88px;
  }

  .valid {
    @apply border-blue-400;
  }

  .valid:hover {
    @apply bg-surface-subtle;
  }

  .rounded {
    @apply rounded-full;
  }

  .item-wrapper {
    @apply flex items-center;
  }

  .item-wrapper.aligned {
    @apply justify-between w-full;
  }

  .icons {
    @apply gap-x-2 hidden transition-opacity duration-200;
  }

  .item-wrapper:hover .icons,
  .item-wrapper:focus-within .icons {
    @apply flex;
  }

  .item-wrapper.aligned .drag-item :global(.chip:has(> button:focus-visible)) {
    @apply ring-1 ring-inset ring-primary-400;
  }

  .item-wrapper.aligned .drag-item :global(.chip > button:focus-visible) {
    @apply outline-none;
  }

  .icon-wrapper {
    @apply inline-flex items-center justify-center cursor-pointer rounded-sm p-0.5;
  }

  .icon-wrapper:focus-visible {
    @apply outline-none ring-1 ring-primary-400;
  }
</style>
