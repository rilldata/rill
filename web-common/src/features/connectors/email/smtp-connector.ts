import { Code, ConnectError } from "@connectrpc/connect";
import type { QueryClient } from "@tanstack/query-core";
import { maybeInitProject } from "@rilldata/web-common/features/add-data/manager/steps/connector.ts";
import type { EnvEditSession } from "@rilldata/web-common/features/env-management/env-edit-session.ts";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import {
  getRuntimeServiceGetFileQueryKey,
  runtimeServiceGetFile,
  runtimeServicePutFile,
} from "../../../runtime-client";
import type { RuntimeClient } from "../../../runtime-client/v2";
import { getFileAPIPathFromNameAndType } from "../../entity-management/entity-mappers";
import { EntityType } from "../../entity-management/types";

export type SmtpTLSMode = "starttls" | "tls";

/**
 * A provider preset fills the host, port, encryption and username of the SMTP connector form.
 */
export interface SmtpPreset {
  id: string;
  /** Provider name, or empty for the "other SMTP server" preset. */
  name: string;
  host: string;
  port: number;
  tlsMode: SmtpTLSMode;
  /** Username the provider always uses, such as SendGrid's "apikey". */
  username: string;
  usernameHint: () => string;
  passwordHint: () => string;
  /** Guidance shown under the provider picker. */
  note?: () => string;
}

export const SMTP_PRESETS: SmtpPreset[] = [
  {
    id: "sendgrid",
    name: "SendGrid",
    host: "smtp.sendgrid.net",
    port: 587,
    tlsMode: "starttls",
    username: "apikey",
    usernameHint: () => m.smtp_connector_hint_username_sendgrid(),
    passwordHint: () => m.smtp_connector_hint_password_sendgrid(),
  },
  {
    id: "ses",
    name: "Amazon SES",
    host: "email-smtp.us-east-1.amazonaws.com",
    port: 587,
    tlsMode: "starttls",
    username: "",
    usernameHint: () => m.smtp_connector_hint_username_ses(),
    passwordHint: () => m.smtp_connector_hint_password_ses(),
    note: () => m.smtp_connector_note_ses(),
  },
  {
    id: "postmark",
    name: "Postmark",
    host: "smtp.postmarkapp.com",
    port: 587,
    tlsMode: "starttls",
    username: "",
    usernameHint: () => m.smtp_connector_hint_username_postmark(),
    passwordHint: () => m.smtp_connector_hint_password_postmark(),
  },
  {
    id: "mailgun",
    name: "Mailgun",
    host: "smtp.mailgun.org",
    port: 587,
    tlsMode: "starttls",
    username: "",
    usernameHint: () => m.smtp_connector_hint_username_mailgun(),
    passwordHint: () => m.smtp_connector_hint_password_mailgun(),
  },
  {
    id: "google",
    name: "Google Workspace",
    host: "smtp.gmail.com",
    port: 587,
    tlsMode: "starttls",
    username: "",
    usernameHint: () => m.smtp_connector_hint_username_mailbox(),
    passwordHint: () => m.smtp_connector_hint_password_google(),
  },
  {
    id: "other",
    name: "",
    host: "",
    port: 587,
    tlsMode: "starttls",
    username: "",
    usernameHint: () => m.smtp_connector_hint_username_other(),
    passwordHint: () => m.smtp_connector_hint_password_other(),
  },
];

/** Values of the SMTP connector form. */
export interface SmtpConnectorValues {
  host: string;
  port: string;
  tlsMode: SmtpTLSMode;
  username: string;
  password: string;
  from: string;
  fromName: string;
}

/**
 * Connector properties for testing a connector before it's saved,
 * in the shape of the `smtp` driver's config.
 */
export function smtpConnectorProperties(
  values: SmtpConnectorValues,
): Record<string, string | number> {
  const props: Record<string, string | number> = {
    host: values.host.trim(),
    port: Number(values.port) || 587,
    tls_mode: values.tlsMode,
    from: values.from.trim(),
  };
  if (values.username) props.username = values.username;
  if (values.password) props.password = values.password;
  if (values.fromName.trim()) props.from_name = values.fromName.trim();
  return props;
}

