<script lang="ts" module>
  // The field control to open as soon as it shows: the one an author just turned on, so the
  // fields to offer can be added right away.
  let openOnMount: string | undefined;

  export function openFieldControlOnMount(componentId: string, target: string) {
    openOnMount = `${componentId}:${target}`;
  }
</script>

<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import FieldSwitcher from "@rilldata/web-common/components/forms/FieldSwitcher.svelte";
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import * as Popover from "@rilldata/web-common/components/popover";
  import { getCanvasStore } from "@rilldata/web-common/features/canvas/state-managers/state-managers";
  import type { EphemeralMeasureDef } from "@rilldata/web-common/features/dashboards/ephemeral-measures/types";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { ArrowLeftRight, ArrowUp, ChevronDown, Plus, X } from "lucide-svelte";
  import { untrack } from "svelte";
  import { get } from "svelte/store";
  import type { Document } from "yaml";
  import type { BaseCanvasComponent } from "../components/BaseCanvasComponent";
  import {
    defaultControlName,
    readPropertyControl,
    readPropertyFields,
    removeControl,
    setPropertyControl,
    setPropertyFields,
    type PropertyInput,
  } from "../controls/control-edit";
  import { timeFieldLabel } from "../controls/control-labels";
  import {
    fieldPickerDisplay,
    type FieldPickerDisplay,
  } from "../controls/controls";
  import { applyCanvasEdit } from "./BlockEditor.svelte";
  import FieldSelectorDropdown from "./fields/FieldSelectorDropdown.svelte";
  import { useMetricFieldData } from "./selectors";

  // Takes the place of a field input whose fields viewers pick: one row that says so, and a
  // popover that defines the control. The control holds the fields on offer and its label, and
  // the widget's property holds where it starts, so there is no second, fixed field next to it.
  let {
    component,
    property,
    metricsView,
    ephemeralMeasures = undefined,
    fieldsInline = false,
  }: {
    component: BaseCanvasComponent;
    property: PropertyInput;
    metricsView: string;
    ephemeralMeasures?: EphemeralMeasureDef[];
    // True when the fields are edited on chips under the row, as for a table's columns, whose
    // chips carry settings per column. The popover then holds the label and the way back only.
    fieldsInline?: boolean;
  } = $props();

  const client = useRuntimeClient();

  let parsedContent = $derived(component.parent.parsedContent);
  let itemPath = $derived(component.pathInYAML.slice(0, -1));
  let existing = $derived(
    readPropertyControl($parsedContent, itemPath, property.target),
  );
  let options = $derived(
    Array.isArray(existing?.control.options)
      ? existing.control.options.map(String)
      : [],
  );
  // Where the control starts: the fields the widget's property holds.
  let start = $derived(
    readPropertyFields($parsedContent, itemPath, property.target),
  );
  let savedLabel = $derived(
    typeof existing?.control.label === "string" ? existing.control.label : "",
  );
  let label = $state("");
  $effect(() => {
    label = savedLabel;
  });
  // How viewers pick one field: the control's `display`, or what suits the number of fields.
  let display = $derived(
    fieldPickerDisplay({
      display:
        typeof existing?.control.display === "string"
          ? existing.control.display
          : undefined,
      options,
      multiple: property.multiple,
    }),
  );
  // What the widget's title can hold to show the viewer's choice, e.g. `{y_field}`.
  let placeholder = $derived(
    existing ? `{${defaultControlName(existing.control)}}` : "",
  );

  let fieldData = $derived(
    useMetricFieldData(
      getCanvasStore(component.parent.name, client.instanceId),
      metricsView,
      property.allowed,
      undefined,
      "",
      undefined,
      ephemeralMeasures,
    ),
  );
  let timeDimension = $derived(
    component.parent.metricsView.getTimeDimensionForMetricView(metricsView),
  );
  function fieldLabel(name: string): string {
    return timeFieldLabel(
      name,
      $fieldData.displayMap[name]?.label,
      $timeDimension,
    );
  }
  let summary = $derived.by(() => {
    const names = options.map(fieldLabel);
    return names.length > 2
      ? `${names.slice(0, 2).join(", ")} +${names.length - 2}`
      : names.join(", ");
  });

  // Open from the start when the author just turned this control on.
  const opensOnMount = untrack(
    () => openOnMount === `${component.id}:${property.target}`,
  );
  if (opensOnMount) openOnMount = undefined;
  let open = $state(opensOnMount);
  let adding = $state(false);
  let search = $state("");

  function edit(mutate: (doc: Document) => void) {
    const { fileArtifact } = component.parent;
    if (fileArtifact) void applyCanvasEdit(fileArtifact, true, mutate);
  }

  function setOptions(next: string[]) {
    edit((doc) =>
      setPropertyControl(doc, itemPath, property, { options: next }),
    );
  }

  // The fields the widget shows before a viewer picks: one field, or the ticked ones of a list.
  function setStart(fields: string[]) {
    // A value a viewer picked in this session starts over from the new field.
    const own = get(component.controls).find(
      (c) => c.level === "item" && c.control.target === property.target,
    );
    if (own) component.parent.controls.forget([own.urlKey]);
    edit((doc) =>
      setPropertyFields(
        doc,
        itemPath,
        property.target,
        property.multiple,
        fields,
      ),
    );
  }

  function toggleStart(option: string) {
    if (!property.multiple) {
      if (!start.includes(option)) setStart([option]);
      return;
    }
    const next = options.filter((o) =>
      o === option ? !start.includes(o) : start.includes(o),
    );
    if (next.length) setStart(next);
  }

  function moveUp(option: string) {
    const index = options.indexOf(option);
    if (index < 1) return;
    const next = [...options];
    next.splice(index - 1, 0, ...next.splice(index, 1));
    setOptions(next);
  }

  // The field the control starts on always stays among its fields.
  function canRemove(option: string): boolean {
    return (
      options.length > 1 &&
      (!start.includes(option) || (property.multiple && start.length > 1))
    );
  }

  function remove(option: string) {
    if (!canRemove(option)) return;
    const next = options.filter((o) => o !== option);
    edit((doc) => {
      if (start.includes(option)) {
        setPropertyFields(
          doc,
          itemPath,
          property.target,
          true,
          start.filter((field) => field !== option),
        );
      }
      setPropertyControl(doc, itemPath, property, { options: next });
    });
  }

  function saveLabel() {
    const next = label.trim();
    if (next === savedLabel) return;
    edit((doc) =>
      setPropertyControl(doc, itemPath, property, { options, label: next }),
    );
  }

  // Choosing what the picker already shows leaves it to follow the number of fields.
  function setDisplay(next: FieldPickerDisplay) {
    if (next === display) return;
    edit((doc) =>
      setPropertyControl(doc, itemPath, property, { options, display: next }),
    );
  }

  function useFixedField() {
    open = false;
    edit((doc) => {
      const current = readPropertyControl(doc, itemPath, property.target);
      if (current) removeControl(doc, itemPath, current.index);
    });
  }
