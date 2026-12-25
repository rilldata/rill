import {
  createVBI,
  type VBIChartBuilder,
  type VBIChartDSLInput,
  type VBIConnector,
  type VBIInstance,
  type VBIQueryResult,
} from "@visactor/vbi";
import {
  VQuery,
  compileQuery,
  type DatasetColumn,
  type RawDatasetSource,
  type VQueryDSL,
} from "@visactor/vquery";
import {
  inferSchemaFromRows,
  parseSafeNumericString,
  resolveVbiSchemaInput,
} from "./dsl";
import type {
  VbiColumnSchema,
  VbiDuckDBSqlPreview,
  VbiRow,
  VbiSchemaInput,
} from "./types";

export {
  createRillMetricsViewVbiConnector,
  isDetailVQuery,
  mapVQueryDateGranularityToRillTimeGrain,
  translateVQueryHavingToRillExpression,
  translateVQueryToRillAggregationRequest,
  translateVQueryToRillRowsRequest,
  translateVQueryWhereToRillExpression,
  type RillMetricsViewSecurityContext,
  type RillMetricsViewVbiConnectorOptions,
  type RillRowProjection,
  type TranslatedRillAggregationQuery,
  type TranslatedRillRowsQuery,
} from "./rill-connector";

let connectorCounter = 0;

function toVQueryColumnType(
  fieldType: VbiColumnSchema["type"],
): DatasetColumn["type"] {
  if (fieldType === "number") return "number";
  if (fieldType === "date") return "date";
  if (fieldType === "datetime") return "datetime";
  if (fieldType === "timestamp") return "timestamp";
  return "string";
}

function toDatasetColumns(schema: readonly VbiColumnSchema[]): DatasetColumn[] {
  return schema.map((col) => ({
    name: col.name,
    type: toVQueryColumnType(col.type),
  }));
}

function normalizeRowsForVQuery(
  rows: readonly VbiRow[],
  schema: readonly VbiColumnSchema[],
): Record<string, string | number | boolean | null>[] {
  const numericFields = new Set(
    schema.filter((col) => col.type === "number").map((col) => col.name),
  );

  return rows.map((row) => {
    const normalized: Record<string, string | number | boolean | null> = {};
    for (const [key, value] of Object.entries(row)) {
      if (value === null || value === undefined) {
        normalized[key] = null;
      } else if (value instanceof Date) {
        normalized[key] = value.toISOString();
      } else if (typeof value === "string") {
        if (numericFields.has(key)) {
          const coerced = parseSafeNumericString(value);
          normalized[key] = coerced !== null ? coerced : value;
        } else {
          normalized[key] = value;
        }
      } else if (typeof value === "number" || typeof value === "boolean") {
        normalized[key] = value;
      } else {
        normalized[key] = String(value);
      }
    }
    return normalized;
  });
}

/**
 * Compiles the current `VBIChartBuilder` state into parameterized **DuckDB SQL**
 * via `@visactor/vquery`'s native `duckdb` SQL compiler.
 *
 * Aligns directly with Rill's DuckDB OLAP runtime so users and developers can
 * inspect or push down the exact DuckDB SQL behind any VBI visual state.
 */
export function compileVbiQueryToDuckDBSql(
  builder: VBIChartBuilder,
  options: {
    table: string;
    columns: readonly VbiColumnSchema[];
  },
): VbiDuckDBSqlPreview {
  const queryDSL = builder.buildVQuery() as VQueryDSL;
  const compiled = compileQuery(queryDSL, {
    dialect: "duckdb",
    table: options.table,
    columns: toDatasetColumns(options.columns),
  });
  return {
    sql: compiled.sql,
    parameters: [...compiled.parameters],
    queryDSL,
  };
}

export interface VbiConnectorContext {
  readonly vbi: VBIInstance;
  readonly connectorId: string;
  createBuilder: (dsl: VBIChartDSLInput) => VBIChartBuilder;
  discoverSchema: () => Promise<VbiColumnSchema[]>;
  dispose: () => Promise<void>;
}

/**
 * Wraps any `VBIConnector` (for example `createRillMetricsViewVbiConnector`) in
 * an isolated `VBIInstance` with a unique `connectorId` and deterministic `dispose()`.
 */
