<script lang="ts">
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import type { FileArtifact } from "@rilldata/web-common/features/entity-management/file-artifact";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { parseDocument } from "yaml";
  import { setTabGroupEqualHeight } from "../stores/tab-edit";

  // The tab group's "Equal tab height" switch: edits `equal_height` on the group's entry
  // in the canvas YAML (see TabPanels for what the setting does).
  let {
    blockIndex,
    fileArtifact,
    autoSave,
  }: {
    // Top-level index of the tab group in the canvas rows.
    blockIndex: number;
    fileArtifact: FileArtifact;
    autoSave: boolean;
  } = $props();

  const id = "canvas-tab-group-equal-height";

  const editorContent = $derived(fileArtifact.editorContent);
  // Read from the YAML, not the reconciled spec, so the switch follows a click right away.
  const equalHeight = $derived(
    parseDocument($editorContent ?? "").getIn([
      "rows",
      blockIndex,
      "equal_height",
    ]) === true,
  );

  async function setEqualHeight(next: boolean) {
    const doc = parseDocument($editorContent ?? "");
    setTabGroupEqualHeight(doc, blockIndex, next);
    fileArtifact.updateEditorContent(doc.toString(), false, autoSave);
    await fileArtifact.saveLocalContent();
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
