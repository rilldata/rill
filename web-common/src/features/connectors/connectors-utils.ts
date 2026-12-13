import type { JsonObject } from "@bufbuild/protobuf";
import { withEditorPrefix } from "@rilldata/web-common/layout/navigation/editor-routing";
import type { AnalyzedConnector } from "@rilldata/web-common/proto/gen/rill/runtime/v1/api_pb";
import { structToJson } from "@rilldata/web-common/lib/proto-utils";

export const OLAP_DRIVERS_WITHOUT_MODELING = ["clickhouse", "druid", "pinot"];

/**
 * Identifies a table in a connector.
 * The backend interprets an empty `database` or `databaseSchema` as the connector's default.
 * The fields match the query service's table requests (such as `TableCardinality` and `TableColumns`), so a `ConnectorTable` can be passed to them as is.
 */
export type ConnectorTable = {
  connector: string;
  database: string;
  databaseSchema: string;
  tableName: string;
};

export function makeFullyQualifiedTableName(
  driver: string,
  { database, databaseSchema, tableName: table }: ConnectorTable,
) {
  switch (driver) {
    case "clickhouse":
      return `${databaseSchema}.${table}`;
    case "druid":
      return `${databaseSchema}.${table}`;
    case "duckdb":
      return `${database}.${databaseSchema}.${table}`;
    case "pinot":
      return table;
    // Non-OLAP connectors: use standard database.schema.table format
    default:
      if (database && databaseSchema) {
        return `${database}.${databaseSchema}.${table}`;
      } else if (databaseSchema) {
        return `${databaseSchema}.${table}`;
      } else {
        return table;
      }
  }
}

/**
 * Escapes text for use in a templated project file, such as the SQL of a model, so that the template resolves to the text as is.
 * It replaces each opening delimiter with an action that prints it.
 *
 * Use it for text that comes from outside the project, such as the names of the tables in a connected database.
 * Without it, a table named `{{ .env.password }}` would resolve to one of the project's secrets when the model runs.
 */
export function escapeTemplateDelimiters(text: string): string {
  return text.replaceAll("{{", '{{ "{{" }}');
}

/**
 * Throws if the name of a table or file contains control characters such as line breaks.
 * Generated model files are line based (YAML keys, SQL comment annotations), so such a name could add lines of its own to the file.
 */
export function assertPrintableName(
  name: string,
  kind: "table" | "file" = "table",
) {
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f\u0085\u2028\u2029]/.test(name)) {
    throw new Error(
      `Cannot create a model for a ${kind} whose name contains control characters`,
    );
  }
}

/**
 * Returns a sufficiently qualified table name for the given OLAP connector.
 * Notably, the table name is *not* qualified with the database and databaseSchema when they are the default values for the given connector.
 */
export function makeSufficientlyQualifiedTableName(
  driver: string,
  database: string,
  databaseSchema: string,
  table: string,
) {
  switch (driver) {
    case "clickhouse":
      if (databaseSchema === "default" || databaseSchema === "") return table;
      return `${databaseSchema}.${table}`;
    case "druid":
      // TODO
      return table;
    case "duckdb":
      if (database === "main_db" || database === "") {
        if (databaseSchema === "main" || databaseSchema === "") return table;
        return `${databaseSchema}.${table}`;
      }
      return `${database}.${databaseSchema}.${table}`;
    case "pinot":
      // TODO
      return table;
    case "mysql":
      // MySQL uses database.table format (no schema concept like PostgreSQL)
      if (database && database !== "default") {
        return `${database}.${table}`;
      }
      return table;
    // Non-OLAP connectors: use standard qualification logic
    default:
      if (
        database &&
        databaseSchema &&
        database !== "default" &&
        databaseSchema !== "default"
      ) {
        return `${database}.${databaseSchema}.${table}`;
      } else if (databaseSchema && databaseSchema !== "default") {
        return `${databaseSchema}.${table}`;
      } else {
        return table;
      }
  }
}

