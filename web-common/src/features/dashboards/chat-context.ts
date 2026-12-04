import {
  type ChatConfig,
  ToolName,
} from "@rilldata/web-common/features/chat/core/types.ts";
import { getExploreNameStore } from "@rilldata/web-common/features/dashboards/nav-utils.ts";
import { useStableExploreState } from "@rilldata/web-common/features/dashboards/stores/dashboard-stores.ts";
import { isExpressionEmpty } from "@rilldata/web-common/features/dashboards/stores/filter-utils.ts";
import { createStableTimeControlStoreFromName } from "@rilldata/web-common/features/dashboards/time-controls/time-control-store.ts";
import {
  createProjectPromptsStore,
  resolveSuggestedPrompts,
} from "@rilldata/web-common/features/chat/core/suggested-prompts/suggested-prompts.ts";
import {
  ResourceKind,
  useResource,
} from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
import type {
  RuntimeServiceCompleteStreamingBody,
  V1AIPrompt,
  V1AnalystAgentContext,
} from "@rilldata/web-common/runtime-client";
import type { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient";
import { derived, type Readable } from "svelte/store";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

export function createDashboardChatConfig(client: RuntimeClient): ChatConfig {
  const activeExploreContextStore = getActiveExploreContext(client);
  return {
    agent: ToolName.ANALYST_AGENT,
    additionalContextStoreGetter: () => activeExploreContextStore,
    suggestedPromptsStoreGetter: getExploreSuggestedPrompts,
    emptyChatLabel: m.chat_happy_to_explore(),
    placeholder: m.chat_placeholder_analyst(),
    minChatHeight: "min-h-[4rem]",
  };
}

/**
 * Creates a store with the starter prompts for the active explore:
 * its configured `ai_prompts`, else the project's `ai_prompts` from rill.yaml. Empty when neither is configured.
 */
function getExploreSuggestedPrompts(
  client: RuntimeClient,
): Readable<V1AIPrompt[]> {
  const exploreNameStore = getExploreNameStore();
  const projectPromptsStore = createProjectPromptsStore(client);

  return derived(
    [exploreNameStore, projectPromptsStore],
    ([exploreName, projectPrompts], set) => {
      // Pass the query client explicitly: this callback re-runs outside component initialization, where getContext is unavailable.
      const exploreQuery = useResource(
        client,
        exploreName,
        ResourceKind.Explore,
        undefined,
        queryClient,
      );
      return exploreQuery.subscribe((res) => {
        const explore = res.data?.explore;
        set(
          resolveSuggestedPrompts([
            explore?.state?.validSpec?.aiPrompts ?? explore?.spec?.aiPrompts,
            projectPrompts,
          ]),
        );
      });
    },
    [] as V1AIPrompt[],
  );
}

/**
 * Creates a store that contains the active explore context sent to the Complete API.
 * It returns RuntimeServiceCompleteStreamingBody with V1AnalystAgentContext that is passed to the API.
 */
function getActiveExploreContext(
  client: RuntimeClient,
): Readable<Partial<RuntimeServiceCompleteStreamingBody>> {
  const exploreNameStore = getExploreNameStore();

  const exploreState = useStableExploreState(exploreNameStore);
  const timeControlsStore = createStableTimeControlStoreFromName(
    client,
    exploreNameStore,
  );

  return derived(
    [exploreNameStore, exploreState, timeControlsStore],
    ([exploreName, exploreState, timeControlsStore]) => {
      const analystAgentContext: V1AnalystAgentContext = {
        explore: exploreName,
      };

      if (
        timeControlsStore.selectedTimeRange?.start &&
        timeControlsStore.selectedTimeRange?.end
      ) {
        analystAgentContext.timeStart =
          timeControlsStore.selectedTimeRange.start.toISOString();
        analystAgentContext.timeEnd =
          timeControlsStore.selectedTimeRange.end.toISOString();
      }

      if (
        exploreState?.visibleDimensions.length &&
        !exploreState?.allDimensionsVisible
      ) {
        analystAgentContext.dimensions = exploreState.visibleDimensions;
      }

      if (
        exploreState?.visibleMeasures.length &&
        !exploreState?.allMeasuresVisible
      ) {
        analystAgentContext.measures = exploreState.visibleMeasures;
      }

      const filterIsAvailable = !isExpressionEmpty(exploreState?.whereFilter);
      if (filterIsAvailable) {
        analystAgentContext.where = exploreState?.whereFilter;
      }

      return {
        analystAgentContext,
      } satisfies Partial<RuntimeServiceCompleteStreamingBody>;
    },
  );
}
