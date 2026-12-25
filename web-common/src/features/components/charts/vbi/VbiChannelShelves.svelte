<!--
  Full Visual Channel Mapping Shelves & BI Controls (Svelte 5) for Headless VBI.
  Dynamically adapts shelves to the active chart type via VBI's metadata APIs
  (`getSupportedDimensionEncodingsForChartType`, `getSupportedMeasureEncodingsForChartType`,
  `getRequiredChannelsForChartType`, `getMissingRequiredChannels`).
-->
<script lang="ts">
  import {
    getMissingRequiredChannels,
    getRequiredChannelsForChartType,
    getSupportedDimensionEncodingsForChartType,
    getSupportedMeasureEncodingsForChartType,
    type SupportedDimensionEncoding,
    type SupportedMeasureEncoding,
    type VBIChartBuilder,
    type VBIDimension,
    type VBIDimensionAggregate,
    type VBIMeasure,
    type VBIMeasureFormat,
    type VBIQueryMode,
  } from "@visactor/vbi";
  import type { VbiColumnSchema } from "./types";

  type MeasureAggChoice =
    | "sum"
    | "avg"
    | "count"
    | "countDistinct"
    | "min"
    | "max"
    | "median"
    | "quantile90"
    | "stddev";

  type FormatPresetKey =
    | "auto"
    | "compactK"
    | "compactM"
    | "currency"
    | "percent"
    | "fixed2";

  type DateGranularityKey =
    | "raw"
    | "toYear"
    | "toQuarter"
    | "toMonth"
    | "toWeek"
    | "toDay";

  interface Props {
    builder: VBIChartBuilder;
    chartType: string;
    dimensions: readonly VBIDimension[];
    measures: readonly VBIMeasure[];
    schema: readonly VbiColumnSchema[];
    queryMode: VBIQueryMode;
    limit: number | undefined;
  }

  const CHANNEL_LABELS: Record<string, string> = {
    xAxis: "X Axis",
    yAxis: "Y Axis",
    primaryYAxis: "Primary Y",
    secondaryYAxis: "Secondary Y",
    color: "Color",
    size: "Size",
    angle: "Angle",
    radius: "Radius",
    column: "Columns",
    row: "Rows",
    hierarchy: "Hierarchy",
    source: "Source",
    target: "Target",
    player: "Player",
    value: "Value",
    detail: "Detail",
    label: "Label",
    tooltip: "Tooltip",
    q1: "Q1",
    q3: "Q3",
    min: "Min",
    max: "Max",
    median: "Median",
    x0: "Bin Start",
    x1: "Bin End",
  };

  const MEASURE_AGG_OPTIONS: readonly {
    value: MeasureAggChoice;
    label: string;
  }[] = [
    { value: "sum", label: "SUM" },
    { value: "avg", label: "AVG" },
    { value: "count", label: "COUNT" },
    { value: "countDistinct", label: "COUNTD" },
    { value: "min", label: "MIN" },
    { value: "max", label: "MAX" },
    { value: "median", label: "MEDIAN" },
    { value: "quantile90", label: "P90" },
    { value: "stddev", label: "STDDEV" },
  ];

  const DATE_GRANULARITY_OPTIONS: readonly {
    value: DateGranularityKey;
    label: string;
  }[] = [
    { value: "raw", label: "Exact" },
    { value: "toYear", label: "Year" },
    { value: "toQuarter", label: "Quarter" },
    { value: "toMonth", label: "Month" },
    { value: "toWeek", label: "Week" },
    { value: "toDay", label: "Day" },
  ];

  const FORMAT_PRESETS: Record<
    FormatPresetKey,
    { label: string; format: VBIMeasureFormat }
  > = {
    auto: { label: "Auto", format: { autoFormat: true } },
    compactK: {
      label: "1.2K",
      format: {
        autoFormat: false,
        type: "number",
        ratio: 1000,
        symbol: "K",
        fractionDigits: 1,
      },
    },
    compactM: {
      label: "1.2M",
      format: {
        autoFormat: false,
        type: "number",
        ratio: 1000000,
        symbol: "M",
        fractionDigits: 2,
      },
    },
    currency: {
      label: "$ USD",
      format: {
        autoFormat: false,
        type: "number",
        prefix: "$",
        thousandSeparator: true,
        fractionDigits: 0,
      },
    },
    percent: {
      label: "Percent",
      format: {
        autoFormat: false,
        type: "percent",
        fractionDigits: 1,
      },
    },
    fixed2: {
      label: "0.00",
      format: {
        autoFormat: false,
        type: "number",
        thousandSeparator: true,
        fractionDigits: 2,
      },
    },
  };

  let {
    builder,
    chartType,
    dimensions,
    measures,
    schema,
    queryMode,
    limit,
  }: Props = $props();

  let schemaByName = $derived.by(() => {
    const map = new Map<string, VbiColumnSchema>();
    for (const col of schema) map.set(col.name, col);
    return map;
  });

  let dimensionColumns = $derived(
    schema.filter((col) => col.type !== "number"),
  );
  let measureColumns = $derived(schema.filter((col) => col.type === "number"));

  let supportedDimChannels = $derived(
    getSupportedDimensionEncodingsForChartType(chartType),
  );
  let supportedMeasureChannels = $derived(
    getSupportedMeasureEncodingsForChartType(chartType),
  );
  let requiredChannels = $derived(getRequiredChannelsForChartType(chartType));
  let missingChannels = $derived(
    getMissingRequiredChannels(chartType, {
      dimensions,
      measures,
    }),
  );

  // Prioritize active/required channels plus top visual slots so the shelf stays crisp.
  let visibleDimChannels = $derived.by(() => {
    const used = new Set(
      dimensions.map((d) => d.encoding).filter((e): e is string => Boolean(e)),
    );
    const req = new Set<string>(requiredChannels.dimensions);
    const primary = supportedDimChannels.filter(
      (ch) =>
        req.has(ch) ||
        used.has(ch) ||
        ch === "xAxis" ||
        ch === "yAxis" ||
        ch === "color" ||
        ch === "row" ||
        ch === "column" ||
        ch === "angle" ||
        ch === "hierarchy" ||
        ch === "source" ||
        ch === "target" ||
        ch === "player",
    );
    return primary.length > 0 ? primary : supportedDimChannels.slice(0, 4);
  });

  let visibleMeasureChannels = $derived.by(() => {
    const used = new Set(
      measures.map((m) => m.encoding).filter((e): e is string => Boolean(e)),
    );
    const req = new Set<string>(requiredChannels.measures);
    const primary = supportedMeasureChannels.filter(
      (ch) =>
        req.has(ch) ||
        used.has(ch) ||
        ch === "yAxis" ||
        ch === "xAxis" ||
        ch === "primaryYAxis" ||
        ch === "secondaryYAxis" ||
        ch === "size" ||
        ch === "color" ||
        ch === "angle" ||
        ch === "radius" ||
        ch === "value" ||
        ch === "column",
    );
    return primary.length > 0 ? primary : supportedMeasureChannels.slice(0, 4);
  });

  function channelLabel(ch: string): string {
    return CHANNEL_LABELS[ch] ?? ch;
  }

  function isDateColumn(field: string): boolean {
    const type = schemaByName.get(field)?.type;
    return type === "date" || type === "datetime" || type === "timestamp";
  }

  function encodeMeasureAggValue(m: VBIMeasure): MeasureAggChoice {
    const agg = m.aggregate;
    if (!agg) return "sum";
    if (agg.func === "quantile") return "quantile90";
    if (MEASURE_AGG_OPTIONS.some((opt) => opt.value === agg.func)) {
      return agg.func as MeasureAggChoice;
    }
    return "sum";
  }

  function detectFormatPreset(
    format: VBIMeasureFormat | undefined,
  ): FormatPresetKey {
    if (!format || format.autoFormat) return "auto";
    if (format.type === "percent") return "percent";
    if (format.prefix === "$") return "currency";
    if (format.ratio === 1000000) return "compactM";
    if (format.ratio === 1000) return "compactK";
    if (format.fractionDigits === 2) return "fixed2";
    return "auto";
  }

  function addDimensionToChannel(
    fieldName: string,
    encoding: SupportedDimensionEncoding,
  ): void {
    if (!fieldName) return;
    const col = schemaByName.get(fieldName);
    builder.dimensions.add(fieldName, (node) => {
      node.setAlias(col?.label ?? fieldName);
      node.setEncoding(encoding);
    });
  }

  function addMeasureToChannel(
    fieldName: string,
    encoding: SupportedMeasureEncoding,
  ): void {
    if (!fieldName) return;
    const col = schemaByName.get(fieldName);
    builder.measures.add(fieldName, (node) => {
      node.setAlias(col?.label ?? fieldName);
      node.setEncoding(encoding);
      node.setAggregate({ func: "sum" });
    });
  }

  function reassignDimensionChannel(
    dimId: string,
    encoding: SupportedDimensionEncoding,
  ): void {
    builder.dimensions.update(dimId, (node) => {
      node.setEncoding(encoding);
    });
  }

  function updateDimensionGranularity(
    dimId: string,
    granularity: DateGranularityKey,
  ): void {
    builder.dimensions.update(dimId, (node) => {
      if (granularity === "raw") {
        node.clearAggregate();
      } else {
        node.setAggregate({
          func: granularity as VBIDimensionAggregate["func"],
        });
      }
    });
  }

  function cycleDimensionSort(dim: VBIDimension): void {
    const current = dim.sort?.order;
    builder.dimensions.update(dim.id, (node) => {
      if (!current) node.setSort({ order: "asc" });
      else if (current === "asc") node.setSort({ order: "desc" });
      else node.clearSort();
    });
  }

  function reassignMeasureChannel(
    measureId: string,
    encoding: SupportedMeasureEncoding,
  ): void {
    builder.measures.update(measureId, (node) => {
      node.setEncoding(encoding);
    });
  }

  function updateMeasureAggregate(
    measureId: string,
    choice: MeasureAggChoice,
  ): void {
    builder.measures.update(measureId, (node) => {
      if (choice === "quantile90") {
        node.setAggregate({ func: "quantile", quantile: 0.9 });
      } else {
        node.setAggregate({ func: choice });
      }
    });
  }

  function updateMeasureFormat(
    measureId: string,
    preset: FormatPresetKey,
  ): void {
    const plainFormat = {
      ...FORMAT_PRESETS[preset].format,
    } as VBIMeasureFormat;
    builder.measures.update(measureId, (node) => {
      node.setFormat(plainFormat);
    });
  }

  function cycleMeasureSort(measure: VBIMeasure): void {
    const current = measure.sort?.order;
    builder.measures.update(measure.id, (node) => {
      if (!current) node.setSort({ order: "desc" });
      else if (current === "desc") node.setSort({ order: "asc" });
      else node.clearSort();
    });
  }

  function handleQueryModeChange(mode: VBIQueryMode): void {
    builder.queryMode.setMode(mode);
  }

  function handleLimitChange(raw: string): void {
    const trimmed = raw.trim();
    if (!trimmed) {
      const current = builder.build();
      builder.replaceDSL({ ...current, limit: undefined });
      return;
    }
    const parsed = Number.parseInt(trimmed, 10);
    if (Number.isFinite(parsed) && parsed >= 1) {
      builder.limit.setLimit(parsed);
    }
  }
