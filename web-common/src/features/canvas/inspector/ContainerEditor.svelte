<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import type { FileArtifact } from "@rilldata/web-common/features/entity-management/file-artifact";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { Ungroup } from "lucide-svelte";
  import { containerRowsPath } from "../layout-util";
  import { setKeyBeforeContent, unwrapRows } from "../stores/block-edit";
  import type { CanvasEntity } from "../stores/canvas-entity";
  import type { RowsBlock } from "../stores/layout-blocks";
  import { featureFlags } from "@rilldata/web-common/features/feature-flags";
  import { readControls } from "../controls/control-edit";
  import ViewerControlsEditor from "../controls/editor/ViewerControlsEditor.svelte";
  import UngroupDialog from "../UngroupDialog.svelte";
  import BlockEditor, { applyCanvasEdit } from "./BlockEditor.svelte";

  // The inspector of a container: the shared block inspector, plus its frame, its viewer
  // controls and Ungroup.
  let {
    container,
    blockIndex,
    canvas,
    fileArtifact,
    autoSave,
  }: {
    container: RowsBlock;
    blockIndex: number;
    canvas: CanvasEntity;
    fileArtifact: FileArtifact;
    autoSave: boolean;
  } = $props();

  const { canvasControls } = featureFlags;

  // The switch follows the click at once, so it reads the YAML rather than the reconciled spec.
  let parsedContent = $derived(canvas.parsedContent);
  let framed = $derived(
    $parsedContent?.getIn(["rows", blockIndex, "frame"]) === true,
  );

  async function setFrame(on: boolean) {
    await applyCanvasEdit(fileArtifact, autoSave, (doc) => {
      if (on) setKeyBeforeContent(doc, ["rows", blockIndex], "frame", true);
      else doc.deleteIn(["rows", blockIndex, "frame"]);
    });
  }

  // Ungrouping asks first when the container has viewer controls, which go with it.
  let controlCount = $derived(
    readControls($parsedContent, ["rows", blockIndex]).length,
  );
  let pendingUngroup = $state(false);

  // Replace the container with its rows, which keep its condition (see unwrapRows).
  async function ungroup() {
    pendingUngroup = false;
    await applyCanvasEdit(fileArtifact, autoSave, (doc) => {
      if (unwrapRows(doc, blockIndex, containerRowsPath(blockIndex)) >= 0) {
        canvas.setSelectedBlock(null);
      }
    });
  }
</script>

<BlockEditor
  kind="container"
  name={container.name}
  {blockIndex}
  {canvas}
  {fileArtifact}
  {autoSave}
>
  <div class="flex items-center justify-between border-t px-5 py-3">
    <InputLabel
      small
      id="canvas-container-frame"
      label={m.canvas_container_frame()}
      hint={m.canvas_container_frame_hint()}
      faint={!framed}
    />
    <Switch
      id="canvas-container-frame"
      small
      checked={framed}
      onCheckedChange={setFrame}
    />
  </div>
  {#if $canvasControls}
    <ViewerControlsEditor
      {canvas}
      path={["rows", blockIndex]}
      hint={m.canvas_viewer_controls_hint_container()}
      levels={[
        { kind: "container", path: ["rows", blockIndex], name: container.name },
      ]}
    />
  {/if}
  {#snippet actions()}
    <Button
      type="secondary"
      onClick={() => (controlCount ? (pendingUngroup = true) : ungroup())}
    >
      <Ungroup size="14px" />
      {m.canvas_container_ungroup()}
    </Button>
  {/snippet}
</BlockEditor>

{#if pendingUngroup}
  <UngroupDialog
    controls={controlCount}
    onConfirm={ungroup}
    onCancel={() => (pendingUngroup = false)}
  />
{/if}
