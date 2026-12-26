<script context="module" lang="ts">
  import CaretDownIcon from "@rilldata/web-common/components/icons/CaretDownIcon.svelte";
  import DragList from "./DragList.svelte";
  import type {
    PivotChipData,
    PivotSidebarSection,
    PivotSidebarTarget,
    PivotTableMode,
  } from "./types";
</script>

<script lang="ts">
  import type { Action } from "svelte/action";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  // `title` is the stable, non-localized section identifier. It doubles as the
  // drag `zone` key (DragList compares zone === "Time"/"Measures"/"Dimensions"),
  // so it must NOT be localized. `label` is the localized header shown to the
  // user and defaults to `title` when omitted.
  export let title: PivotSidebarSection;
  export let label: string = title;
  export let items: PivotChipData[];
  export let registerTarget: Action<HTMLElement, PivotSidebarTarget>;
  export let collapsed = false;
  export let tableMode: PivotTableMode = "nest";
  // ephemeral measures: marks their chips with an fx icon and
  // exposes edit/delete actions next to the add-to-rows/columns icons.
  export let ephemeralMeasureNames: Set<string> = new Set();
  export let onEditEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;
  export let onDeleteEphemeralMeasure: ((id: string) => void) | undefined =
    undefined;

  function toggleCollapse() {
    collapsed = !collapsed;
  }
</script>

<div class="container">
  <div class="flex gap-1 w-full items-center flex-none">
    <button class="flex gap-1 items-center min-w-0" onclick={toggleCollapse}>
      <span class="header">{label}</span>
      <div class="transition-transform" class:-rotate-180={!collapsed}>
        <CaretDownIcon size="12px" />
      </div>
    </button>
    <slot name="header-action" />
  </div>

  {#if !collapsed}
    <div class="w-full h-fit overflow-x-hidden px-[2px] mt-2">
      {#if items.length}
        <DragList
          {items}
          zone={title}
          {registerTarget}
          {tableMode}
          {ephemeralMeasureNames}
          {onEditEphemeralMeasure}
          {onDeleteEphemeralMeasure}
        />
      {:else}
        <p class="text-fg-secondary my-1">
          {m.dashboard_no_available_fields()}
        </p>
      {/if}
    </div>
  {/if}
</div>

<style lang="postcss">
  .container {
    @apply py-3 px-4;
    @apply flex flex-col gap-1 items-start;
    @apply w-full;
    @apply border-b h-fit;
  }

  .container:last-of-type {
    @apply border-b-0;
  }

  .header {
    @apply uppercase font-semibold text-[10px];
  }
</style>
