<script lang="ts">
  import type { Snippet } from "svelte";

  // Buttons joined into one pill, as the filter bar's time range: each button shares its border
  // with the next, and the ends are rounded. A button can sit inside a `display: contents`
  // wrapper, such as a tooltip or popover trigger.
  let { children, title }: { children: Snippet; title?: string } = $props();
</script>

<div class="pill-group" {title} data-horizontal-scroll>
  {@render children()}
</div>

<style lang="postcss">
  .pill-group {
    @apply flex w-fit;
    @apply h-[26px] rounded-full;
    /* The hidden y-axis keeps the pill clip; the x-axis scrolls when the
       flex row squeezes the pill below its content (phones), so trailing
       controls stay reachable instead of being clipped away.
       The scrollbar is hidden: a classic one would take ~15px of the 26px pill on Windows and Linux. */
    @apply overflow-x-auto overflow-y-hidden select-none;
    scrollbar-width: none;
  }

  .pill-group::-webkit-scrollbar {
    display: none;
  }

  .pill-group > :global(button),
  .pill-group > :global(:not(button) > button) {
    @apply border text-fg-primary -ml-px cursor-pointer;
    @apply px-2 flex items-center justify-center bg-surface-background;
  }

  .pill-group > :global(button:first-child),
  .pill-group > :global(:first-child > button:first-child) {
    @apply ml-0 pl-2.5 rounded-l-full;
  }

  .pill-group > :global(button:last-child),
  .pill-group > :global(:last-child > button:last-child) {
    @apply pr-2.5 rounded-r-full;
  }

  .pill-group > :global(button:focus),
  .pill-group > :global(:not(button) > button:focus) {
    @apply z-50;
  }

  .pill-group > :global(button:hover:not(:disabled)),
  .pill-group > :global(:not(button) > button:hover:not(:disabled)) {
    @apply bg-surface-hover;
  }
</style>