</script>

<div
  class="space-y-2 border-b border-border bg-surface-subtle/60 px-3 py-2 text-[11px]"
  data-testid="vbi-channel-shelves"
>
  <!-- Missing required channel banner with 1-click quick-bind -->
  {#if missingChannels.dimensions.length > 0 || missingChannels.measures.length > 0}
    <div
      class="flex flex-wrap items-center gap-2 rounded border border-amber-300 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/60 px-2.5 py-1 text-[11px] text-amber-900 dark:text-amber-200"
      data-testid="vbi-missing-channels-banner"
    >
      <span class="font-semibold">Required channels needed:</span>
      {#each missingChannels.dimensions as ch (ch)}
        {@const fallbackDim = dimensionColumns[0]}
        {#if fallbackDim}
          <button
            type="button"
            class="rounded border border-amber-400 bg-surface-card px-2 py-0.5 text-[10px] font-medium text-fg-primary hover:bg-surface-hover"
            onclick={() => addDimensionToChannel(fallbackDim.name, ch)}
            data-testid="vbi-quick-fill-dim-{ch}"
          >
            + Bind {fallbackDim.label ?? fallbackDim.name} → {channelLabel(ch)}
          </button>
        {/if}
      {/each}
      {#each missingChannels.measures as ch (ch)}
        {@const fallbackMeasure =
          measureColumns.find(
            (c) => !measures.some((m) => m.field === c.name),
          ) ?? measureColumns[0]}
        {#if fallbackMeasure}
          <button
            type="button"
            class="rounded border border-amber-400 bg-surface-card px-2 py-0.5 text-[10px] font-medium text-fg-primary hover:bg-surface-hover"
            onclick={() => addMeasureToChannel(fallbackMeasure.name, ch)}
            data-testid="vbi-quick-fill-measure-{ch}"
          >
            + Bind {fallbackMeasure.label ?? fallbackMeasure.name} → {channelLabel(
              ch,
            )}
          </button>
        {/if}
      {/each}
    </div>
  {/if}

  <!-- Visual Channel Mapping Grid: Dimension Channels & Measure Channels -->
  <div class="grid grid-cols-1 lg:grid-cols-2 gap-2">
    <!-- Dimension Visual Channels -->
    <div class="space-y-1">
      <div class="flex items-center justify-between">
        <span
          class="text-[10px] font-semibold uppercase tracking-wide text-fg-muted"
        >
          Dimension Channels ({dimensions.length})
        </span>
      </div>
      <div class="space-y-1">
        {#each visibleDimChannels as channel (channel)}
          {@const mapped = dimensions.filter((d) => d.encoding === channel)}
          {@const isRequired = requiredChannels.dimensions.includes(channel)}
          <div
            class="flex flex-wrap items-center gap-1 rounded border border-border bg-surface-card px-2 py-1"
            data-testid="vbi-dim-channel-{channel}"
          >
            <span
              class="w-20 shrink-0 text-[10px] font-semibold text-fg-secondary"
            >
              {channelLabel(channel)}{isRequired ? " *" : ""}
            </span>

            {#each mapped as dim (dim.id)}
              <div
                class="inline-flex flex-wrap items-center gap-0.5 rounded border border-dimension-border bg-dimension px-1.5 py-0.5 text-[11px] text-dimension-foreground"
                data-testid="vbi-dim-chip-{dim.field}"
              >
                <span class="font-medium mr-0.5">{dim.alias || dim.field}</span>

                <!-- Channel reassignment -->
                {#if supportedDimChannels.length > 1}
                  <select
                    aria-label="Channel for {dim.field}"
                    class="rounded bg-surface-card/70 px-1 py-0 text-[10px] text-fg-primary focus:outline-none"
                    value={dim.encoding ?? channel}
                    onchange={(e) =>
                      reassignDimensionChannel(
                        dim.id,
                        (e.currentTarget as HTMLSelectElement)
                          .value as SupportedDimensionEncoding,
                      )}
                    data-testid="vbi-dim-channel-select-{dim.field}"
                  >
                    {#each supportedDimChannels as chOpt (chOpt)}
                      <option value={chOpt}>{channelLabel(chOpt)}</option>
                    {/each}
                  </select>
                {/if}

                <!-- Date granularity for date/datetime/timestamp columns -->
                {#if isDateColumn(dim.field)}
                  <select
                    aria-label="Date granularity for {dim.field}"
                    class="rounded bg-surface-card/70 px-1 py-0 text-[10px] font-mono text-fg-primary focus:outline-none"
                    value={dim.aggregate?.func ?? "raw"}
                    onchange={(e) =>
                      updateDimensionGranularity(
                        dim.id,
                        (e.currentTarget as HTMLSelectElement)
                          .value as DateGranularityKey,
                      )}
                    data-testid="vbi-dim-granularity-{dim.field}"
                  >
                    {#each DATE_GRANULARITY_OPTIONS as gOpt (gOpt.value)}
                      <option value={gOpt.value}>{gOpt.label}</option>
                    {/each}
                  </select>
                {/if}

                <!-- Sort toggle -->
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:bg-surface-card/60"
                  onclick={() => cycleDimensionSort(dim)}
                  title="Cycle sort order (none / asc / desc)"
                  data-testid="vbi-dim-sort-{dim.field}"
                >
                  {dim.sort?.order === "asc"
                    ? "↑"
                    : dim.sort?.order === "desc"
                      ? "↓"
                      : "↕"}
                </button>

                <!-- Remove -->
                {#if dimensions.length > 1}
                  <button
                    type="button"
                    class="rounded px-1 text-[11px] hover:text-destructive"
                    onclick={() => builder.dimensions.remove(dim.id)}
                    aria-label="Remove {dim.field}"
                    data-testid="vbi-dim-remove-{dim.field}"
                  >
                    ×
                  </button>
                {/if}
              </div>
            {/each}

            {#if dimensionColumns.length > 0}
              <select
                aria-label="Add dimension to {channelLabel(channel)}"
                class="ml-auto rounded border border-dashed border-border bg-surface-subtle px-1.5 py-0.5 text-[10px] text-fg-secondary focus:outline-none"
                value=""
                onchange={(e) => {
                  const sel = e.currentTarget as HTMLSelectElement;
                  if (sel.value) {
                    addDimensionToChannel(sel.value, channel);
                    sel.value = "";
                  }
                }}
                data-testid="vbi-add-dim-{channel}"
              >
                <option value="">+ Field</option>
                {#each dimensionColumns as col (col.name)}
                  <option value={col.name}>{col.label ?? col.name}</option>
                {/each}
              </select>
            {/if}
          </div>
        {/each}
      </div>
    </div>

    <!-- Measure Visual Channels -->
    <div class="space-y-1">
      <div class="flex items-center justify-between">
        <span
          class="text-[10px] font-semibold uppercase tracking-wide text-fg-muted"
        >
          Measure Channels ({measures.length})
        </span>
      </div>
      <div class="space-y-1">
        {#each visibleMeasureChannels as channel (channel)}
          {@const mapped = measures.filter(
            (m) =>
              m.encoding === channel ||
              (!m.encoding && channel === visibleMeasureChannels[0]),
          )}
          {@const isRequired = requiredChannels.measures.includes(channel)}
          <div
            class="flex flex-wrap items-center gap-1 rounded border border-border bg-surface-card px-2 py-1"
            data-testid="vbi-measure-channel-{channel}"
          >
            <span
              class="w-20 shrink-0 text-[10px] font-semibold text-fg-secondary"
            >
              {channelLabel(channel)}{isRequired ? " *" : ""}
            </span>

            {#each mapped as mea (mea.id)}
              <div
                class="inline-flex flex-wrap items-center gap-0.5 rounded border border-measure-border bg-measure px-1.5 py-0.5 text-[11px] text-measure-foreground"
                data-testid="vbi-measure-chip-{mea.field}"
              >
                <span class="font-medium mr-0.5">{mea.alias || mea.field}</span>

                <!-- Statistical aggregation -->
                <select
                  aria-label="Aggregation for {mea.field}"
                  class="rounded bg-surface-card/70 px-1 py-0 font-mono text-[10px] uppercase text-fg-primary focus:outline-none"
                  value={encodeMeasureAggValue(mea)}
                  onchange={(e) =>
                    updateMeasureAggregate(
                      mea.id,
                      (e.currentTarget as HTMLSelectElement)
                        .value as MeasureAggChoice,
                    )}
                  data-testid="vbi-measure-agg-{mea.field}"
                >
                  {#each MEASURE_AGG_OPTIONS as agg (agg.value)}
                    <option value={agg.value}>{agg.label}</option>
                  {/each}
                </select>

                <!-- Number formatting preset -->
                <select
                  aria-label="Number format for {mea.field}"
                  class="rounded bg-surface-card/70 px-1 py-0 text-[10px] text-fg-primary focus:outline-none"
                  value={detectFormatPreset(mea.format)}
                  onchange={(e) =>
                    updateMeasureFormat(
                      mea.id,
                      (e.currentTarget as HTMLSelectElement)
                        .value as FormatPresetKey,
                    )}
                  data-testid="vbi-measure-format-{mea.field}"
                >
                  {#each Object.entries(FORMAT_PRESETS) as [key, item] (key)}
                    <option value={key}>{item.label}</option>
                  {/each}
                </select>

                <!-- Channel reassignment -->
                {#if supportedMeasureChannels.length > 1}
                  <select
                    aria-label="Channel for {mea.field}"
                    class="rounded bg-surface-card/70 px-1 py-0 text-[10px] text-fg-primary focus:outline-none"
                    value={mea.encoding ?? channel}
                    onchange={(e) =>
                      reassignMeasureChannel(
                        mea.id,
                        (e.currentTarget as HTMLSelectElement)
                          .value as SupportedMeasureEncoding,
                      )}
                    data-testid="vbi-measure-channel-select-{mea.field}"
                  >
                    {#each supportedMeasureChannels as chOpt (chOpt)}
                      <option value={chOpt}>{channelLabel(chOpt)}</option>
                    {/each}
                  </select>
                {/if}

                <!-- Sort toggle -->
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:bg-surface-card/60"
                  onclick={() => cycleMeasureSort(mea)}
                  title="Cycle sort order (none / desc / asc)"
                  data-testid="vbi-measure-sort-{mea.field}"
                >
                  {mea.sort?.order === "desc"
                    ? "↓"
                    : mea.sort?.order === "asc"
                      ? "↑"
                      : "↕"}
                </button>

                <!-- Remove -->
                {#if measures.length > 1}
                  <button
                    type="button"
                    class="rounded px-1 text-[11px] hover:text-destructive"
                    onclick={() => builder.measures.remove(mea.id)}
                    aria-label="Remove {mea.field}"
                    data-testid="vbi-measure-remove-{mea.field}"
                  >
                    ×
                  </button>
                {/if}
              </div>
            {/each}

            {#if measureColumns.length > 0}
              <select
                aria-label="Add measure to {channelLabel(channel)}"
                class="ml-auto rounded border border-dashed border-border bg-surface-subtle px-1.5 py-0.5 text-[10px] text-fg-secondary focus:outline-none"
                value=""
                onchange={(e) => {
                  const sel = e.currentTarget as HTMLSelectElement;
                  if (sel.value) {
                    addMeasureToChannel(sel.value, channel);
                    sel.value = "";
                  }
                }}
                data-testid="vbi-add-measure-{channel}"
              >
                <option value="">+ Measure</option>
                {#each measureColumns as col (col.name)}
                  <option value={col.name}>{col.label ?? col.name}</option>
                {/each}
              </select>
            {/if}
          </div>
        {/each}
      </div>
    </div>
  </div>

  <!-- Query Mode (Aggregate vs Detail) & Row Limit -->
  <div class="flex flex-wrap items-center gap-3 pt-1">
    <div class="inline-flex items-center gap-1.5">
      <span
        class="text-[10px] font-semibold uppercase tracking-wide text-fg-muted"
      >
        Query Mode
      </span>
      <div
        class="inline-flex rounded border border-border bg-surface-card p-0.5 text-[10px]"
        role="group"
        aria-label="Query mode"
      >
        <button
          type="button"
          class="rounded px-2 py-0.5 font-medium transition-colors"
          class:bg-surface-active={queryMode === "aggregate"}
          class:text-fg-accent={queryMode === "aggregate"}
          class:text-fg-secondary={queryMode !== "aggregate"}
          onclick={() => handleQueryModeChange("aggregate")}
          data-testid="vbi-query-mode-aggregate"
        >
          Aggregate
        </button>
        <button
          type="button"
          class="rounded px-2 py-0.5 font-medium transition-colors"
          class:bg-surface-active={queryMode === "detail"}
          class:text-fg-accent={queryMode === "detail"}
          class:text-fg-secondary={queryMode !== "detail"}
          onclick={() => handleQueryModeChange("detail")}
          data-testid="vbi-query-mode-detail"
        >
          Detail Rows
        </button>
      </div>
    </div>

    <div class="inline-flex items-center gap-1.5">
      <label
        for="vbi-row-limit-input"
        class="text-[10px] font-semibold uppercase tracking-wide text-fg-muted"
      >
        Limit
      </label>
      <input
        id="vbi-row-limit-input"
        type="number"
        min="1"
        max="10000"
        placeholder="All"
        class="w-20 rounded border border-border bg-surface-card px-1.5 py-0.5 font-mono text-[11px] text-fg-primary focus:outline-none"
        value={limit ?? ""}
        onchange={(e) =>
          handleLimitChange((e.currentTarget as HTMLInputElement).value)}
        data-testid="vbi-limit-input"
      />
    </div>
  </div>
</div>
