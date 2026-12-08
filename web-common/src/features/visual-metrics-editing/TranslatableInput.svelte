<script lang="ts">
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import Tooltip from "@rilldata/web-common/components/tooltip/Tooltip.svelte";
  import TooltipContent from "@rilldata/web-common/components/tooltip/TooltipContent.svelte";
  import { Languages } from "lucide-svelte";
  import { untrack } from "svelte";
  import { buildTranslation, parseTranslation } from "./translation-template";

  /**
   * Input for a translatable field whose raw value uses templating, such as `{{ t "key" "Default" }}`.
   * By default it shows and edits the default value, keeping the translation key;
   * the switch shows the raw template instead.
   * Values that aren't exactly one call to "t", such as ones mixing translations with other text, can only be edited raw.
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

  // Set if the value is exactly one call to "t", in which case its default can be edited directly
  const translation = $derived(parseTranslation(value));
  // Starts on for values that can only be edited raw,
  // so editing one into a single translation doesn't swap the input mid-edit
  let showRaw = $state(!parseTranslation(untrack(() => value)));
</script>

<div class="flex flex-col gap-y-1">
  <div class="flex items-center justify-between gap-x-2">
    <InputLabel {id} {label} {hint} {optional} capitalize={false} />
    <div class="flex items-center gap-x-1.5 text-xs text-fg-secondary">
      <Tooltip location="top" alignment="end" distance={8}>
        <div class="text-icon-muted">
          <Languages size="13px" />
        </div>
        <TooltipContent maxWidth="240px" slot="tooltip-content">
          {#if !translation}
            Uses translations from <code>locales/</code>; only editable raw
            since it isn't a single translation
          {:else if showRaw}
            Uses translations from <code>locales/</code>
          {:else}
            Default value for translation key <code>{translation.key}</code>
          {/if}
        </TooltipContent>
      </Tooltip>
      <label for="{id}-raw">Raw</label>
      <Switch
        id="{id}-raw"
        small
        disabled={!translation}
        bind:checked={showRaw}
      />
    </div>
  </div>

  {#if showRaw || !translation}
    <Input
      {id}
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
  {/if}
</div>
