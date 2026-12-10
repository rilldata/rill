<script lang="ts">
  import * as DropdownMenu from "@rilldata/web-common/components/dropdown-menu";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { ArrowLeftRight } from "lucide-svelte";

  // The last item of a field input's menu: instead of a fixed field, viewers pick among fields
  // the author chooses (see FieldControlRow).
  let {
    multiple = false,
    onSelect,
  }: {
    // Whether the input holds a list of fields.
    multiple?: boolean;
    onSelect: () => void;
  } = $props();
</script>

<DropdownMenu.Separator class="my-0" />
<DropdownMenu.Item
  class="mx-1 my-1 flex flex-col items-start gap-y-0"
  onclick={onSelect}
>
  <span class="flex items-center gap-x-1.5 font-medium text-primary-600">
    <ArrowLeftRight size="12px" />
    {m.canvas_field_control_let_viewers_pick()}
  </span>
  <span class="text-[11px] text-fg-secondary">
    {multiple
      ? m.canvas_field_control_let_viewers_pick_hint_multiple()
      : m.canvas_field_control_let_viewers_pick_hint_single()}
  </span>
</DropdownMenu.Item>
