<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ChevronDown } from "lucide-svelte";
  import {
    controlLabel,
    controlOptionLabel,
    controlSummary,
    inheritedOption,
  } from "./control-labels";
  import {
    ControlKind,
    serializeControlValue,
    type AppliedControl,
  } from "./controls";

  // A field picker or a time control: a button group for a short single choice, otherwise a
  // dropdown. Filter controls use the filter bar's chip (see FilterControl).
  let {
    control,
    fieldLabel,
    inherited = undefined,
    onChange,
  }: {
    control: AppliedControl;
    // Display name of a measure or dimension.
    fieldLabel: (name: string) => string;
    // For a time control: the time range or grain its widgets show while it isn't set.
    inherited?: string;
    // Null resets the control to its default.
    onChange: (values: string[] | null) => void;
  } = $props();

  let open = $state(false);

  let spec = $derived(control.control);
  let multiple = $derived(!!spec.multiple);
  let options = $derived(spec.options ?? []);
  let label = $derived(controlLabel(spec, fieldLabel));

  let changed = $derived(serializeControlValue(spec, control) !== undefined);
  // While it isn't set, a field picker shows the fields the widget's YAML sets, and a time
  // control the range or grain its widgets inherit, if that is one of its options.
  let inheritedChoice = $derived(inheritedOption(spec, inherited));
  let values = $derived(
    control.values ??
      control.shownValues ??
      (inheritedChoice ? [inheritedChoice] : []),
  );
  let summary = $derived(controlSummary({ ...control, values }, fieldLabel));

  // A time control without a default of its own leaves the widgets on the time range or grain
  // they inherit, which viewers can go back to like any other option.
  let offersInherit = $derived(
    spec.kind !== ControlKind.Property && !spec.default?.length,
  );

  let asButtons = $derived(!multiple && options.length <= 4);

  function selected(value: string): boolean {
    return values.includes(value);
  }

  // Picking the fields the widget shows by itself goes back to the default, which is those fields.
  function isShown(next: string[]): boolean {
    return control.shownValues?.join("\n") === next.join("\n");
  }

  // Picks the one value of a single choice. Picking a time control's value again goes back to
  // the inherited range or grain.
  function pick(value: string) {
    if (selected(value) && offersInherit) onChange(null);
    else onChange(isShown([value]) ? null : [value]);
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
        {#if offersInherit}
          <DropdownMenu.CheckboxItem
            checked={control.values === null}
            onCheckedChange={() => {
              onChange(null);
              open = false;
            }}
          >
            {m.canvas_inherit_from_canvas()}
          </DropdownMenu.CheckboxItem>
        {/if}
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
    @apply flex items-center gap-x-1.5 text-xs min-w-0;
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

  .buttons {
    @apply flex h-6 border rounded-sm overflow-hidden;
  }

  .buttons button {
    @apply px-2 bg-surface-background text-fg-primary whitespace-nowrap;
  }

  .buttons button + button {
    @apply border-l;
  }

  .buttons button.selected {
    @apply bg-primary-50 text-primary-700 font-medium;
  }
</style>
