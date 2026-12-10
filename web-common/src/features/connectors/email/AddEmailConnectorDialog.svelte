<!--
  Adds an SMTP connector, which sends report and alert emails from the project's own domain.
-->
<script lang="ts">
  import * as AlertDialog from "@rilldata/web-common/components/alert-dialog";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import SmtpConnectorForm from "./SmtpConnectorForm.svelte";

  let { open = $bindable(false) }: { open?: boolean } = $props();
</script>

<AlertDialog.Root bind:open>
  <AlertDialog.Content class="max-h-[90vh] max-w-xl overflow-y-auto">
    <AlertDialog.Title>{m.smtp_connector_dialog_title()}</AlertDialog.Title>
    <AlertDialog.Description>
      {m.smtp_connector_dialog_description()}
    </AlertDialog.Description>
    <!-- The content only mounts while the dialog is open, so the form starts fresh each time. -->
    <SmtpConnectorForm onClose={() => (open = false)} />
  </AlertDialog.Content>
</AlertDialog.Root>
