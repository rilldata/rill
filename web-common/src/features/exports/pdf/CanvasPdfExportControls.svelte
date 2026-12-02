<script lang="ts">
  import { controlsForScope } from "@rilldata/web-common/features/canvas/controls/controls";
  import ControlBar from "@rilldata/web-common/features/canvas/controls/ControlBar.svelte";
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";

  // PDF-capture render of the viewer controls of a container or a tab: a band of text above
  // its rows, e.g. "Publisher: Acme", so the PDF says which choices its charts reflect.
  // Renders nothing for a level without visible controls.
  let {
    canvasEntity,
    scope,
    maxWidth = undefined,
  }: {
    canvasEntity: CanvasEntity;
    // [name] for a container, [tab group, tab] for a tab.
    scope: string[];
    maxWidth?: number;
  } = $props();

  let enabled = $derived(canvasEntity.controls.enabled);
  let all = $derived(canvasEntity.controls.all);
  let controls = $derived(controlsForScope($all, scope));
</script>

{#if $enabled && controls.length}
  <section
    id={`pdf-controls-${scope.join("-")}`}
    class="pdf-controls-row w-full h-fit relative px-2 pt-2"
    style:max-width="{maxWidth}px"
  >
    <ControlBar {controls} {canvasEntity} />
  </section>
{/if}