export function makeTablePreviewHref(
  driver: string,
  {
    connector: connectorName,
    database,
    databaseSchema,
    tableName: table,
  }: ConnectorTable,
): string | null {
  switch (driver) {
    case "clickhouse":
      return withEditorPrefix(
        `/connector/clickhouse/${connectorName}/${databaseSchema}/${table}`,
      );
    case "druid":
      return withEditorPrefix(
        `/connector/druid/${connectorName}/${databaseSchema}/${table}`,
      );
    case "duckdb":
      return withEditorPrefix(
        `/connector/duckdb/${connectorName}/${database}/${databaseSchema}/${table}`,
      );
    case "snowflake":
      return withEditorPrefix(
        `/connector/snowflake/${connectorName}/${database}/${databaseSchema}/${table}`,
      );
    case "bigquery":
      return withEditorPrefix(
        `/connector/bigquery/${connectorName}/${database}/${databaseSchema}/${table}`,
      );
    case "redshift":
      return withEditorPrefix(
        `/connector/redshift/${connectorName}/${database}/${databaseSchema}/${table}`,
      );
    case "athena":
      return withEditorPrefix(
        `/connector/athena/${connectorName}/${database}/${databaseSchema}/${table}`,
      );
    case "pinot":
      return withEditorPrefix(`/connector/pinot/${connectorName}/${table}`);
    default:
      return null;
  }
}

/**
 * Detects DuckLake connectors, which use the duckdb driver with an `attach` clause pointing at a DuckLake catalog
 * (e.g. `'ducklake:metadata.ducklake' AS ...`).
 * Detection covers both the resolved config and the raw project/preset config,
 * so it still works when the runtime redacts the merged config.
 * It falls back to the default connector name written by the DuckLake tile.
 * Callers should check that the driver is duckdb first,
 * and pass the already decoded `connector.config` so the resolved `Struct` is only decoded once.
 */
export function isDuckLakeConnector(
  connector: AnalyzedConnector,
  config: JsonObject | undefined,
): boolean {
  const attachCandidates: unknown[] = [
    config?.attach,
    structToJson(connector.projectConfig)?.attach,
    structToJson(connector.presetConfig)?.attach,
  ];
  if (
    attachCandidates.some(
      (v) => typeof v === "string" && v.includes("ducklake:"),
    )
  ) {
    return true;
  }
  const name = connector.name ?? "";
  return name === "ducklake" || name.startsWith("ducklake_");
}

/**
 * Determines the correct icon key for a connector based on its configuration.
 * Special cases:
 * - MotherDuck connectors use "motherduck" icon even though they have driver: duckdb
 * - DuckLake connectors use "ducklake" icon even though they have driver: duckdb
 * - ClickHouse Cloud connectors use "clickhousecloud" icon even though they have driver: clickhouse
 * - Supabase connectors use "supabase" icon even though they have driver: postgres
 */
export function getConnectorIconKey(connector: AnalyzedConnector): string {
  const config = structToJson(connector.config);

  // Special case: MotherDuck connectors use md: path prefix
  const path = config?.path;
  if (typeof path === "string" && path.startsWith("md:")) {
    return "motherduck";
  }

  if (
    connector.driver?.name === "duckdb" &&
    isDuckLakeConnector(connector, config)
  ) {
    return "ducklake";
  }

  // Special case: ClickHouse Cloud connectors have "clickhouse.cloud" in host or dsn
  if (connector.driver?.name === "clickhouse") {
    const host = config?.host;
    const dsn = config?.dsn;

    if (
      (typeof host === "string" && host.includes("clickhouse.cloud")) ||
      (typeof dsn === "string" && dsn.includes("clickhouse.cloud"))
    ) {
      return "clickhousecloud";
    }
  }

  // Special case: Supabase connectors have "supabase.com" in host or dsn
  if (connector.driver?.name === "postgres") {
    const host = config?.host;
    const dsn = config?.dsn;

    if (
      (typeof host === "string" && host.includes("supabase")) ||
      (typeof dsn === "string" && dsn.includes("supabase"))
    ) {
      return "supabase";
    }
  }

  // Default: use the driver name
  return connector.driver?.name || "duckdb";
}

/**
 * Determines the driver name for a connector.
 * Special cases: MotherDuck uses "duckdb", Supabase uses "postgres".
 */
export function getDriverNameForConnector(connectorName: string): string {
  const driverMapping: Record<string, string> = {
    motherduck: "duckdb",
    supabase: "postgres",
  };
  return driverMapping[connectorName] ?? connectorName;
}
