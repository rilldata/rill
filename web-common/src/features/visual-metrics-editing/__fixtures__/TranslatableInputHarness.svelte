<script lang="ts">
  import TranslatableInput from "../TranslatableInput.svelte";

  // Renders the input with a bound value, and the value itself so tests can observe updates
  let { value = $bindable() }: { value: string } = $props();
</script>

<TranslatableInput id="display-name" label="Display name" bind:value />
<pre data-testid="raw-value">{value}</pre>
