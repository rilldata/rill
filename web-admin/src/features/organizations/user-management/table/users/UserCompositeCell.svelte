<script lang="ts">
  import UserAttributesChip from "@rilldata/web-admin/components/users/UserAttributesChip.svelte";
  import AvatarListItem from "@rilldata/web-common/components/avatar/AvatarListItem.svelte";

  export let name: string;
  export let email: string;
  export let isCurrentUser: boolean;
  export let pendingAcceptance: boolean;
  export let photoUrl: string | null;
  export let role: string;
  export let attributes: Record<string, unknown> | undefined = undefined;
</script>

<div class="flex items-center gap-x-2">
  <AvatarListItem
    {name}
    {email}
    {isCurrentUser}
    {pendingAcceptance}
    {photoUrl}
    {role}
  />
  <UserAttributesChip {attributes} />
</div>
