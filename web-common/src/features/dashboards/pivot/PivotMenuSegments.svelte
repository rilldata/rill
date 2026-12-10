<script lang="ts">
  import { DropdownMenu as DropdownMenuPrimitive } from "bits-ui";

  // A labelled row of radio items inside a dropdown menu, drawn as a segmented control.
  // Picking a segment keeps the menu open, so a menu can hold several settings.
  let {
    label,
    value,
    options,
    disabled = false,
    // Says why the setting is unavailable.
    reason,
    onChange,
  }: {
    label: string;
    value: string;
    options: { value: string; label: string }[];
    disabled?: boolean;
    reason?: string;
    onChange: (value: string) => void;
  } = $props();
</script>

<DropdownMenuPrimitive.RadioGroup
  {value}
  onValueChange={(next) => {
    if (next !== value) onChange(next);
  }}
  class="flex flex-col gap-y-1 px-2 py-1.5"
>
  <div class="flex items-center justify-between gap-x-3">
    <DropdownMenuPrimitive.GroupHeading
      class="whitespace-nowrap text-xs {disabled
        ? 'text-fg-muted'
        : 'text-fg-primary'}"
    >
      {label}
    </DropdownMenuPrimitive.GroupHeading>
    <div
      class="flex h-6 shrink-0 overflow-hidden rounded-sm border border-gray-200"
    >
      {#each options as option (option.value)}
        <DropdownMenuPrimitive.RadioItem
          value={option.value}
          {disabled}
          closeOnSelect={false}
          class="flex min-w-8 cursor-pointer select-none items-center justify-center border-l border-gray-200 px-2 text-xs text-fg-secondary outline-none first:border-l-0 data-[highlighted]:bg-popover-accent data-[state=checked]:bg-gray-600/15 data-[state=checked]:text-fg-primary data-[disabled]:cursor-default data-[disabled]:opacity-50"
        >
          {option.label}
        </DropdownMenuPrimitive.RadioItem>
      {/each}
    </div>
  </div>
  {#if disabled && reason}
    <p class="text-xs text-fg-muted">{reason}</p>
  {/if}
</DropdownMenuPrimitive.RadioGroup>
