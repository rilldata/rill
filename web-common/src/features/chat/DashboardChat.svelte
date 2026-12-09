<script lang="ts">
  import { featureFlags } from "../feature-flags";
  import SidebarChat from "./layouts/sidebar/SidebarChat.svelte";
  import {
    dashboardChatActions,
    dashboardChatOpen,
  } from "./layouts/sidebar/sidebar-store";
  import ThemeProvider from "@rilldata/web-common/features/dashboards/ThemeProvider.svelte";
  import { activeDashboardTheme } from "@rilldata/web-common/features/themes/active-dashboard-theme";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { toStore } from "svelte/store";
  import {
    type ChatConfig,
    ToolName,
  } from "@rilldata/web-common/features/chat/core/types.ts";
  import { createDashboardPromptsStore } from "@rilldata/web-common/features/chat/core/suggested-prompts/suggested-prompts.ts";
  import {
    DashboardChatContext,
    type DashboardChatResource,
  } from "./DashboardChatContext.svelte.ts";
  import { page } from "$app/state";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { untrack } from "svelte";

  let { resource }: { resource: DashboardChatResource } = $props();

  const runtimeClient = useRuntimeClient();
  const { dashboardChat } = featureFlags;

  let chatOpen = $derived($dashboardChat && $dashboardChatOpen);
  // Callers build `resource` inline, so it is a new object whenever their page state changes.
  // Derived from its fields so that only a different dashboard rebuilds the context and the prompts.
  let kind = $derived(resource.kind);
  let name = $derived(resource.name);
  let dashboardResource = $derived({ kind, name });

  // Built in an effect rather than a `$derived`: the constructor subscribes to queries, which need a teardown,
  // and a cached response writes state synchronously while it is being built.
  let chatContext = $state.raw<DashboardChatContext | undefined>(undefined);
  $effect(() => {
    if (!chatOpen) return;
    const resource = dashboardResource;
    // Only the resource and the open state should rebuild the context, not the state the constructor reads.
    const context = untrack(
      () => new DashboardChatContext(runtimeClient, resource),
    );
    chatContext = context;
    return () => {
      context.cleanup();
      chatContext = undefined;
    };
  });

  // Re-runs for a new context too, so it starts from the current url.
  $effect(() => {
    const context = chatContext;
    const urlParams = page.url.searchParams;
    // Applying the params reads and writes the managers' state, which must not re-run this effect.
    untrack(() => context?.setUrlParams(urlParams));
  });

  // Created once, so the chat keeps its state when navigating to another dashboard.
  const chatConfig: ChatConfig = {
    agent: ToolName.ANALYST_AGENT,
    additionalContextStoreGetter: () =>
      toStore(() =>
        chatContext
          ? { analystAgentContext: chatContext.analystAgentContext }
          : {},
      ),
    suggestedPromptsStoreGetter: (client) =>
      createDashboardPromptsStore(
        client,
        toStore(() => dashboardResource),
      ),
    emptyChatLabel: m.chat_happy_to_explore(),
    placeholder: m.chat_placeholder_analyst(),
    minChatHeight: "min-h-[4rem]",
  };
</script>

{#if chatOpen}
  <ThemeProvider theme={$activeDashboardTheme} applyLayout={false}>
    <SidebarChat
      config={chatConfig}
      actions={dashboardChatActions}
      surface="dashboard"
    />
  </ThemeProvider>
{/if}
