<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ChevronDown } from "lucide-svelte";
  import {
    controlLabel,
    controlOptionLabel,
    controlSummary,
  } from "./control-labels";
  import {
    fieldPickerDisplay,
    serializeControlValue,
    type AppliedControl,
  } from "./controls";

  // A field picker: a button group or a dropdown (see fieldPickerDisplay). Filter
  // controls use the filter bar's chip (see FilterControl), and time controls its time range
  // pill and grain picker (see TimeControl).
  let {
    control,
    fieldLabel,
    onChange,
  }: {
    control: AppliedControl;
    // Display name of a measure or dimension.
    fieldLabel: (name: string) => string;
    // Null resets the control to the fields the widget sets.
    onChange: (values: string[] | null) => void;
  } = $props();

  let open = $state(false);

  let spec = $derived(control.control);
  let multiple = $derived(!!spec.multiple);
  let options = $derived(spec.options ?? []);
  let label = $derived(controlLabel(spec, fieldLabel));

  let changed = $derived(serializeControlValue(spec, control) !== undefined);
  // While it isn't set, a field picker shows the fields the widget's YAML sets.
  let values = $derived(control.values ?? control.shownValues ?? []);
  let summary = $derived(controlSummary({ ...control, values }, fieldLabel));

  let asButtons = $derived(fieldPickerDisplay(spec) === "buttons");

  function selected(value: string): boolean {
    return values.includes(value);
  }

  // Picking the fields the widget shows by itself goes back to the default, which is those fields.
  function isShown(next: string[]): boolean {
    return control.shownValues?.join("\n") === next.join("\n");
  }

  // Picks the one field of a single choice.
  function pick(value: string) {
    onChange(isShown([value]) ? null : [value]);
  }

  function toggle(value: string) {
    if (!multiple) {
      pick(value);
      open = false;
      return;
    }
    // A pick starts from what the widget shows, as far as the options allow.
    const current = values.filter((v) => options.includes(v));
    const next = selected(value)
      ? current.filter((v) => v !== value)
      : [...current, value];
    // A field picker always keeps a field.
    if (next.length === 0) return;
    onChange(isShown(next) ? null : next);
  }
</script>

<div class="control" class:changed>
  {#if label}
    <span class="control-label">{label}</span>
  {/if}

  {#if asButtons}
    <div class="buttons" role="group" aria-label={label || spec.name}>
      {#each options as option (option)}
        <button
          type="button"
          class:selected={selected(option)}
          aria-pressed={selected(option)}
          onclick={() => pick(option)}
        >
          {controlOptionLabel(spec, option, fieldLabel)}
        </button>
      {/each}
    </div>
  {:else}
    <DropdownMenu.Root bind:open>
      <DropdownMenu.Trigger>
        {#snippet child({ props })}
          <button
            {...props}
            type="button"
            class="trigger"
            aria-label={label || spec.name}
          >
            <span class="truncate">{summary}</span>
            <ChevronDown size="12px" />
          </button>
        {/snippet}
      </DropdownMenu.Trigger>
      <DropdownMenu.Content
        align="start"
        class="min-w-48 max-h-80 overflow-y-auto"
      >
        {#each options as option (option)}
          <DropdownMenu.CheckboxItem
            closeOnSelect={!multiple}
            checked={selected(option)}
            disabled={multiple && selected(option) && values.length === 1}
            onCheckedChange={() => toggle(option)}
          >
            {controlOptionLabel(spec, option, fieldLabel)}
          </DropdownMenu.CheckboxItem>
        {/each}
        {#if multiple && changed}
          <DropdownMenu.Separator />
          <DropdownMenu.Item onclick={() => onChange(null)}>
            {m.canvas_reset_to_default()}
          </DropdownMenu.Item>
        {/if}
      </DropdownMenu.Content>
    </DropdownMenu.Root>
  {/if}
</div>

<style lang="postcss">
  .control {
    @apply flex items-center gap-x-1.5 text-xs min-w-0 max-w-full;
  }

  .control-label {
    @apply text-fg-secondary font-medium whitespace-nowrap;
  }

  .trigger {
    @apply flex items-center gap-x-1 h-6 px-2 max-w-48;
    @apply border rounded-sm bg-surface-background text-fg-primary;
  }

  .trigger:hover {
    @apply bg-surface-hover;
  }

  .changed .trigger {
    @apply border-primary-400 text-primary-700;
  }

  /* A group of buttons that can wrap: each button has its own border, overlapping its
     neighbours' by a pixel, so a second row still reads as one group. */
  .buttons {
    @apply flex flex-wrap pl-px pt-px;
  }

  .buttons button {
    @apply relative -ml-px -mt-px h-6 border px-2 whitespace-nowrap;
    @apply bg-surface-background text-fg-primary;
  }

  .buttons button.selected {
    @apply z-10 border-primary-300 bg-primary-50 text-primary-700 font-medium;
  }
</style>
