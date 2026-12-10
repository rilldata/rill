<script lang="ts">
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import { applyCanvasEdit } from "../../inspector/BlockEditor.svelte";
  import type { YAMLPath } from "../../layout-util";
  import { BehaviourEventAction } from "@rilldata/web-common/metrics/service/BehaviourEventTypes";
  import {
    saveControl,
    type ControlDraft,
    type ControlLevelRef,
  } from "../control-edit";
  import { trackControlUse } from "../track";
  import ControlDialog from "./ControlDialog.svelte";

  // The dialog for a new filter or time control, opened from the canvas: the button after a
  // control bar, or a block's or widget's menu. The inspector's "Viewer controls" sections
  // open the same form for editing.
  let {
    canvas,
    levels,
    metricsViewName = undefined,
    onClose,
  }: {
    canvas: CanvasEntity;
    // The levels the control can be declared on. The first is chosen when the dialog opens;
    // with one level, the choice is hidden.
    levels: ControlLevelRef[];
    // For a widget: its metrics view, whose fields the dialog offers.
    metricsViewName?: string;
    onClose: () => void;
  } = $props();

  async function save(
    draft: ControlDraft,
    path: YAMLPath,
    ignoring: YAMLPath[],
  ) {
    onClose();
    if (!canvas.fileArtifact) return;
    const level = levels.find((l) => l.path.join("/") === path.join("/"));
    trackControlUse(BehaviourEventAction.CanvasControlAdd, canvas.name, {
      level: level?.kind ?? "",
      control: draft,
    });
    await applyCanvasEdit(canvas.fileArtifact, true, (doc) => {
      saveControl(doc, undefined, path, draft, ignoring);
    });
  }
</script>

<ControlDialog
  {canvas}
  {levels}
  levelPath={levels[0].path}
  isNew
  {metricsViewName}
  onSave={save}
  onCancel={onClose}
/>
