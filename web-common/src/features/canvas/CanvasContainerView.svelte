<script lang="ts">
  import type { BaseCanvasComponent } from "./components/BaseCanvasComponent";
  import LevelControls from "./controls/LevelControls.svelte";
  import ItemWrapper from "./ItemWrapper.svelte";
  import RowWrapper from "./RowWrapper.svelte";
  import StaticRowsBlock from "./StaticRowsBlock.svelte";
  import type { CanvasEntity } from "./stores/canvas-entity";
  import type { RowsBlock } from "./stores/layout-blocks";

  // A container outside the editor: its viewer controls above its rows. With `frame`, a border
  // around both shows viewers which widgets the controls change; without it, the rows read like
  // free rows.
  let {
    container,
    components,
    maxWidth,
    canvasEntity,
    navigationEnabled = true,
    activeComponentId = null,
  }: {
    container: RowsBlock;
    components: Map<string, BaseCanvasComponent>;
    maxWidth: number;
    canvasEntity: CanvasEntity;
    navigationEnabled?: boolean;
    activeComponentId?: string | null;
  } = $props();
</script>

{#snippet rows()}
  <StaticRowsBlock
    block={container}
    {components}
    {maxWidth}
    {navigationEnabled}
    {activeComponentId}
    idPrefix={`${container.name}-`}
  />
{/snippet}

{#if container.frame}
  <RowWrapper
    gridTemplate="12fr"
    zIndex={1}
    {maxWidth}
    id={`container-row-${container.name}`}
  >
    <ItemWrapper fitContent zIndex={0}>
      <div class="container-frame">
        <LevelControls {canvasEntity} scope={[container.name]} />
        {@render rows()}
      </div>
    </ItemWrapper>
  </RowWrapper>
{:else}
  <LevelControls {canvasEntity} scope={[container.name]} {maxWidth} />
  {@render rows()}
{/if}

<style lang="postcss">
  /* The same boundary a tab group has (see CanvasTabGroupView). */
  .container-frame {
    @apply pointer-events-auto relative flex w-full min-w-0 flex-col items-center gap-y-2.5;
    @apply rounded-md border border-gray-200 bg-surface-subtle/40 px-3 py-2;
  }
</style>
