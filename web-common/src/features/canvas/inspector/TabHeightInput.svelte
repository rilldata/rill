<script lang="ts">
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import type { FileArtifact } from "@rilldata/web-common/features/entity-management/file-artifact";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { CanvasEntity } from "../stores/canvas-entity";
  import { setTabGroupEqualHeight } from "../stores/tab-edit";
  import { applyCanvasEdit } from "./BlockEditor.svelte";

  // The tab group's "Equal tab height" switch: edits `equal_height` on the group's entry
  // in the canvas YAML (see TabPanels for what the setting does).
  let {
    blockIndex,
    canvas,
    fileArtifact,
    autoSave,
  }: {
    // Top-level index of the tab group in the canvas rows.
    blockIndex: number;
    canvas: CanvasEntity;
    fileArtifact: FileArtifact;
    autoSave: boolean;
  } = $props();

  const id = "canvas-tab-group-equal-height";

  // Read from the YAML, not the reconciled spec, so the switch follows a click right away.
  const parsedContent = $derived(canvas.parsedContent);
  const equalHeight = $derived(
    $parsedContent?.getIn(["rows", blockIndex, "equal_height"]) === true,
  );

  function setEqualHeight(next: boolean) {
    return applyCanvasEdit(fileArtifact, autoSave, (doc) =>
      setTabGroupEqualHeight(doc, blockIndex, next),
    );
  }
</script>

<div class="flex items-center justify-between gap-x-2">
  <InputLabel
    {id}
    small
    capitalize={false}
    label={m.canvas_tab_group_equal_height()}
    hint={m.canvas_tab_group_equal_height_hint()}
  />
  <Switch
    {id}
    checked={equalHeight}
    onCheckedChange={(next) => void setEqualHeight(next)}
    small
  />
</div>
