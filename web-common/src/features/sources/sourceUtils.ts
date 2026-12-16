import { extractFileExtension } from "@rilldata/web-common/features/entity-management/file-path-utils";
import type { V1Source } from "@rilldata/web-common/runtime-client";
import type { PartialMessage } from "@bufbuild/protobuf";
import type { ConnectorDriver } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { sanitizeEntityName } from "../entity-management/name-utils";
import {
  assertPrintableName,
  escapeTemplateDelimiters,
} from "../connectors/connectors-utils";
import { getConnectorSchema } from "./modal/connector-schemas";
import {
  getSchemaFieldMetaList,
  getSchemaSecretKeys,
  getSchemaStringKeys,
} from "../templates/schema-utils";
import type { EnvEditSession } from "@rilldata/web-common/features/env-management/env-edit-session.ts";

// Helper text that we put at the top of every Model YAML file
function sourceModelFileTop(driverName: string) {
  return `# Model YAML
# Reference documentation: https://docs.rilldata.com/developers/build/connectors/data-source/${driverName}

type: model
materialize: true`;
}

export function generateSourceYAML(
  connector: PartialMessage<ConnectorDriver>,
  formValues: Record<string, unknown>,
  envEditSession: EnvEditSession,
  opts?: {
    secretKeys?: string[];
    stringKeys?: string[];
    connectorInstanceName?: string;
    originalDriverName?: string;
    outputConnector?: string;
  },
) {
  const schema = getConnectorSchema(connector.name ?? "");

  // Get the secret property keys
  const secretPropertyKeys =
    opts?.secretKeys ??
    (schema ? getSchemaSecretKeys(schema, { step: "source" }) : []);
  envEditSession.startEdit();

  // Get the string property keys
  const stringPropertyKeys =
    opts?.stringKeys ??
    (schema ? getSchemaStringKeys(schema, { step: "source" }) : []);

  const formatSqlBlock = (sql: string, indent: string) =>
    `sql: |\n${sql
      .split("\n")
      .map((line) => `${indent}${line}`)
      .join("\n")}`;
  const trimSqlForDev = (sql: string) => sql.trim().replace(/;+\s*$/, "");

  // Compile key value pairs
  const compiledKeyValues = Object.keys(formValues)
    .filter((key) => {
      // For source files, exclude user-provided name since we use connector type
      if (key === "name") return false;
      const value = formValues[key];
      if (value === undefined) return false;
      // Filter out empty strings for optional fields
      if (typeof value === "string" && value.trim() === "") return false;
      // Filter out file types. These should be uploaded and converted to paths.
      if (value instanceof File || value instanceof FileList) return false;
      return true;
    })
    .map((key) => {
      const value = formValues[key] as string;

      const isSecretProperty = secretPropertyKeys.includes(key);
      if (isSecretProperty) {
        const entry = envEditSession.acquire(key, String(value));
        // For source files, we include secret properties
        return `${key}: "{{ .env.${entry.mappedEnvVarName} }}"`; // uses standard Go template syntax
      }

      if (key === "sql") {
        // For SQL, we want to use a multi-line string
        return formatSqlBlock(value, "  ");
      }

      const isStringProperty = stringPropertyKeys.includes(key);
      if (isStringProperty) {
        return `${key}: "${value}"`;
      }

      return `${key}: ${value}`;
    })
    .join("\n");

  const devSection =
    connector.implementsWarehouse &&
    connector.name !== "redshift" &&
    typeof formValues.sql === "string" &&
    formValues.sql.trim()
      ? `\n\ndev:\n  ${formatSqlBlock(
          `${trimSqlForDev(formValues.sql)} limit 10000`,
          "    ",
        )}`
      : "";

  // Use connector instance name if provided, otherwise fall back to driver name
  const connectorName = opts?.connectorInstanceName || connector.name;

  const driverName = opts?.originalDriverName || connector.name || "duckdb";
  const outputBlock = opts?.outputConnector
    ? `\n\noutput:\n  connector: ${opts.outputConnector}`
    : "";
  return (
    `${sourceModelFileTop(driverName)}\n\nconnector: ${connectorName}\n\n` +
    compiledKeyValues +
    devSection +
    outputBlock
  );
}

