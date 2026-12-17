<script lang="ts">
  import ComponentError from "@rilldata/web-common/features/components/ComponentError.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import CanvasComponent from "./CanvasComponent.svelte";
  import ItemWrapper from "./ItemWrapper.svelte";
  import RowWrapper from "./RowWrapper.svelte";
  import {
    DEFAULT_ROW_HEIGHT,
    isRowHeightSet,
    normalizeSizeArray,
  } from "./layout-util";
  import type { Row } from "./stores/row";
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";

  export let row: Row;
  export let zIndex = 1;
  export let maxWidth: number;
  export let rowIndex: number;
  export let components: Map<string, BaseCanvasComponent>;
  export let heightUnit: string = "px";
  export let navigationEnabled: boolean = true;
  export let activeComponentId: string | null = null;
  // When false, components render eagerly without lazy-load (PDF export).
  export let lazy: boolean = true;
  export let idPrefix: string = "";
  // Set when the row renders inside a tab (see CanvasPdfExportTab).
  export let tabGroupName: string | undefined = undefined;
  export let tabName: string | undefined = undefined;
  // Renders the row and its item wrappers without the widgets: an empty stand-in that takes
  // the row's size (see TabPanels).
  export let placeholder = false;

  $: ({ height, items: _itemIds, widths: itemWidths } = row);

  $: widths = normalizeSizeArray($itemWidths);

  $: itemIds = $_itemIds;

  $: id = `canvas-row-${idPrefix}${rowIndex}`;
</script>

<RowWrapper
  {zIndex}
  {maxWidth}
  height={$height ?? DEFAULT_ROW_HEIGHT}
  {heightUnit}
  {id}
  {tabGroupName}
  {tabName}
  gridTemplate={widths.map((w) => `${w}fr`).join(" ")}
>
  {#each itemIds as id, columnIndex (columnIndex)}
    {@const component = components.get(id)}
    <ItemWrapper
      type={component?.type}
      zIndex={4 - columnIndex}
      rowHasHeight={isRowHeightSet($height)}
    >
      {#if placeholder}
        <!-- The wrapper alone gives the item its size, without the room for a title (see
             ItemWrapper). A titled widget in a short row is taller once its tab is opened. -->
      {:else if component}
        <CanvasComponent
          {component}
          {navigationEnabled}
          {lazy}
          active={activeComponentId === id}
        />
      {:else}
        <ComponentError error={m.canvas_no_valid_component({ id })} />
      {/if}
    </ItemWrapper>
  {/each}
</RowWrapper>
