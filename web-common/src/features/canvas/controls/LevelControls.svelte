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
    <div class="bar">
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
  /* min-w-0 lets the bar get narrower than its controls where it shares a line, as in the
     editor's container header, so the controls fold instead of running past the edge. */
  .level-controls {
    @apply pointer-events-auto flex w-full min-w-0 items-center gap-x-3 px-2 py-1;
  }

  /* The bar takes the room the controls need and the rest of the line, so it can tell when
     they fit again after folding into "Adjust (n)". */
  .bar {
    flex: 1 1 auto;
    min-width: 0;
  }
</style>
