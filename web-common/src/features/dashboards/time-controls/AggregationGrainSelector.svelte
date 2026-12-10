<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { translateV1TimeGrain } from "@rilldata/web-common/lib/time/new-grains";
  import type { TimeFilterManager } from "@rilldata/web-common/features/dashboards/time-controls/TimeFilterManager.svelte.ts";
  import type { V1TimeGrain } from "@rilldata/web-common/runtime-client";

  let {
    timeFilterManager,
    type = "default",
    choices = undefined,
  }: {
    timeFilterManager: TimeFilterManager;
    // "tdd" renders the trigger as a pill labelled "Time Day" for the time dimension details header.
    type?: "tdd" | "default";
    // Set for a canvas viewer control: the menu offers only these grains, of those the time range
    // allows, and inheriting the grain when `canInherit`, and hands a pick to `onSelect` (null to
    // inherit) instead of changing `timeFilterManager`, whose grain it still shows.
    choices?: {
      grains: V1TimeGrain[];
      canInherit: boolean;
      inherits: boolean;
      onSelect: (grain: V1TimeGrain | null) => void;
    };
  } = $props();

  let open = $state(false);

  let { urlTimeGrain, timeGrain, aggregationOptions } =
    $derived(timeFilterManager);

  let isTdd = $derived(type === "tdd");
  let defaultOptionSelected = $derived(
    choices ? choices.inherits : !urlTimeGrain,
  );
  let options = $derived(
    choices
      ? choices.grains.filter(
          (grain) =>
            !aggregationOptions.length || aggregationOptions.includes(grain),
        )
      : aggregationOptions,
  );

  function select(grain: V1TimeGrain | undefined) {
    if (choices) choices.onSelect(grain ?? null);
    else timeFilterManager.onSelectGrain(grain);
  }
</script>

<DropdownMenu.Root bind:open>
  <DropdownMenu.Trigger>
    {#snippet child({ props })}
      <button
        {...props}
        aria-label={m.dashboard_select_aggregation_grain_aria()}
        class={[
          "flex gap-x-1 items-center",
          isTdd ? "tdd" : "text-fg-muted hover:text-fg-accent",
        ]}
      >
        {#if isTdd}
          <b>{m.time_grain_time()}</b>
          <span class="capitalize">{translateV1TimeGrain(timeGrain)}</span>
        {:else}
          {m.time_grain_by()}
          <b>
            {translateV1TimeGrain(timeGrain)}
          </b>
        {/if}
        {#if defaultOptionSelected && !choices}
          <i class={{ "text-fg-muted": isTdd }}>
            {m.time_grain_adaptive_hint()}
          </i>
        {/if}
        <span
          class={[
            "transition-transform",
            { "-rotate-90": open && !isTdd, "-rotate-180": open && isTdd },
          ]}
        >
          <CaretDownIcon />
        </span>
      </button>
    {/snippet}
  </DropdownMenu.Trigger>

  <DropdownMenu.Content align="start" class={isTdd ? "min-w-52" : "w-48"}>
    {#if !choices || choices.canInherit}
      <DropdownMenu.CheckboxItem
        checkRight
        checked={defaultOptionSelected}
        class="text-xs cursor-pointer"
        onclick={() => select(undefined)}
      >
        {#if choices}
          {m.canvas_inherit_from_canvas()}
        {:else}
          <div class="flex flex-col">
            <span>{m.time_grain_adaptive()}</span>
            <span class="text-fg-muted"
              >{m.time_grain_adaptive_description()}</span
            >
          </div>
        {/if}
      </DropdownMenu.CheckboxItem>
      <DropdownMenu.Separator />
    {/if}
    {#each options as option (option)}
      <DropdownMenu.CheckboxItem
        checkRight
        checked={choices
          ? !choices.inherits && option === timeGrain
          : option === urlTimeGrain}
        class={["text-xs cursor-pointer", { capitalize: isTdd }]}
        onclick={() => select(option)}
      >
        {translateV1TimeGrain(option)}
      </DropdownMenu.CheckboxItem>
    {/each}
  </DropdownMenu.Content>
</DropdownMenu.Root>

<style lang="postcss">
  .tdd {
    @apply border h-7 rounded-full px-2 pl-2.5 bg-surface-background text-fg-primary;
  }

  .tdd:global([data-state="open"]) {
    @apply border-gray-400;
  }
</style>