/**
 * Generates the connector file of an SMTP connector.
 * The password goes to .env through the edit session; the file references it.
 */
export function generateSmtpConnectorYAML(
  values: SmtpConnectorValues,
  envEditSession: EnvEditSession,
): string {
  envEditSession.startEdit();
  const lines = [
    "# Connector YAML",
    "# Reference documentation: https://docs.rilldata.com/developers/build/connectors/services/smtp",
    "",
    "type: connector",
    "",
    "driver: smtp",
    `host: ${yamlString(values.host.trim())}`,
    `port: ${Number(values.port) || 587}`,
    `tls_mode: ${values.tlsMode}`,
  ];
  if (values.username) {
    lines.push(`username: ${yamlString(values.username)}`);
  }
  if (values.password) {
    const entry = envEditSession.acquire("password", values.password);
    lines.push(`password: "{{ .env.${entry.mappedEnvVarName} }}"`);
  }
  lines.push(`from: ${yamlString(values.from.trim())}`);
  lines.push(`from_name: ${yamlString(values.fromName.trim())}`);
  return lines.join("\n") + "\n";
}

/**
 * Sets the `email_connector` key in rill.yaml, which sends every report and alert email through the connector.
 * It uses a regex to preserve comments and formatting.
 */
export function replaceEmailConnectorInYAML(
  blob: string,
  connector: string,
): string {
  const line = `email_connector: ${yamlString(connector)}`;
  const regex = /^email_connector:.*$/m;
  if (regex.test(blob)) {
    return blob.replace(regex, line);
  }
  const separator = blob === "" ? "" : blob.endsWith("\n") ? "\n" : "\n\n";
  return `${blob}${separator}${line}\n`;
}

/** Codes of the errors the runtime returns when it refuses to write a file, so the file wasn't written. */
const REFUSED_WRITE_CODES = new Set([
  Code.InvalidArgument,
  Code.AlreadyExists,
  Code.FailedPrecondition,
  Code.PermissionDenied,
  Code.Unauthenticated,
]);

/**
 * Saves an SMTP connector: writes the password to .env and the connector file.
 * Returns the path of the connector file.
 */
export async function saveSmtpConnector(
  client: RuntimeClient,
  name: string,
  values: SmtpConnectorValues,
  envEditSession: EnvEditSession,
): Promise<string> {
  await maybeInitProject(client);

  const yaml = generateSmtpConnectorYAML(values, envEditSession);
  await envEditSession.commit();

  const path = getFileAPIPathFromNameAndType(name, EntityType.Connector);
  try {
    await runtimeServicePutFile(client, {
      path,
      blob: yaml,
      create: true,
      createOnly: true,
    });
  } catch (e) {
    // If the runtime refused the write, nothing references the password, so it's removed from .env again.
    // It's kept if the outcome is unknown, such as when the response was lost, since the file may have been written.
    if (REFUSED_WRITE_CODES.has(ConnectError.from(e).code)) {
      await envEditSession.rollback().catch(() => {});
    }
    throw e;
  }
  return path;
}

/**
 * Makes a connector the project's email connector in rill.yaml, which sends every report and alert email through it.
 * It's separate from saveSmtpConnector, so it can be retried on its own after the connector is saved.
 */
export async function setProjectEmailConnector(
  client: RuntimeClient,
  queryClient: QueryClient,
  name: string,
): Promise<void> {
  const rillYAML = await queryClient.fetchQuery({
    queryKey: getRuntimeServiceGetFileQueryKey(client.instanceId, {
      path: "rill.yaml",
    }),
    queryFn: () => runtimeServiceGetFile(client, { path: "rill.yaml" }),
  });
  await runtimeServicePutFile(client, {
    path: "rill.yaml",
    blob: replaceEmailConnectorInYAML(rillYAML.blob ?? "", name),
    create: true,
    createOnly: false,
  });
}

/**
 * Formats a string as a YAML scalar, quoting it unless it's a plain word, host name or email address.
 */
function yamlString(value: string): string {
  if (
    /^[A-Za-z_][\w.@+-]*$/.test(value) &&
    !/^(true|false|null|yes|no|on|off|~)$/i.test(value)
  ) {
    return value;
  }
  return JSON.stringify(value);
}
