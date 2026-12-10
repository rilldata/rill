<script lang="ts">
  import { page } from "$app/stores";
  import DashboardChat from "@rilldata/web-common/features/chat/DashboardChat.svelte";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
</script>

<div class="flex h-full overflow-hidden">
  <div class="flex-1 overflow-hidden">
    <slot />
  </div>
  <DashboardChat
    resource={{ kind: ResourceKind.Explore, name: $page.params.name ?? "" }}
  />
</div>
