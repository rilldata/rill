<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ArrowDown, ArrowUp, Pencil, Plus, Trash2 } from "lucide-svelte";
  import { applyCanvasEdit } from "../../inspector/BlockEditor.svelte";
  import type { YAMLPath } from "../../layout-util";
  import { BehaviourEventAction } from "@rilldata/web-common/metrics/service/BehaviourEventTypes";
  import {
    draftFromYAML,
    moveControl,
    readControls,
    removeControl,
    saveControl,
    type ControlDraft,
    type ControlLevelRef,
  } from "../control-edit";
  import { controlFieldLabels, controlKindLabel } from "../control-labels";
  import { trackControlUse } from "../track";
  import ControlDialog from "./ControlDialog.svelte";

  // The "Viewer controls" section of the inspector: the controls declared on one level
  // (a container, a tab or a widget), in the order viewers see them. Filter and time controls
  // are added and edited here; a widget's field pickers are set on its field inputs and listed
  // here to reorder or remove.
  let {
    canvas,
    path,
    hint,
    levels,
    metricsViewName = undefined,
  }: {
    canvas: CanvasEntity;
    // The YAML path of the level, e.g. ["rows", 2] for a container.
    path: YAMLPath;
    // Which widgets the level's controls change.
    hint: string;
    // The levels a control can be declared on: this one and, for a widget, its container or
    // tab, so a control can be moved there.
    levels: ControlLevelRef[];
    // For a widget: its metrics view, whose dimensions the dialog offers.
    metricsViewName?: string;
  } = $props();

  // The dialog's target: a new control (optionally prefilled) or the index of an existing one.
  let dialog = $state<
    { index: number | null; draft: ControlDraft | undefined } | undefined
  >(undefined);

  let parsedContent = $derived(canvas.parsedContent);
  let metricsViews = $derived(canvas._metricsViews);
  let controls = $derived(readControls($parsedContent, path));
  let fieldLabels = $derived(controlFieldLabels($metricsViews));

  function describe(raw: Record<string, unknown>) {
    const draft = draftFromYAML(raw);
    const count = Array.isArray(raw.options) ? raw.options.length : 0;
    const label = typeof raw.label === "string" ? raw.label : "";
    if (!draft) {
      // A field picker, which the widget's field input above holds.
      return {
        title: label || (typeof raw.property === "string" ? raw.property : ""),
        detail: m.canvas_viewer_controls_field_picker({ count }),
        draft,
      };
    }
    const kind = controlKindLabel(draft.kind);
    return {
      title:
        label ||
        (draft.field ? (fieldLabels.get(draft.field) ?? draft.field) : kind),
      detail: count ? m.canvas_viewer_controls_summary({ kind, count }) : kind,
      draft,
    };
  }

  function edit(mutate: Parameters<typeof applyCanvasEdit>[2]) {
    if (!canvas.fileArtifact) return;
    return applyCanvasEdit(canvas.fileArtifact, true, mutate);
  }

  async function save(
    draft: ControlDraft,
    levelPath: YAMLPath,
    ignoring: YAMLPath[],
  ) {
    const index = dialog?.index ?? null;
    dialog = undefined;
    if (index === null) {
      const level = levels.find(
        (l) => l.path.join("/") === levelPath.join("/"),
      );
      trackControlUse(BehaviourEventAction.CanvasControlAdd, canvas.name, {
        level: level?.kind ?? "",
        control: draft,
      });
    }
    await edit((doc) =>
      saveControl(
        doc,
        index === null ? undefined : { path, index },
        levelPath,
        draft,
        ignoring,
      ),
    );
  }
</script>

<div class="viewer-controls">
  <div class="flex flex-col gap-y-0.5">
    <span class="text-xs font-medium text-fg-secondary">
      {m.canvas_viewer_controls()}
    </span>
    <span class="text-[11px] text-fg-secondary">{hint}</span>
  </div>

  {#if controls.length}
    <ul class="flex flex-col gap-y-1.5" aria-label={m.canvas_viewer_controls()}>
      {#each controls as raw, index (index)}
        {@const info = describe(raw)}
        <li class="control-row">
          <div class="flex min-w-0 flex-1 flex-col">
            <span class="truncate text-xs font-medium">{info.title}</span>
            <span class="truncate text-[11px] text-fg-secondary">
              {info.detail}
            </span>
          </div>
          <div class="actions">
            <button
              type="button"
              title={m.canvas_viewer_controls_move_up()}
              aria-label={m.canvas_viewer_controls_move_up()}
              disabled={index === 0}
              onclick={() => edit((doc) => moveControl(doc, path, index, -1))}
            >
              <ArrowUp size="14px" />
            </button>
            <button
              type="button"
              title={m.canvas_viewer_controls_move_down()}
              aria-label={m.canvas_viewer_controls_move_down()}
              disabled={index === controls.length - 1}
              onclick={() => edit((doc) => moveControl(doc, path, index, 1))}
            >
              <ArrowDown size="14px" />
            </button>
            {#if info.draft}
              <button
                type="button"
                title={m.canvas_viewer_controls_edit()}
                aria-label={m.canvas_viewer_controls_edit()}
                onclick={() =>
                  (dialog = { index, draft: info.draft ?? undefined })}
              >
                <Pencil size="14px" />
              </button>
            {/if}
            <button
              type="button"
              title={m.canvas_viewer_controls_remove()}
              aria-label={m.canvas_viewer_controls_remove()}
              onclick={() => edit((doc) => removeControl(doc, path, index))}
            >
              <Trash2 size="14px" />
            </button>
          </div>
        </li>
      {/each}
    </ul>
  {/if}

  <Button
    type="secondary"
    onClick={() => (dialog = { index: null, draft: undefined })}
  >
    <Plus size="14px" />
    {m.canvas_viewer_controls_add()}
  </Button>
</div>

{#if dialog}
  <ControlDialog
    {canvas}
    {levels}
    levelPath={path}
    initial={dialog.draft}
    isNew={dialog.index === null}
    {metricsViewName}
    onSave={save}
    onCancel={() => (dialog = undefined)}
  />
{/if}

<style lang="postcss">
  .viewer-controls {
    @apply flex flex-col gap-y-2 px-5 py-3 border-t;
  }

  .control-row {
    @apply flex items-center gap-x-2 rounded-md border px-2 py-1.5;
  }

  .actions {
    @apply flex flex-none items-center gap-x-0.5;
  }

  .actions button {
    @apply grid size-6 place-content-center rounded text-fg-secondary;
    @apply hover:bg-surface-subtle hover:text-fg-primary;
    @apply disabled:pointer-events-none disabled:opacity-30;
  }
</style>
