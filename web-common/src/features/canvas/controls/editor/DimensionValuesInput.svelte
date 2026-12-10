<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import { DimensionFilterMode } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/constants";
  import { useDimensionSearch } from "@rilldata/web-common/features/dashboards/filters/dimension-filters/dimension-filter-values";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { ChevronDown } from "lucide-svelte";

  // Picks values of a dimension for a filter control's `options` or `default`, from the values
  // the dimension has, so a value with a comma stays one value and a typo can't be saved.
  let {
    id,
    label,
    hint,
    placeholder,
    values,
    multiple = true,
    dimension,
    metricsViewNames,
    choices = undefined,
    timeStart = undefined,
    timeEnd = undefined,
    onChange,
  }: {
    id: string;
    label: string;
    hint: string;
    // What the field reads while no value is picked.
    placeholder: string;
    values: string[];
    multiple?: boolean;
    dimension: string;
    // The metrics views to read the dimension's values from.
    metricsViewNames: string[];
    // A fixed list to pick from instead of the dimension's values, e.g. the allowed values.
    choices?: string[];
    timeStart?: string;
    timeEnd?: string;
    onChange: (values: string[]) => void;
  } = $props();

  const client = useRuntimeClient();

  let open = $state(false);
  let searchText = $state("");

  let queried = $derived(!choices?.length);
  let searchQuery = $derived(
    useDimensionSearch(client, queried ? metricsViewNames : [], dimension, {
      mode: DimensionFilterMode.Select,
      searchText,
      values,
      timeStart,
      timeEnd,
      enabled: queried && open && !!dimension,
    }),
  );
  // Values are written to the YAML as text; a null has no place in a list of them.
  let offered = $derived.by(() => {
    const found: unknown[] = queried
      ? ($searchQuery.data ?? values)
      : (choices ?? []).filter((c) =>
          c.toLowerCase().includes(searchText.toLowerCase()),
        );
    // The values already picked come first, so they don't hide among hundreds of others.
    const all = [
      ...new Set(
        found.filter((v) => v !== null && v !== undefined).map(String),
      ),
    ];
    return [
      ...all.filter((v) => values.includes(v)),
      ...all.filter((v) => !values.includes(v)),
    ];
  });

  function toggle(value: string) {
    if (!multiple) {
      onChange(values.includes(value) ? [] : [value]);
      open = false;
    } else if (values.includes(value)) {
      onChange(values.filter((v) => v !== value));
    } else {
      onChange([...values, value]);
    }
  }
</script>

<div class="flex flex-col gap-y-1">
  <InputLabel {id} capitalize={false} {label} {hint} optional />
  <DropdownMenu.Root bind:open>
    <DropdownMenu.Trigger>
      {#snippet child({ props })}
        <button
          {...props}
          {id}
          type="button"
          class="trigger"
          class:empty={!values.length}
          disabled={!dimension}
        >
          <span class="truncate">
            {values.length ? values.join(", ") : placeholder}
          </span>
          <ChevronDown size="14px" class="flex-none" />
        </button>
      {/snippet}
    </DropdownMenu.Trigger>
    <DropdownMenu.Content
      align="start"
      sameWidth
      class="max-h-72 overflow-y-auto"
    >
      <input
        class="search"
        type="text"
        placeholder={m.canvas_control_search()}
        aria-label={m.canvas_control_search()}
        bind:value={searchText}
        onkeydown={(e) => {
          // Typing must not move through the menu's items, but Escape still closes it.
          if (e.key !== "Escape") e.stopPropagation();
        }}
      />
      {#if queried && $searchQuery.isLoading}
        <div role="status" class="note">{m.common_loading()}</div>
      {:else if queried && $searchQuery.error}
        <div role="alert" class="note">{m.canvas_control_load_error()}</div>
      {:else}
        {#each offered as value (value)}
          <DropdownMenu.CheckboxItem
            closeOnSelect={!multiple}
            checked={values.includes(value)}
            onCheckedChange={() => toggle(value)}
          >
            {value}
          </DropdownMenu.CheckboxItem>
        {:else}
          <div class="note">{m.canvas_control_no_values()}</div>
        {/each}
      {/if}
      {#if values.length}
        <DropdownMenu.Separator />
        <DropdownMenu.Item onclick={() => onChange([])}>
          {m.common_clear_selection()}
        </DropdownMenu.Item>
      {/if}
    </DropdownMenu.Content>
  </DropdownMenu.Root>
</div>

<style lang="postcss">
  .trigger {
    @apply flex h-8 w-full items-center justify-between gap-x-2 px-2;
    @apply rounded-sm border bg-surface-background text-xs text-fg-primary;
  }

  .trigger.empty {
    @apply text-fg-secondary;
  }

  .trigger:disabled {
    @apply cursor-not-allowed opacity-50;
  }

  .search {
    @apply mb-1 h-7 w-full rounded-sm border bg-surface-background px-2 text-xs;
  }

  .note {
    @apply px-2 py-1 text-xs text-fg-secondary;
  }
</style>