export function compileLocalFileSourceYAML(
  path: string,
  outputConnector?: string,
) {
  const outputBlock = outputConnector
    ? `\n\noutput:\n  connector: ${outputConnector}`
    : "";
  // A JSON string is a valid YAML string, whatever quotes or backslashes the file's name contains.
  const sql = buildDuckDbQuery(escapeUploadedFilePath(path));
  return `${sourceModelFileTop("local_file")}\n\nconnector: duckdb\nsql: ${JSON.stringify(sql)}${outputBlock}`;
}

/**
 * Escapes the path of a local file for the SQL of a model.
 * The file's name comes from outside the project, such as a file the user downloaded, so it must not be read as template code,
 * and it must not add lines to the model file.
 */
function escapeUploadedFilePath(path: string | undefined): string {
  if (typeof path !== "string") return "";
  assertPrintableName(path, "file");
  return escapeTemplateDelimiters(path);
}

export function buildDuckDbQuery(
  path: string | undefined,
  options?: { defaultToJson?: boolean },
): string {
  const rawPath = typeof path === "string" ? path : "";
  const extension = extractFileExtension(rawPath);
  // The path is rendered into a SQL string literal, which a quote in the path would end early.
  const safePath = rawPath.replaceAll("'", "''");
  if (extensionContainsParts(extension, [".csv", ".tsv", ".txt"])) {
    return `select * from read_csv('${safePath}', auto_detect=true, ignore_errors=1, header=true)`;
  } else if (extensionContainsParts(extension, [".parquet"])) {
    return `select * from read_parquet('${safePath}')`;
  } else if (extensionContainsParts(extension, [".json", ".ndjson"])) {
    return `select * from read_json('${safePath}', auto_detect=true, format='auto')`;
  }

  if (options?.defaultToJson) {
    return `select * from read_json('${safePath}', auto_detect=true, format='auto')`;
  }

  return `select * from '${safePath}'`;
}

/**
 * Checks if a file extension '.v1.parquet.gz' contains parts like '.parquet'
 */
function extensionContainsParts(
  fileExtension: string,
  extensionParts: Array<string>,
) {
  for (const extension of extensionParts) {
    if (fileExtension.includes(extension)) return true;
  }
  return false;
}

export function inferSourceName(
  connector: PartialMessage<ConnectorDriver>,
  path: string,
) {
  if (
    !path ||
    path.endsWith("/") ||
    (connector.name === "gcs" && !path.startsWith("gs://")) ||
    (connector.name === "s3" && !path.startsWith("s3://")) ||
    (connector.name === "https" &&
      !path.startsWith("https://") &&
      !path.startsWith("http://"))
  )
    return;

  const slug = path
    .split("/")
    .filter((s: string) => s.length > 0)
    .pop();

  if (!slug) return;

  const fileName = slug.split(".").shift();

  if (!fileName) return;

  return sanitizeEntityName(fileName);
}

