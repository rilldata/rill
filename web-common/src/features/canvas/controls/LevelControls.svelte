<script lang="ts">
  import { controlsForScope } from "./controls";
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import type { ControlLevelRef } from "./control-edit";
  import ChangedControls from "./ChangedControls.svelte";
  import ControlBar from "./ControlBar.svelte";
  import AddControlButton from "./editor/AddControlButton.svelte";

  // The viewer controls declared on a container or a tab, which is identified by its scope:
  // [name] for a container and [tab group, tab] for a tab.
  let {
    canvasEntity,
    scope,
    maxWidth = undefined,
    add = undefined,
  }: {
    canvasEntity: CanvasEntity;
    scope: string[];
    // Set to center the bar like a canvas row.
    maxWidth?: number;
    // In the editor: the level the add button after the bar adds a control to. A level
    // without controls offers it in its menu instead.
    add?: ControlLevelRef;
  } = $props();

  let enabled = $derived(canvasEntity.controls.enabled);
  let all = $derived(canvasEntity.controls.all);
  let controls = $derived(controlsForScope($all, scope));
  let changed = $derived(canvasEntity.controls.changed);
  let changedKeys = $derived(
    controls
      .filter((c) => $changed.some((d) => d.urlKey === c.urlKey))
      .map((c) => c.urlKey),
  );
</script>

{#if $enabled && controls.length}
  <div
    class="level-controls"
    style:max-width={maxWidth ? `${maxWidth}px` : undefined}
  >
    <!-- In the editor, the header of a container or tab group is a drag handle: pressing one of
         its controls doesn't start dragging the block, and the click still selects it. -->
    <div
      class="bar"
      role="presentation"
      onmousedown={(e) => e.stopPropagation()}
    >
      <ControlBar {controls} {canvasEntity} />
    </div>
    {#if add}
      <AddControlButton canvas={canvasEntity} level={add} />
    {/if}
    {#if changedKeys.length}
      <ChangedControls
        onReset={() => canvasEntity.controls.reset(changedKeys)}
      />
    {/if}
  </div>
{/if}

<style lang="postcss">
  /* The bar wraps where it runs out of room: first the reset link drops to its own line, then
     the controls wrap inside the bar. min-w-0 lets it get narrower than its controls where it
     shares a line, as in the editor's container header. */
  .level-controls {
    @apply pointer-events-auto flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-2 py-1;
  }

  .bar {
    flex: 1 1 auto;
    min-width: 0;
  }
</style>
