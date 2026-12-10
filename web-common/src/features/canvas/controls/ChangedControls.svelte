<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  // Ends a level's control bar when some of its controls are off their defaults, and lets
  // viewers go back.
  let { onReset }: { onReset: () => void } = $props();
</script>

<div class="changed-controls">
  <span class="truncate" title={m.canvas_controls_changed()}>
    {m.canvas_controls_changed()}
  </span>
  <button type="button" onclick={onReset}>
    {m.canvas_controls_reset_all()}
  </button>
</div>

<style lang="postcss">
  /* On the bar's line when there is room, right-aligned on a line of its own otherwise. The
     text gives way first, and the reset link never shrinks. */
  .changed-controls {
    @apply ml-auto flex items-center gap-x-2;
    @apply text-xs text-fg-secondary;
    flex: 0 1 auto;
  }

  span {
    @apply min-w-0;
  }

  button {
    @apply flex-none whitespace-nowrap text-primary-600 font-medium;
  }

  button:hover {
    @apply underline;
  }
</style>
