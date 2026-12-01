<script lang="ts">
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { Plus } from "lucide-svelte";
  import type { ControlLevelRef } from "../control-edit";
  import AddControlDialog from "./AddControlDialog.svelte";

  // The editor's on-canvas button after a container's or tab's control bar, which adds a control to it.
  let {
    canvas,
    level,
  }: {
    canvas: CanvasEntity;
    level: ControlLevelRef;
  } = $props();

  let open = $state(false);
</script>

<!-- The canvas behind the button selects and drags on mouse events, so they stop here. -->
<button
  type="button"
  class="add-control"
  onmousedown={(e) => e.stopPropagation()}
  onclick={(e) => {
    e.stopPropagation();
    open = true;
  }}
>
  <Plus size="12px" />
  {m.canvas_viewer_controls_add()}
</button>

{#if open}
  <AddControlDialog {canvas} levels={[level]} onClose={() => (open = false)} />
{/if}

<style lang="postcss">
  .add-control {
    @apply flex h-6 flex-none items-center gap-x-1 whitespace-nowrap rounded-sm px-2;
    @apply border border-dashed text-xs text-fg-secondary;
  }

  .add-control:hover {
    @apply border-primary-400 bg-surface-hover text-fg-primary;
  }
</style>