export function createVbiContextFromConnector(options: {
  connector: VBIConnector;
  connectorId?: string;
  schema?: VbiSchemaInput;
}): VbiConnectorContext {
  const vbi = createVBI();
  const connectorId =
    options.connectorId ?? `rill-vbi-conn-${++connectorCounter}`;
  const explicitSchema = resolveVbiSchemaInput(options.schema);
  let cachedSchemaPromise: Promise<VbiColumnSchema[]> | null = null;
  let disposed = false;

  const resolveSchema = (): Promise<VbiColumnSchema[]> => {
    if (explicitSchema) {
      return Promise.resolve(explicitSchema.map((col) => ({ ...col })));
    }
    if (!cachedSchemaPromise) {
      cachedSchemaPromise = options.connector
        .discoverSchema()
        .then((discovered) =>
          discovered.map((col) => ({
            name: col.name,
            type: (col.type === "number" ||
            col.type === "date" ||
            col.type === "datetime" ||
            col.type === "timestamp"
              ? col.type
              : "string") as VbiColumnSchema["type"],
          })),
        )
        .catch((error) => {
          cachedSchemaPromise = null;
          throw error;
        });
    }
    return cachedSchemaPromise;
  };

  vbi.connectors.register(connectorId, async () => ({
    discoverSchema: async () =>
      (await resolveSchema()).map(({ name, type }) => ({ name, type })),
    query: (props) => options.connector.query(props),
  }));

  return {
    vbi,
    connectorId,
    createBuilder(dsl: VBIChartDSLInput): VBIChartBuilder {
      return vbi.chart.create({
        ...dsl,
        connectorId,
      });
    },
    async discoverSchema(): Promise<VbiColumnSchema[]> {
      return (await resolveSchema()).map((col) => ({ ...col }));
    },
    async dispose(): Promise<void> {
      if (disposed) return;
      disposed = true;
      cachedSchemaPromise = null;
      vbi.connectors.unregister(connectorId);
    },
  };
}

export interface InMemoryVbiContext {
  readonly vbi: VBIInstance;
  readonly connectorId: string;
  readonly getSchema: () => VbiColumnSchema[];
  createBuilder: (dsl: VBIChartDSLInput) => VBIChartBuilder;
  updateRows: (
    nextRows: readonly VbiRow[],
    nextSchema?: VbiSchemaInput,
  ) => Promise<void>;
  dispose: () => Promise<void>;
}

/**
 * Creates an isolated `VBIInstance` backed by an in-memory `@visactor/vquery`
 * `VQuery` (`InMemoryQueryAdapter`) connector.
 *
 * Accepts either explicit `VbiColumnSchema[]`, a native Rill `V1StructType`,
 * or untyped rows (scanning all rows and safely coercing string-encoded numbers).
 */
export function createInMemoryVbiContext(options: {
  rows: readonly VbiRow[];
  schema?: VbiSchemaInput;
  connectorId?: string;
}): InMemoryVbiContext {
  const vbi = createVBI();
  const vquery = new VQuery({ enableIndexedDB: false });
  const connectorId =
    options.connectorId ?? `rill-vbi-mem-${++connectorCounter}`;
  const datasetId = `${connectorId}-dataset`;

  let currentSchema = inferSchemaFromRows(options.rows, options.schema);
  let currentRows = normalizeRowsForVQuery(options.rows, currentSchema);
  let datasetReady: Promise<void> | null = null;
  let disposed = false;

  const ensureDataset = async (): Promise<void> => {
    if (disposed) {
      throw new Error(`VBI context "${connectorId}" has been disposed.`);
    }
    if (!datasetReady) {
      datasetReady = (async () => {
        const columns = toDatasetColumns(currentSchema);
        const source: RawDatasetSource = {
          type: "json",
          rawDataset: currentRows,
        };
        if (await vquery.hasDataset(datasetId)) {
          await vquery.updateDatasetSource(datasetId, columns, source);
        } else {
          await vquery.createDataset(datasetId, columns, source);
        }
      })();
    }
    await datasetReady;
  };

  vbi.connectors.register(connectorId, async () => ({
    discoverSchema: async () =>
      currentSchema.map((col) => ({
        name: col.name,
        type: col.type,
      })),
    query: async ({ queryDSL, signal }): Promise<VBIQueryResult> => {
      signal?.throwIfAborted();
      await ensureDataset();
      const dataset = await vquery.connectDataset(datasetId);
      try {
        const result = await dataset.query(queryDSL, { signal });
        return {
          dataset: result.dataset as VBIQueryResult["dataset"],
        };
      } finally {
        await dataset.disconnect();
      }
    },
  }));

  return {
    vbi,
    connectorId,
    getSchema: () => currentSchema.map((col) => ({ ...col })),
    createBuilder(dsl: VBIChartDSLInput): VBIChartBuilder {
      return vbi.chart.create({
        ...dsl,
        connectorId,
      });
    },
    async updateRows(
      nextRows: readonly VbiRow[],
      nextSchema?: VbiSchemaInput,
    ): Promise<void> {
      currentSchema = inferSchemaFromRows(nextRows, nextSchema);
      currentRows = normalizeRowsForVQuery(nextRows, currentSchema);
      datasetReady = null;
      await ensureDataset();
    },
    async dispose(): Promise<void> {
      if (disposed) return;
      disposed = true;
      vbi.connectors.unregister(connectorId);
      try {
        if (await vquery.hasDataset(datasetId)) {
          await vquery.dropDataset(datasetId);
        }
      } catch {
        // Ignore cleanup errors if the dataset was never initialized.
      }
      try {
        await vquery.close();
      } catch {
        // Ignore close errors during teardown.
      }
    },
  };
}
