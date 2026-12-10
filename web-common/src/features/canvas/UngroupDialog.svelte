<script lang="ts">
  import * as AlertDialog from "@rilldata/web-common/components/alert-dialog";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";

  // Asks to confirm ungrouping a container that has viewer controls, which only exist on the
  // container and go with it. It's open while mounted.
  let {
    controls,
    onConfirm,
    onCancel,
  }: {
    // How many viewer controls the container has.
    controls: number;
    onConfirm: () => void;
    onCancel: () => void;
  } = $props();
</script>

<AlertDialog.Confirmation
  open
  onOpenChange={(open) => {
    if (!open) onCancel();
  }}
  title={m.canvas_ungroup_container_title()}
  description={m.canvas_ungroup_container_description({ count: controls })}
  confirmLabel={m.canvas_container_ungroup()}
  confirmType="destructive"
  {onConfirm}
/>
