import type { ISpec } from "@visactor/vchart";
import {
  Builder,
  ColorIdEncoding,
  isPivotChart,
  isPivotTable,
  isTable,
  registerAll,
  registerDarkTheme,
  registerLightTheme,
  type Locale,
  type Spec,
  type VSeed,
} from "@visactor/vseed";
import type {
  ListTable,
  ListTableConstructorOptions,
  PivotChart,
  PivotChartConstructorOptions,
  PivotTable,
  PivotTableConstructorOptions,
} from "@visactor/vtable";
import type {
  VbiBuiltRenderSpec,
  VbiMountedSurface,
  VbiRendererKind,
} from "./types";

let vseedRegistered = false;
let vtableChartModuleRegistered = false;

/**
 * Idempotently registers all 36 VSeed chart/table pipelines plus light & dark themes.
 */
export function ensureVSeedRegistered(): void {
  if (!vseedRegistered) {
    registerAll();
    vseedRegistered = true;
  }
  if (!Builder.getTheme("light")) {
    registerLightTheme();
  }
  if (!Builder.getTheme("dark")) {
    registerDarkTheme();
  }
}

/** Determines whether a VSeed compiles to VChart Canvas or VTable Canvas. */
export function resolveRendererKind(seed: VSeed): VbiRendererKind {
  if (isTable(seed)) return "list";
  if (isPivotTable(seed)) return "pivotTable";
  if (isPivotChart(seed)) return "pivotChart";
  return "chart";
}

/**
 * Compiles a semantic `VSeed` payload into a concrete `@visactor/vchart` or
 * `@visactor/vtable` Canvas spec aligned with Rill's light/dark theme mode.
 */
export function buildVbiRenderSpec(
  seed: VSeed,
  options: {
    themeMode: "light" | "dark";
    locale?: Locale;
    reducedMotion?: boolean;
  },
): VbiBuiltRenderSpec {
  ensureVSeedRegistered();

  const resolvedLocale: Locale = options.locale ?? "en-US";
  const reducedMotion = options.reducedMotion ?? false;
  const themedSeed: VSeed = {
    ...seed,
    theme: options.themeMode,
    locale: resolvedLocale,
  };

  const kind = resolveRendererKind(themedSeed);

  if (kind === "chart") {
    const builder = Builder.from(themedSeed);
    const rawSpec = builder.build<ISpec>();
    const spec = {
      ...rawSpec,
      background: "transparent",
      autoFit: true,
      animation: !reducedMotion,
    } as ISpec;
    return { kind, spec, seed: themedSeed };
  }

  const builder = Builder.from(themedSeed);
  const tableSpec = builder.build();
  const normalizedSpec = {
    ...(tableSpec as Record<string, unknown>),
    animationAppear: false,
  } as Spec;

  return { kind, spec: normalizedSpec, seed: themedSeed };
}

function attachPivotChartLegendFilters(table: PivotChart): void {
  table.on("legend_item_click", ({ value }) => {
    table.updateFilterRules([
      {
        filterKey: ColorIdEncoding,
        filteredValues: Array.isArray(value) ? value : [value],
      },
    ]);
  });
  table.on("legend_change", ({ value }) => {
    if (!Array.isArray(value) || value.length !== 2) return;
    const [min, max] = value.map(Number);
    if (!Number.isFinite(min) || !Number.isFinite(max)) return;
    table.updateFilterRules([
      {
        filterFunc: (record: Record<string, unknown>) => {
          const key = record[ColorIdEncoding];
          const numeric = typeof key === "string" ? record[key] : undefined;
          return (
            typeof numeric === "number" && numeric >= min && numeric <= max
          );
        },
      },
    ]);
  });
}

async function createVChartSurface(
  container: HTMLElement,
  initialSpec: Spec,
): Promise<VbiMountedSurface> {
  const { default: VChart } = await import("@visactor/vchart");
  let currentSpec = initialSpec as ISpec & { animation?: boolean };
  const chart = new VChart(currentSpec, { dom: container });

  try {
    chart.renderSync();
  } catch (error) {
    chart.release();
    throw error;
  }

  return {
    kind: "chart",
    update(nextSpec: Spec) {
      const spec = nextSpec as ISpec & { animation?: boolean };
      const morph = spec.animation !== false;
      chart.updateSpecSync(
        spec,
        false,
        { morph, reuse: false },
        { change: true, reMake: true },
      );
      currentSpec = spec;
    },
    resize(width: number, height: number) {
      if (width > 0 && height > 0) {
        chart.resizeSync(width, height);
      }
    },
    async exportPng(): Promise<string | undefined> {
      const size = chart.getCurrentSize();
      const snapshotSpec = {
        ...currentSpec,
        width: size.width,
        height: size.height,
        autoFit: false,
        animation: false,
      } as ISpec;
      const scratch = document.createElement("div");
      const snapshot = new VChart(snapshotSpec, { dom: scratch });
      try {
        snapshot.renderSync();
        // @visactor/vchart@2.x returns Promise<string | null> from getDataURL().
        const dataUrl: unknown = await snapshot.getDataURL();
        return typeof dataUrl === "string" && dataUrl.length > 0
          ? dataUrl
          : undefined;
      } finally {
        snapshot.release();
      }
    },
    release() {
      chart.release();
    },
  };
}

async function createVTableSurface(
  container: HTMLElement,
  kind: Exclude<VbiRendererKind, "chart">,
  initialSpec: Spec,
): Promise<VbiMountedSurface> {
  const {
    ListTable: ListTableCtor,
    PivotChart: PivotChartCtor,
    PivotTable: PivotTableCtor,
    register: registerVTable,
  } = await import("@visactor/vtable");

  let table: ListTable | PivotTable | PivotChart;

  if (kind === "list") {
    table = new ListTableCtor(
      container,
      initialSpec as ListTableConstructorOptions,
    );
  } else if (kind === "pivotTable") {
    table = new PivotTableCtor(
      container,
      initialSpec as PivotTableConstructorOptions,
    );
  } else {
    if (!vtableChartModuleRegistered) {
      const { default: VChart } = await import("@visactor/vchart");
      registerVTable.chartModule("vchart", VChart);
      vtableChartModuleRegistered = true;
    }
    table = new PivotChartCtor(
      container,
      initialSpec as PivotChartConstructorOptions,
    );
    attachPivotChartLegendFilters(table);
  }

  return {
    kind,
    async update(nextSpec: Spec) {
      if (kind === "list") {
        await (table as ListTable).updateOption(
          nextSpec as ListTableConstructorOptions,
        );
      } else if (kind === "pivotTable") {
        await (table as PivotTable).updateOption(
          nextSpec as PivotTableConstructorOptions,
        );
      } else {
        await (table as PivotChart).updateOption(
          nextSpec as PivotChartConstructorOptions,
        );
      }
    },
    resize(width: number, height: number) {
      if (width > 0 && height > 0) {
        table.resize();
      }
    },
    async exportPng(): Promise<string | undefined> {
      const dataUrl: unknown = await table.exportImg();
      return typeof dataUrl === "string" && dataUrl.length > 0
        ? dataUrl
        : undefined;
    },
    release() {
      table.release();
    },
  };
}

/**
 * Lazily imports and mounts a Canvas VChart or VTable surface inside `container`
 * with deterministic `release()`.
 */
export async function mountVbiSurface(
  container: HTMLElement,
  built: Pick<VbiBuiltRenderSpec, "kind" | "spec">,
): Promise<VbiMountedSurface> {
  if (built.kind === "chart") {
    return createVChartSurface(container, built.spec);
  }
  return createVTableSurface(container, built.kind, built.spec);
}
