<script lang="ts">
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import { Languages } from "lucide-svelte";
  import {
    buildTranslation,
    parseTranslation,
    resolveTranslationDefaults,
  } from "./translation-template";

  /**
   * Input for a translatable field whose raw value uses templating, such as `{{ t "key" "Default" }}`.
   * By default it shows and edits the default value, keeping the translation key;
   * the switch shows the raw template instead.
   */
  let {
    id,
    label,
    hint = "",
    optional = false,
    multiline = false,
    value = $bindable(""),
  }: {
    id: string;
    label: string;
    hint?: string;
    optional?: boolean;
    multiline?: boolean;
    value: string;
  } = $props();

  let showRaw = $state(false);

  // Set if the value is exactly one call to "t", in which case its default can be edited directly
  const translation = $derived(parseTranslation(value));
  // What viewers see without a translation for their locale, if it can be resolved client-side
  const resolvedDefault = $derived(resolveTranslationDefaults(value));
</script>

<div class="flex flex-col gap-y-1">
  <div class="flex items-center justify-between gap-x-2">
    <InputLabel {id} {label} {hint} {optional} capitalize={false} />
    <div class="flex items-center gap-x-1.5 text-xs text-fg-secondary">
      <label for="{id}-raw">Raw</label>
      <Switch id="{id}-raw" small bind:checked={showRaw} />
    </div>
  </div>

  {#if showRaw}
    <Input
      id="{id}-raw-input"
      textClass="text-sm"
      fontFamily={`"Source Code Variable", monospace`}
      {multiline}
      bind:value
    />
  {:else if translation}
    <Input
      {id}
      textClass="text-sm"
      {multiline}
      placeholder={translation.key}
      value={translation.defaultValue ?? ""}
      onInput={(newValue: string) => {
        value = buildTranslation({
          key: translation.key,
          defaultValue: newValue || undefined,
        });
      }}
    />
  {:else}
    <Input
      {id}
      textClass="text-sm"
      {multiline}
      disabled
      value={resolvedDefault ?? ""}
      placeholder="Preview unavailable"
    />
  {/if}

  <p class="flex items-center gap-x-1 text-xs text-fg-muted">
    <Languages size="12px" class="flex-none" />
    {#if showRaw}
      Uses translations from <code>locales/</code>
    {:else if translation}
      Default value for translation key <code>{translation.key}</code>
    {:else}
      Combines translations with other text; switch to raw to edit
    {/if}
  </p>
</div>
