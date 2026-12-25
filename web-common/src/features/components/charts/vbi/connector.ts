import {
  createVBI,
  type VBIChartBuilder,
  type VBIChartDSLInput,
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
import { inferSchemaFromRows } from "./dsl";
import type { VbiColumnSchema, VbiDuckDBSqlPreview, VbiRow } from "./types";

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
): Record<string, string | number | boolean | null>[] {
  return rows.map((row) => {
    const normalized: Record<string, string | number | boolean | null> = {};
    for (const [key, value] of Object.entries(row)) {
      if (value === null || value === undefined) {
        normalized[key] = null;
      } else if (value instanceof Date) {
        normalized[key] = value.toISOString();
      } else if (
        typeof value === "string" ||
        typeof value === "number" ||
        typeof value === "boolean"
      ) {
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

export interface InMemoryVbiContext {
  readonly vbi: VBIInstance;
  readonly connectorId: string;
  readonly getSchema: () => VbiColumnSchema[];
  createBuilder: (dsl: VBIChartDSLInput) => VBIChartBuilder;
  updateRows: (
    nextRows: readonly VbiRow[],
    nextSchema?: readonly VbiColumnSchema[],
  ) => Promise<void>;
  dispose: () => Promise<void>;
}

/**
 * Creates an isolated `VBIInstance` backed by an in-memory `@visactor/vquery`
 * `VQuery` (`InMemoryQueryAdapter`) connector.
 *
 * Each context allocates a unique `connectorId` and cleans up its dataset and
 * connector registration in `dispose()` so multiple charts or tests never collide.
 */
export function createInMemoryVbiContext(options: {
  rows: readonly VbiRow[];
  schema?: readonly VbiColumnSchema[];
  connectorId?: string;
}): InMemoryVbiContext {
  const vbi = createVBI();
  const vquery = new VQuery({ enableIndexedDB: false });
  const connectorId =
    options.connectorId ?? `rill-vbi-mem-${++connectorCounter}`;
  const datasetId = `${connectorId}-dataset`;

  let currentRows = normalizeRowsForVQuery(options.rows);
  let currentSchema = inferSchemaFromRows(options.rows, options.schema);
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
      nextSchema?: readonly VbiColumnSchema[],
    ): Promise<void> {
      currentRows = normalizeRowsForVQuery(nextRows);
      currentSchema = inferSchemaFromRows(nextRows, nextSchema);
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
