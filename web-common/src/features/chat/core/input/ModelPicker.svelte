<!-- Picks the model and effort for a conversation, from the models the project's AI connector offers. -->
<script lang="ts">
  import {
    Popover,
    PopoverContent,
    PopoverTrigger,
  } from "@rilldata/web-common/components/popover";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
  import type { AIModel } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
  import { createRuntimeServiceListAIModels } from "@rilldata/web-common/runtime-client";
  import { RadioGroup } from "bits-ui";
  import { AlertTriangle, Check, ChevronDown } from "lucide-svelte";
  import type { Conversation } from "../conversation";
  import {
    effortForModel,
    effortLabel,
    effortShortLabel,
    hasModelChoice,
    rememberModelChoice,
    rememberedModelChoice,
    resolveModelChoice,
  } from "../model-choice";
  import { NEW_CONVERSATION_ID } from "../utils";

  let {
    conversation,
    disabled = false,
  }: {
    conversation: Conversation;
    disabled?: boolean;
  } = $props();

  let open = $state(false);

  // The conversation reads the same query's data when it sends a message (see Conversation.modelChoiceForPrompt).
  let modelsQuery = $derived(
    createRuntimeServiceListAIModels(
      conversation.runtimeClient,
      {},
      undefined,
      queryClient,
    ),
  );
  let models = $derived(
    hasModelChoice($modelsQuery.data) ? $modelsQuery.data : undefined,
  );
  let instanceId = $derived(conversation.runtimeClient.instanceId);

  let conversationQuery = $derived(conversation.getConversationQuery());
  let choiceStore = $derived(conversation.modelChoice);

  // A conversation keeps its own choice; a new one starts from the last choice made in the project.
  let stored = $derived.by(() => {
    const dto = $conversationQuery.data?.conversation;
    if (!dto && conversation.conversationId === NEW_CONVERSATION_ID) {
      return rememberedModelChoice(instanceId);
    }
    return { model: dto?.model || undefined, effort: dto?.effort || undefined };
  });

  let resolved = $derived(resolveModelChoice(models, $choiceStore, stored));
  let efforts = $derived(resolved?.model.efforts ?? []);
  let unavailableNotice = $derived(
    resolved?.unavailableModel
      ? m.chat_model_unavailable({
          model: resolved.unavailableModel,
          fallback: resolved.model.displayName || resolved.model.id || "",
        })
      : "",
  );

  function choose(model: AIModel, effort: string | undefined) {
    const choice = { model: model.id, effort };
    conversation.modelChoice.set(choice);
    rememberModelChoice(instanceId, choice);
  }

  // Arrow keys select as they move through a group, so choosing keeps the popover open.
  function chooseModel(id: string) {
    const model = models?.models?.find((m) => m.id === id);
    if (model) choose(model, effortForModel(model, resolved?.effort));
  }

  function chooseEffort(effort: string) {
    if (resolved) choose(resolved.model, effort);
  }
</script>

{#if models && resolved}
  <Popover bind:open>
    <PopoverTrigger
      class="model-picker-trigger"
      aria-label={m.chat_model_picker_label()}
      title={disabled
        ? m.chat_model_picker_streaming()
        : unavailableNotice || undefined}
      {disabled}
    >
      {#if resolved.unavailableModel}
        <AlertTriangle size="12px" class="text-yellow-600" />
      {/if}
      <span class="truncate">
        {resolved.model.displayName || resolved.model.id}
      </span>
      {#if resolved.effort}
        <span class="text-fg-muted" aria-hidden="true">·</span>
        <span class="shrink-0">{effortLabel(resolved.effort)}</span>
      {/if}
      <ChevronDown size="12px" class="shrink-0 text-fg-muted" />
    </PopoverTrigger>
    <PopoverContent align="end" side="top" class="w-60 p-1.5">
      {#if unavailableNotice}
        <p class="notice">{unavailableNotice}</p>
      {/if}
      {#if (models.models?.length ?? 0) > 1}
        <div class="label" id="model-picker-models">
          {m.chat_model_picker_model()}
        </div>
        <RadioGroup.Root
          value={resolved.model.id}
          onValueChange={chooseModel}
          aria-labelledby="model-picker-models"
          class="flex flex-col"
        >
          {#each models.models ?? [] as model (model.id)}
            <RadioGroup.Item
              value={model.id ?? ""}
              class="flex w-full items-center justify-between gap-x-2 px-2 py-1.5 rounded text-sm text-left text-fg-primary hover:bg-surface-hover outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {#snippet children({ checked })}
                <span class="truncate">{model.displayName || model.id}</span>
                {#if checked}
                  <Check size="14px" class="shrink-0 text-primary-600" />
                {/if}
              {/snippet}
            </RadioGroup.Item>
          {/each}
        </RadioGroup.Root>
      {/if}
      {#if efforts.length > 1}
        {#if (models.models?.length ?? 0) > 1}
          <div class="separator"></div>
        {/if}
        <div class="label" id="model-picker-efforts">
          {m.chat_model_picker_effort()}
        </div>
        <RadioGroup.Root
          value={resolved.effort ?? ""}
          onValueChange={chooseEffort}
          orientation="horizontal"
          aria-labelledby="model-picker-efforts"
          class="flex gap-0.5 mx-1 mt-0.5 mb-1 p-0.5 rounded-md bg-surface-muted"
        >
          {#each efforts as effort (effort)}
            <RadioGroup.Item
              value={effort}
              aria-label={effortLabel(effort)}
              title={effortLabel(effort)}
              class="flex-1 px-1 py-1 rounded text-xs text-fg-secondary whitespace-nowrap hover:text-fg-primary outline-none focus-visible:ring-2 focus-visible:ring-ring data-[state=checked]:bg-surface-base data-[state=checked]:text-fg-accent data-[state=checked]:font-medium data-[state=checked]:shadow-sm"
            >
              {effortShortLabel(effort)}
            </RadioGroup.Item>
          {/each}
        </RadioGroup.Root>
      {/if}
    </PopoverContent>
  </Popover>
{/if}

<style lang="postcss">
  :global(.model-picker-trigger) {
    @apply flex items-center gap-x-1 h-7 px-1.5 max-w-[220px] rounded;
    @apply text-xs text-fg-secondary;
  }

  :global(.model-picker-trigger:hover:not(:disabled)),
  :global(.model-picker-trigger[data-state="open"]) {
    @apply bg-surface-hover text-fg-primary;
  }

  :global(.model-picker-trigger:disabled) {
    @apply opacity-50 cursor-not-allowed;
  }

  .label {
    @apply px-2 pt-1 pb-0.5 text-xs font-medium text-fg-secondary;
  }

  .notice {
    @apply mx-1 mb-1 px-2 py-1.5 rounded text-xs text-fg-secondary bg-surface-subtle;
  }

  .separator {
    @apply h-px my-1 bg-border;
  }
</style>
