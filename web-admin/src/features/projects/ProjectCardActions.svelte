<script lang="ts">
  import * as Dropdown from "@rilldata/web-common/components/dropdown-menu";
  import ThreeDot from "@rilldata/web-common/components/icons/ThreeDot.svelte";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import FeatherEditIcon from "@rilldata/web-common/components/icons/FeatherEditIcon.svelte";
  import PencilIcon from "@rilldata/web-common/components/icons/PencilIcon.svelte";
  import Trash from "@rilldata/web-common/components/icons/Trash.svelte";
  import { ShareIcon } from "lucide-svelte";

  let {
    organization,
    project,
    open = $bindable(false),
    canEdit = false,
    canManage = false,
    canShare = false,
    onEdit,
    onRename,
    onDelete,
  }: {
    organization: string;
    project: string;
    open?: boolean;
    canEdit?: boolean;
    canManage?: boolean;
    canShare?: boolean;
    onEdit?: () => void;
    onRename: () => void;
    onDelete: () => void;
  } = $props();
</script>

{#if canEdit || canManage || canShare}
  <Dropdown.Root bind:open>
    <Dropdown.Trigger>
      <ThreeDot size="16px" />
    </Dropdown.Trigger>
    <Dropdown.Content class="w-48" align="start" side="right">
      {#if canEdit}
        <Dropdown.Item class="text-sm" onclick={() => onEdit?.()}>
          <FeatherEditIcon />
          {m.project_edit()}
        </Dropdown.Item>
      {/if}
      {#if canManage}
        <Dropdown.Item class="text-sm" onclick={onRename}>
          <PencilIcon />
          {m.project_rename()}
        </Dropdown.Item>
      {/if}
      {#if canShare}
        <Dropdown.Item
          href="/{organization}/{project}/-/dashboards?share=true"
          class="text-sm"
        >
          <ShareIcon size={14} />
          {m.project_share()}
        </Dropdown.Item>
      {/if}
      {#if canManage}
        <Dropdown.Item class="text-sm text-destructive" onclick={onDelete}>
          <Trash />
          {m.project_delete()}
        </Dropdown.Item>
      {/if}
    </Dropdown.Content>
  </Dropdown.Root>
{/if}
