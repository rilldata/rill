<!--
  Form of AddEmailConnectorDialog: provider presets, the connector's properties,
  the option to send every report and alert email through it, and a test send before saving.
-->
<script lang="ts">
  import * as AlertDialog from "@rilldata/web-common/components/alert-dialog";
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import Checkbox from "@rilldata/web-common/components/forms/Checkbox.svelte";
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import Radio from "@rilldata/web-common/components/forms/Radio.svelte";
  import { fileArtifacts } from "@rilldata/web-common/features/entity-management/file-artifacts";
  import { getName } from "@rilldata/web-common/features/entity-management/name-utils";
  import { ResourceKind } from "@rilldata/web-common/features/entity-management/resource-selectors";
  import { EnvEditSession } from "@rilldata/web-common/features/env-management/env-edit-session.ts";
  import { getEnvFileStore } from "@rilldata/web-common/features/env-management/env-file-store.ts";
  import { smtpSchema } from "@rilldata/web-common/features/templates/schemas/smtp";
  import { navigateToFile } from "@rilldata/web-common/layout/navigation/editor-routing";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { createRuntimeServiceGetInstance } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { useQueryClient } from "@tanstack/svelte-query";
  import { ExternalLinkIcon } from "lucide-svelte";
  import SmtpSendTest from "./SmtpSendTest.svelte";
  import {
    SMTP_PRESETS,
    saveSmtpConnector,
    setProjectEmailConnector,
    smtpConnectorProperties,
    type SmtpConnectorValues,
    type SmtpPreset,
  } from "./smtp-connector";

  let { onClose }: { onClose: () => void } = $props();

  const runtimeClient = useRuntimeClient();
  const queryClient = useQueryClient();
  const envStore = getEnvFileStore();
  const instanceQuery = createRuntimeServiceGetInstance(runtimeClient, {
    sensitive: true,
  });

  const connectorNames = fileArtifacts.getNamesForKind(ResourceKind.Connector);
  // Example values, which aren't translated.
  const hostPlaceholder = "smtp.example.com";
  const fromPlaceholder = "reports@example.com";
  const fromNamePlaceholder = "Acme Analytics";
  const docsUrl =
    "https://docs.rilldata.com/developers/build/connectors/services/smtp";
  const encryptionOptions = [
    {
      value: "starttls",
      label: m.smtp_connector_encryption_starttls(),
      description: m.smtp_connector_encryption_starttls_description(),
    },
    {
      value: "tls",
      label: m.smtp_connector_encryption_tls(),
      description: m.smtp_connector_encryption_tls_description(),
    },
  ];

  let preset = $state<SmtpPreset>(SMTP_PRESETS[0]);
  let name = $state(getName("smtp", connectorNames));
  let values = $state<SmtpConnectorValues>(valuesForPreset(SMTP_PRESETS[0]));
  // Null until the user changes it; the default depends on whether the project already has an email connector.
  let useForAllEmailsChoice = $state<boolean | null>(null);
  let saving = $state(false);
  let error = $state("");
  // Set once the connector file is written, so saving again only retries the rill.yaml update.
  let saved = $state<{ name: string; path: string } | null>(null);

  let existingEmailConnector = $derived(
    $instanceQuery.data?.instance?.emailConnector ?? "",
  );
  // Until the project's email connector is known, the option is off by default, so it can't replace one by accident.
  let useForAllEmails = $derived(
    useForAllEmailsChoice ??
      ($instanceQuery.isSuccess && !existingEmailConnector),
  );
  let nameError = $derived(saved ? "" : validateName(name));
  let canSave = $derived(
    !nameError &&
      !!values.host.trim() &&
      /^\S+@\S+\.\S+$/.test(values.from.trim()) &&
      !!values.fromName.trim() &&
      // The SMTP server can't log in with a username but no password.
      (!values.username || !!values.password) &&
      // Setting the project's email connector waits until it's known whether that replaces one.
      (!useForAllEmails || $instanceQuery.isSuccess) &&
      !saving,
  );
  let testProperties = $derived(smtpConnectorProperties(values));

  function valuesForPreset(p: SmtpPreset): SmtpConnectorValues {
    return {
      host: p.host,
      port: String(p.port),
      tlsMode: p.tlsMode,
      username: p.username,
      password: "",
      from: "",
      fromName: "",
    };
  }

  function selectPreset(p: SmtpPreset) {
    preset = p;
    // Keep what the user typed that doesn't depend on the provider.
    values = {
      ...valuesForPreset(p),
      from: values.from,
      fromName: values.fromName,
    };
    error = "";
  }

  function validateName(value: string): string {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(value)) {
      return m.smtp_connector_name_invalid();
    }
    if (connectorNames.some((n) => n.toLowerCase() === value.toLowerCase())) {
      return m.smtp_connector_name_taken({ name: value });
    }
    return "";
  }

  async function save() {
    if (!canSave) return;
    saving = true;
    error = "";
    try {
      if (!saved) {
        // Wait for the first .env pull so the password gets a name that doesn't overwrite an existing secret.
        await envStore.whenReady();
        const envEditSession = new EnvEditSession(envStore, name, smtpSchema);
        const path = await saveSmtpConnector(
          runtimeClient,
          name,
          $state.snapshot(values),
          envEditSession,
        );
        saved = { name, path };
      }
      if (useForAllEmails) {
        await setProjectEmailConnector(runtimeClient, queryClient, saved.name);
      }
    } catch (e) {
      const message =
        e instanceof Error ? e.message : m.smtp_connector_save_failed();
      error = saved
        ? m.smtp_connector_default_failed({ name: saved.name, error: message })
        : message;
      return;
    } finally {
      saving = false;
    }
    await navigateToFile(`/${saved.path}`);
    onClose();
  }