</script>

<Popover.Root bind:open>
  <Popover.Trigger>
    {#snippet child({ props })}
      <button
        {...props}
        type="button"
        class="control-row"
        id={`${property.target}-viewer-control`}
        title={options.map(fieldLabel).join(", ")}
      >
        <ArrowLeftRight size="12px" class="flex-none" />
        <span class="flex-none font-semibold">
          {m.canvas_field_control_viewers_pick()}
        </span>
        <span class="truncate">{summary}</span>
        <ChevronDown size="12px" class="ml-auto flex-none" />
      </button>
    {/snippet}
  </Popover.Trigger>

  <Popover.Content align="start" class="flex w-[300px] flex-col gap-y-2 p-3">
    {#if !fieldsInline}
      <span class="text-xs font-semibold">
        {m.canvas_field_control_fields()}
      </span>

      <ul class="flex flex-col" aria-label={m.canvas_field_control_fields()}>
        {#each options as option, index (option)}
          {@const starts = start.includes(option)}
          <li class="option">
            <button
              type="button"
              role={property.multiple ? "checkbox" : "radio"}
              aria-checked={starts}
              aria-label={property.multiple
                ? m.canvas_field_control_show_at_start({
                    field: fieldLabel(option),
                  })
                : m.canvas_field_control_start_here({
                    field: fieldLabel(option),
                  })}
              class={[property.multiple ? "check" : "radio", { on: starts }]}
              disabled={property.multiple && starts && start.length === 1}
              onclick={() => toggleStart(option)}
            ></button>
            <span class="min-w-0 flex-1 truncate">{fieldLabel(option)}</span>
            {#if starts}
              <span class="tag">
                {property.multiple
                  ? m.canvas_field_control_shown_at_start()
                  : m.canvas_field_control_starts_here()}
              </span>
            {/if}
            <button
              type="button"
              class="icon"
              title={m.canvas_field_control_move_up()}
              aria-label={m.canvas_field_control_move_up()}
              disabled={index === 0}
              onclick={() => moveUp(option)}
            >
              <ArrowUp size="12px" />
            </button>
            <button
              type="button"
              class="icon"
              title={m.canvas_field_control_remove()}
              aria-label={m.canvas_field_control_remove()}
              disabled={!canRemove(option)}
              onclick={() => remove(option)}
            >
              <X size="12px" />
            </button>
          </li>
        {/each}
      </ul>

      <FieldSelectorDropdown
        canvasName={component.parent.name}
        metricName={metricsView}
        selectedItems={options}
        types={property.allowed}
        {ephemeralMeasures}
        onMultiSelect={setOptions}
        bind:open={adding}
        bind:searchValue={search}
      >
        <svelte:fragment slot="trigger">
          <DropdownMenu.Trigger>
            {#snippet child({ props })}
              <button
                {...props}
                type="button"
                class="add"
                id={`${property.target}-viewer-control-add`}
              >
                <Plus size="12px" />
                {m.canvas_field_control_add_field()}
              </button>
            {/snippet}
          </DropdownMenu.Trigger>
        </svelte:fragment>
      </FieldSelectorDropdown>
      {#if !property.multiple && options.length < 2}
        <span class="note">{m.canvas_field_control_add_option()}</span>
      {/if}
    {/if}

    {#if !property.multiple}
      <div class="flex flex-col gap-y-1">
        <InputLabel
          small
          capitalize={false}
          id={`${property.target}-viewer-control-display`}
          label={m.canvas_field_control_show_as()}
        />
        <FieldSwitcher
          small
          expand
          fields={[
            m.canvas_field_control_show_buttons(),
            m.canvas_field_control_show_dropdown(),
          ]}
          selected={display === "buttons" ? 0 : 1}
          onClick={(index) => setDisplay(index === 0 ? "buttons" : "dropdown")}
        />
      </div>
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

    <button type="button" class="fixed-link" onclick={useFixedField}>
      {property.multiple
        ? m.canvas_field_control_use_fixed_multiple()
        : m.canvas_field_control_use_fixed_single()}
    </button>
  </Popover.Content>
</Popover.Root>

<style lang="postcss">
  .control-row {
    @apply flex h-7 w-full items-center gap-x-1.5 rounded-sm border px-2 text-xs;
    @apply border-primary-300 bg-primary-50 text-primary-700;
  }

  .control-row:hover {
    @apply border-primary-400;
  }

  .option {
    @apply flex h-6 items-center gap-x-1.5 text-xs;
  }

  .radio,
  .check {
    @apply relative size-3.5 flex-none border bg-surface-background;
    @apply border-gray-400;
  }

  .radio {
    @apply rounded-full;
  }

  .check {
    @apply rounded-[3px];
  }

  .radio.on,
  .check.on {
    @apply border-primary-600 bg-primary-600;
  }

  .radio.on::after {
    content: "";
    @apply absolute inset-[3px] rounded-full bg-surface-background;
  }

  .check.on::after {
    content: "";
    @apply absolute left-[4px] top-[1px] h-[7px] w-[4px] rotate-45 border-b-2 border-r-2 border-white;
  }

  .radio:disabled,
  .check:disabled {
    @apply cursor-not-allowed opacity-60;
  }

  .tag {
    @apply flex-none rounded-full bg-primary-50 px-1.5 text-[10px] text-primary-700;
  }

  .icon {
    @apply grid size-5 flex-none place-content-center rounded text-fg-secondary;
    @apply hover:bg-surface-subtle hover:text-fg-primary;
    @apply disabled:pointer-events-none disabled:opacity-30;
  }

  .add,
  .fixed-link {
    @apply flex items-center gap-x-1 self-start text-xs font-medium text-primary-600;
  }

  .add:hover,
  .fixed-link:hover {
    @apply underline;
  }

  .fixed-link {
    @apply mt-1 border-t pt-2 w-full font-normal;
  }

  .note {
    @apply text-[11px] text-fg-secondary;
  }
</style>
