import type { V1StructType } from "@rilldata/web-common/runtime-client";
import type {
  VBIChartDSL,
  VBIChartDSLInput,
  VBIFieldType,
} from "@visactor/vbi";
import type { VQueryDSL } from "@visactor/vquery";
import type { Spec, VSeed } from "@visactor/vseed";

/** Single query result row compatible with Rill aggregation / metrics_sql outputs. */
export type VbiRow = Record<string, unknown>;

/** Column metadata for inferring or binding a VQuery dataset schema. */
export interface VbiColumnSchema {
  name: string;
  type: VBIFieldType;
  label?: string;
}

/** Accepts either explicit VBI column metadata or a native Rill `V1StructType` schema. */
export type VbiSchemaInput = readonly VbiColumnSchema[] | V1StructType;

/** Structured validation issue reported when validating a VBIChartDSL payload. */
export interface VbiValidationIssue {
  path: string;
  message: string;
}

/** Result of Zod-validating an untrusted or LLM-generated VBIChartDSL payload. */
export type VbiValidationResult =
  | {
      ok: true;
      dsl: VBIChartDSL;
      warnings: string[];
    }
  | {
      ok: false;
      error: string;
      issues: VbiValidationIssue[];
    };

/** Opt-in renderer mode for charts that support headless VBI alongside Vega-Lite. */
export type VbiRendererMode = "vega-lite" | "vbi";

/** Supported VBI chart rendering surface kinds backed by VChart and VTable. */
export type VbiRendererKind = "chart" | "list" | "pivotTable" | "pivotChart";

/** Logical category grouping for the chart-type switcher UI. */
export type VbiChartCategory =
  | "tabular"
  | "cartesian"
  | "polar"
  | "statistical"
  | "hierarchy"
  | "flow"
  | "race";

/** Metadata describing one VBI chart type in the catalog. */
export interface VbiChartTypeOption {
  chartType: string;
  label: string;
  category: VbiChartCategory;
  rendererKind: "chart" | "table" | "pivotTable";
  featured?: boolean;
}

/** Compiled DuckDB SQL preview produced by @visactor/vquery. */
export interface VbiDuckDBSqlPreview {
  sql: string;
  parameters: unknown[];
  queryDSL: VQueryDSL;
}

/** Resolved render payload handed to VChart or VTable Canvas mount. */
export interface VbiBuiltRenderSpec {
  kind: VbiRendererKind;
  spec: Spec;
  seed: VSeed;
}

/** Handle returned by mounting a Canvas VChart or VTable instance. */
export interface VbiMountedSurface {
  readonly kind: VbiRendererKind;
  update: (nextSpec: Spec) => Promise<void> | void;
  resize: (width: number, height: number) => void;
  exportPng: () => Promise<string | undefined>;
  release: () => void;
}

/** Optional opt-in payload carried by an AI chat chart block or custom chart spec. */
export interface VbiOptInPayload {
  dsl: VBIChartDSLInput;
  rows?: VbiRow[];
  schema?: VbiSchemaInput;
  metricsView?: string;
  tableName?: string;
}

/** Render callback metadata emitted after a VBI Canvas surface mounts or updates. */
export interface VbiRenderEvent {
  chartType: string;
  rendererKind: VbiRendererKind;
  rowCount: number;
}