</script>

<div class="flex flex-col gap-y-4">
  <div class="flex flex-col gap-y-2">
    <div class="flex items-center justify-between">
      <span class="text-sm font-medium">{m.smtp_connector_provider()}</span>
      <a
        href={docsUrl}
        rel="noreferrer noopener"
        target="_blank"
        class="inline-flex items-center gap-1 text-sm text-primary-500 hover:text-primary-600 hover:underline"
      >
        {m.smtp_connector_view_docs()}
        <ExternalLinkIcon size="14px" />
      </a>
    </div>
    <div class="flex flex-wrap gap-1.5" role="radiogroup">
      {#each SMTP_PRESETS as p (p.id)}
        <button
          type="button"
          role="radio"
          aria-checked={preset.id === p.id}
          disabled={!!saved}
          class={[
            "rounded-[2px] border px-2 py-1 text-xs disabled:cursor-not-allowed disabled:opacity-50",
            preset.id === p.id
              ? "border-primary-500 bg-primary-50 text-primary-700"
              : "text-fg-secondary hover:bg-surface-hover",
          ]}
          onclick={() => selectPreset(p)}
        >
          {p.name || m.smtp_connector_provider_other()}
        </button>
      {/each}
    </div>
    {#if preset.note}
      <p class="text-xs text-fg-muted">{preset.note()}</p>
    {/if}
  </div>

  <Input
    id="smtp-connector-name"
    label={m.smtp_connector_name()}
    disabled={!!saved}
    bind:value={name}
    errors={nameError}
    alwaysShowError
  />

  <div class="grid grid-cols-[1fr_6rem] gap-x-3">
    <Input
      id="smtp-connector-host"
      label={m.smtp_connector_host()}
      placeholder={hostPlaceholder}
      disabled={!!saved}
      bind:value={values.host}
    />
    <Input
      id="smtp-connector-port"
      label={m.smtp_connector_port()}
      inputType="number"
      disabled={!!saved}
      bind:value={values.port}
    />
  </div>

  <div class="flex flex-col gap-y-2">
    <span class="text-sm font-medium">{m.smtp_connector_encryption()}</span>
    <Radio
      name="smtp-connector-encryption"
      options={encryptionOptions}
      disabled={!!saved}
      bind:value={values.tlsMode}
    />
  </div>

  <Input
    id="smtp-connector-username"
    label={m.smtp_connector_username()}
    hint={preset.usernameHint()}
    optional
    disabled={!!saved}
    bind:value={values.username}
  />
  <Input
    id="smtp-connector-password"
    label={m.smtp_connector_password()}
    hint={`${preset.passwordHint()} ${m.smtp_connector_password_env()}`}
    secret
    optional={!values.username}
    disabled={!!saved}
    bind:value={values.password}
  />
  <Input
    id="smtp-connector-from"
    label={m.smtp_connector_from()}
    placeholder={fromPlaceholder}
    disabled={!!saved}
    bind:value={values.from}
  />
  <Input
    id="smtp-connector-from-name"
    label={m.smtp_connector_from_name()}
    placeholder={fromNamePlaceholder}
    hint={m.smtp_connector_from_name_hint()}
    disabled={!!saved}
    bind:value={values.fromName}
  />

  <div class="flex flex-col gap-y-1">
    <Checkbox
      id="smtp-connector-use-for-all"
      checked={useForAllEmails}
      onCheckedChange={(checked) => (useForAllEmailsChoice = checked === true)}
      label={m.smtp_connector_use_for_all()}
      inverse
    />
    <p class="text-xs text-fg-muted">
      {existingEmailConnector && useForAllEmails
        ? m.smtp_connector_use_for_all_replaces({
            name: existingEmailConnector,
          })
        : m.smtp_connector_use_for_all_hint()}
    </p>
  </div>

  <SmtpSendTest
    properties={testProperties}
    disabled={!values.host.trim() ||
      !values.from.trim() ||
      !values.fromName.trim()}
  />

  {#if error}
    <p class="text-sm text-red-500">{error}</p>
  {/if}
</div>

<AlertDialog.Footer>
  <Button large type="secondary" disabled={saving} onClick={onClose}>
    {m.common_cancel()}
  </Button>
  <!-- A plain button instead of AlertDialog.Action, so the dialog stays open until the save completes. -->
  <Button large type="primary" disabled={!canSave} onClick={save}>
    {saving ? m.smtp_connector_saving() : m.smtp_connector_save()}
  </Button>
</AlertDialog.Footer>
