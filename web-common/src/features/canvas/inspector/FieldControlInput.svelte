<script lang="ts">
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import type { Document } from "yaml";
  import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
  import { propertyFields } from "../controls/apply-fields";
  import { ControlKind } from "../controls/controls";
  import {
    defaultControlName,
    readPropertyControl,
    removeControl,
    setPropertyControl,
    type PropertyInput,
  } from "../controls/control-edit";
  import { trackControlUse } from "../controls/track";
  import { BehaviourEventAction } from "@rilldata/web-common/metrics/service/BehaviourEventTypes";
  import { applyCanvasEdit } from "./BlockEditor.svelte";
  import MultiFieldInput from "./fields/MultiFieldInput.svelte";

  // Sits under one of a widget's field inputs and turns it into a viewer control: the input
  // above keeps what the widget shows by default, and viewers pick among the fields offered
  // here. It reads and writes the widget's property control for that input in the canvas YAML.
  let {
    component,
    property,
    metricsView,
    ephemeralMeasures = undefined,
  }: {
    component: BaseCanvasComponent;
    property: PropertyInput;
    metricsView: string;
    ephemeralMeasures?: EphemeralMeasureDef[];
  } = $props();

  let parsedContent = $derived(component.parent.parsedContent);
  let specStore = $derived(component.specStore);
  let itemPath = $derived(component.pathInYAML.slice(0, -1));

  let existing = $derived(
    readPropertyControl($parsedContent, itemPath, property.target),
  );
  let shown = $derived(propertyFields($specStore, property.target));
  let options = $derived(
    Array.isArray(existing?.control.options)
      ? existing.control.options.map(String)
      : [],
  );
  let savedLabel = $derived(
    typeof existing?.control.label === "string" ? existing.control.label : "",
  );
  let label = $state("");
  $effect(() => {
    label = savedLabel;
  });
  // What the widget's title can hold to show the viewer's choice, e.g. `{measure}`.
  let placeholder = $derived(
    existing ? `{${defaultControlName(existing.control)}}` : "",
  );

  function edit(mutate: (doc: Document) => void) {
    const { fileArtifact } = component.parent;
    if (fileArtifact) void applyCanvasEdit(fileArtifact, true, mutate);
  }

  function toggle(on: boolean) {
    if (on) {
      trackControlUse(
        BehaviourEventAction.CanvasControlAdd,
        component.parent.name,
        { level: "item", control: { kind: ControlKind.Property } },
      );
    }
    edit((doc) => {
      if (on) {
        setPropertyControl(doc, itemPath, property, { options: shown });
        return;
      }
      const current = readPropertyControl(doc, itemPath, property.target);
      if (current) removeControl(doc, itemPath, current.index);
    });
  }

  function setOptions(items: string[]) {
    edit((doc) =>
      setPropertyControl(doc, itemPath, property, { options: items }),
    );
  }

  function saveLabel() {
    const next = label.trim();
    if (next === savedLabel) return;
    edit((doc) =>
      setPropertyControl(doc, itemPath, property, { options, label: next }),
    );
  }
</script>

<div class="field-control">
  <div class="flex items-center justify-between">
    <InputLabel
      small
      id={`${property.target}-viewer-control`}
      label={m.canvas_field_control_toggle()}
      hint={property.multiple
        ? m.canvas_field_control_hint_multiple()
        : m.canvas_field_control_hint_single()}
      faint={!existing}
    />
    <Switch
      id={`${property.target}-viewer-control`}
      small
      checked={!!existing}
      onCheckedChange={toggle}
    />
  </div>

  {#if existing}
    <MultiFieldInput
      canvasName={component.parent.name}
      label={m.canvas_field_control_options()}
      metricName={metricsView}
      id={`${property.target}-viewer-control-options`}
      types={property.allowed}
      selectedItems={options}
      {ephemeralMeasures}
      onMultiSelect={setOptions}
    />
    {#if !property.multiple && options.length < 2}
      <span class="note">{m.canvas_field_control_add_option()}</span>
    {/if}
    <Input
      id={`${property.target}-viewer-control-label`}
      capitalizeLabel={false}
      textClass="text-sm"
      size="sm"
      labelGap={2}
      label={m.canvas_control_dialog_label()}
      optional
      bind:value={label}
      onBlur={saveLabel}
      onEnter={saveLabel}
    />
    <span class="note">
      {m.canvas_field_control_title_hint({ placeholder })}
    </span>
  {/if}
</div>

<style lang="postcss">
  .field-control {
    @apply mt-2 flex flex-col gap-y-2 rounded-sm border border-dashed px-2 py-1.5;
  }

  .note {
    @apply text-[11px] text-fg-secondary;
  }
</style>
