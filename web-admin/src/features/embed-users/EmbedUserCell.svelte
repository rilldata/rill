<script lang="ts">
  import UserAttributesChip from "@rilldata/web-admin/components/users/UserAttributesChip.svelte";
  import Tag from "@rilldata/web-common/components/tag/Tag.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  let {
    externalUserId,
    email,
    attributes,
    deleting,
  }: {
    externalUserId: string;
    email: string | undefined;
    attributes: Record<string, unknown> | undefined;
    deleting: boolean;
  } = $props();
</script>

<div class="flex items-center gap-x-2 min-w-0">
  <div class="flex flex-col min-w-0">
    <span class="text-sm font-medium text-fg-primary truncate">
      {externalUserId}
    </span>
    {#if email}
      <span class="text-xs text-fg-secondary truncate">{email}</span>
    {/if}
  </div>
  {#if deleting}
    <Tag color="red" text={m.embed_users_deleting()} />
  {/if}
  <UserAttributesChip {attributes} />
</div>