export function inferModelNameFromSQL(sql: string): string | undefined {
  if (!sql) return;
  const match = sql.match(/\bFROM\s+([^\s;,()]+)/i);
  if (!match) return;
  // Take the last segment if schema-qualified (e.g. schema.table)
  const raw = match[1]
    .replace(/[`"[\]]/g, "")
    .split(".")
    .pop();
  if (!raw) return;
  return sanitizeEntityName(raw);
}

export function getFileTypeFromPath(fileName) {
  if (!fileName.includes(".")) return "";
  const fileType = fileName.split(/[#?]/)[0].split(".").pop();

  if (!fileType) return "";

  if (fileType === "gz") {
    return fileName.split(".").slice(-2).shift();
  }

  return fileType;
}

/**
 * Convert applicable connectors to DuckDB. We do this to leverage DuckDB's native,
 * well-documented file reading capabilities.
 */
export function maybeRewriteToDuckDb(
  connector: PartialMessage<ConnectorDriver>,
  formValues: Record<string, unknown>,
  options?: { connectorInstanceName?: string },
): [PartialMessage<ConnectorDriver>, Record<string, unknown>] {
  // Create a copy of the connector, so that we don't overwrite the original
  const connectorCopy = { ...connector };
  const connectorInstanceName =
    options?.connectorInstanceName?.trim() || undefined;
  const secretConnectorName = connectorInstanceName || connector.name || "";

  switch (connector.name) {
    case "s3":
    case "gcs":
    case "azure":
      // Ensure DuckDB creates a temporary secret for the original connector.
      if (
        connectorInstanceName &&
        secretConnectorName &&
        !formValues.create_secrets_from_connectors
      ) {
        formValues.create_secrets_from_connectors = secretConnectorName;
      }
    // falls through to rewrite as DuckDB
    case "local_file":
      connectorCopy.name = "duckdb";

      formValues.sql = buildDuckDbQuery(
        connector.name === "local_file"
          ? escapeUploadedFilePath(formValues.path as string | undefined)
          : (formValues.path as string),
      );
      delete formValues.path;

      break;
    case "https": {
      // HTTP sources are typically public; avoid surfacing secret wiring unless
      // the user is explicitly targeting a configured connector instance.
      if (
        connectorInstanceName &&
        secretConnectorName &&
        !formValues.create_secrets_from_connectors
      ) {
        formValues.create_secrets_from_connectors = secretConnectorName;
      }

      connectorCopy.name = "duckdb";
      // Default to read_json for HTTPS URLs without a recognized file extension,
      // since most HTTP endpoints return JSON responses.
      formValues.sql = buildDuckDbQuery(formValues.path as string, {
        defaultToJson: true,
      });
      delete formValues.path;

      break;
    }
    case "sqlite":
      connectorCopy.name = "duckdb";

      formValues.sql = `SELECT * FROM sqlite_scan('${formValues.db as string}', '${
        formValues.table as string
      }');`;
      delete formValues.db;
      delete formValues.table;

      break;
    case "delta": {
      connectorCopy.name = "duckdb";

      // Determine which path field has a value
      const deltaPath = (formValues.gcs_path ||
        formValues.s3_path ||
        formValues.azure_path ||
        formValues.public_path ||
        formValues.local_path) as string;
      const deltaStorageType = formValues.storage_type as string;

      // Set create_secrets_from_connectors for cloud storage backends
      if (
        deltaStorageType &&
        deltaStorageType !== "local" &&
        deltaStorageType !== "public"
      ) {
        formValues.create_secrets_from_connectors = deltaStorageType;
      }

      formValues.sql = `SELECT *\nFROM delta_scan('${deltaPath}')`;

      // Clean up intermediate fields
      delete formValues.storage_type;
      delete formValues.gcs_path;
      delete formValues.s3_path;
      delete formValues.azure_path;
      delete formValues.public_path;
      delete formValues.local_path;
      delete formValues.gcs_info;
      delete formValues.s3_info;
      delete formValues.azure_info;

      break;
    }
    case "iceberg": {
      connectorCopy.name = "duckdb";

      // Determine which path field has a value
      const icebergPath = (formValues.gcs_path ||
        formValues.s3_path ||
        formValues.azure_path ||
        formValues.public_path ||
        formValues.local_path) as string;
      const storageType = formValues.storage_type as string;

      // Set create_secrets_from_connectors for cloud storage backends
      if (storageType && storageType !== "local" && storageType !== "public") {
        formValues.create_secrets_from_connectors = storageType;
      }

      // Build iceberg_scan parameter list
      const scanParams: string[] = [];

      const allowMovedPaths = formValues.allow_moved_paths;
      if (allowMovedPaths !== undefined && allowMovedPaths !== "") {
        scanParams.push(`allow_moved_paths = ${allowMovedPaths}`);
      }

      const icebergVersion = formValues.version as string;
      if (icebergVersion?.trim()) {
        scanParams.push(`version = '${icebergVersion.trim()}'`);
      }

      const versionNameFormat = formValues.version_name_format as string;
      if (versionNameFormat?.trim()) {
        scanParams.push(`version_name_format = '${versionNameFormat.trim()}'`);
      }

      const metadataCompression =
        formValues.metadata_compression_codec as string;
      if (metadataCompression?.trim()) {
        scanParams.push(
          `metadata_compression_codec = '${metadataCompression.trim()}'`,
        );
      }

      const snapshotFromId = formValues.snapshot_from_id as string;
      if (snapshotFromId?.trim()) {
        scanParams.push(`snapshot_from_id = ${snapshotFromId.trim()}`);
      }

      const snapshotFromTimestamp =
        formValues.snapshot_from_timestamp as string;
      if (snapshotFromTimestamp?.trim()) {
        scanParams.push(
          `snapshot_from_timestamp = '${snapshotFromTimestamp.trim()}'`,
        );
      }

      const paramsStr = scanParams.length
        ? `,\n  ${scanParams.join(",\n  ")}`
        : "";

      formValues.sql = `SELECT *\nFROM iceberg_scan('${icebergPath}'${paramsStr})`;

      // Clean up intermediate fields
      delete formValues.storage_type;
      delete formValues.gcs_path;
      delete formValues.s3_path;
      delete formValues.azure_path;
      delete formValues.public_path;
      delete formValues.local_path;
      delete formValues.gcs_info;
      delete formValues.s3_info;
      delete formValues.azure_info;
      delete formValues.allow_moved_paths;
      delete formValues.version;
      delete formValues.version_name_format;
      delete formValues.metadata_compression_codec;
      delete formValues.snapshot_from_id;
      delete formValues.snapshot_from_timestamp;

      break;
    }
  }

  return [connectorCopy, formValues];
}

/**
 * Process form data for sources, including DuckDB rewrite logic and placeholder handling.
 * This serves as a single source of truth for both preview and submission.
 */
export function prepareSourceFormData(
  connector: PartialMessage<ConnectorDriver>,
  formValues: Record<string, unknown>,
  options?: { connectorInstanceName?: string },
): [PartialMessage<ConnectorDriver>, Record<string, unknown>] {
  // Create a copy of form values to avoid mutating the original
  const processedValues = { ...formValues };

  // Never carry connector auth selection into the source/model layer.
  delete processedValues.auth_method;

  // Strip connector configuration keys from the source form values to prevent
  // leaking connector-level fields (e.g., credentials) into the model file.
  const schema = getConnectorSchema(connector.name ?? "");
  const connectorPropertyKeys = new Set<string>();
  if (schema) {
    const connectorFields = getSchemaFieldMetaList(schema, {
      step: "connector",
    })
      .filter((field) => !field.internal)
      .map((field) => field.key);
    for (const key of connectorFields) {
      connectorPropertyKeys.add(key);
      delete processedValues[key];
    }
  }

  // Handle placeholder values for required source properties
  // Skip connector fields - they're handled by the connector, not the model
  if (schema) {
    const sourceFields = getSchemaFieldMetaList(schema, { step: "source" });
    for (const field of sourceFields) {
      // Don't fill placeholders for connector fields (even if they match source step)
      if (connectorPropertyKeys.has(field.key)) continue;
      if (field.required && !(field.key in processedValues)) {
        if (field.placeholder) {
          processedValues[field.key] = field.placeholder;
        }
      }
    }
  }

  // Apply DuckDB rewrite logic
  const [rewrittenConnector, rewrittenFormValues] = maybeRewriteToDuckDb(
    connector,
    processedValues,
    options,
  );

  return [rewrittenConnector, rewrittenFormValues];
}

export function getFileExtension(source: V1Source): string {
  const path = String(source?.spec?.properties?.path).toLowerCase();
  if (path?.includes(".csv")) return "CSV";
  if (path?.includes(".parquet")) return "Parquet";
  if (path?.includes(".json")) return "JSON";
  if (path?.includes(".ndjson")) return "JSON";
  return "";
}

export function formatConnectorType(source: V1Source) {
  switch (source?.spec?.sourceConnector) {
    case "s3":
      return "S3";
    case "gcs":
      return "GCS";
    case "https":
      return "http(s)";
    case "local_file":
      return "Local file";
    default:
      return source?.state?.connector ?? "";
  }
}
