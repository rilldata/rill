<script lang="ts">
  import { validateVbiChartDSL } from "../dsl";
  import VbiChartCanvas from "../VbiChartCanvas.svelte";
  import VbiChartWorkbench from "../VbiChartWorkbench.svelte";
  import {
    AD_BIDS_ROWS,
    AD_BIDS_SCHEMA,
    GALLERY_CARDS,
    INVALID_CHAT_VBI_JSON,
    PREVIEW_PRESETS,
    VALID_CHAT_VBI_JSON,
  } from "./sample-datasets";

  let themeMode = $state<"light" | "dark">("light");
  let activeTab = $state<"workbench" | "gallery" | "validator">("workbench");
  let selectedPresetId = $state(PREVIEW_PRESETS[0].id);
  let jsonInput = $state(VALID_CHAT_VBI_JSON);

  let activePreset = $derived(
    PREVIEW_PRESETS.find((p) => p.id === selectedPresetId) ??
      PREVIEW_PRESETS[0],
  );

  // Sync Rill's `:root.dark` class so Tailwind semantic tokens & Canvas themes stay locked together.
  $effect(() => {
    if (typeof document !== "undefined") {
      document.documentElement.classList.toggle("dark", themeMode === "dark");
    }
  });

  let parsedValidatorState = $derived.by(() => {
    try {
      const parsed: unknown = JSON.parse(jsonInput);
      return validateVbiChartDSL(parsed);
    } catch (error) {
      return {
        ok: false as const,
        error: `JSON syntax error: ${error instanceof Error ? error.message : String(error)}`,
        issues: [{ path: "", message: "Invalid JSON syntax" }],
      };
    }
  });
</script>

<div class="min-h-screen bg-surface-base text-fg-primary flex flex-col">
  <!-- Rill-native top bar -->
  <header
    class="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 border-b border-border bg-surface-card px-5 py-3"
  >
    <div class="flex items-center gap-3">
      <div
        class="flex size-7 items-center justify-center rounded-md bg-accent-primary text-xs font-bold text-white"
      >
        R
      </div>
      <div>
        <div class="flex items-center gap-2">
          <h1 class="text-sm font-semibold text-fg-primary">
            Rill · Headless VBI Visual Query Workbench
          </h1>
          <span
            class="rounded-full border border-border bg-surface-subtle px-2 py-0.5 text-[10px] font-mono text-fg-secondary"
          >
            @visactor/vbi@0.10.2 · opt-in
          </span>
        </div>
        <p class="text-[11px] text-fg-muted">
          Nested AND/OR Filter Tree (WHERE &amp; HAVING) · Visual Channel
          Mapping · 36+ VChart/VTable Canvas types · DuckDB SQL · Yjs Undo/Redo
        </p>
      </div>
    </div>

    <div class="flex items-center gap-2">
      <!-- View tabs -->
      <nav
        class="inline-flex rounded-md border border-border bg-surface-subtle p-0.5 text-xs"
        aria-label="Preview views"
      >
        <button
          type="button"
          class="rounded px-3 py-1 font-medium transition-colors"
          class:bg-surface-card={activeTab === "workbench"}
          class:text-fg-primary={activeTab === "workbench"}
          class:shadow-sm={activeTab === "workbench"}
          class:text-fg-secondary={activeTab !== "workbench"}
          onclick={() => (activeTab = "workbench")}
          data-testid="preview-tab-workbench"
        >
          Visual Query Workbench
        </button>
        <button
          type="button"
          class="rounded px-3 py-1 font-medium transition-colors"
          class:bg-surface-card={activeTab === "gallery"}
          class:text-fg-primary={activeTab === "gallery"}
          class:shadow-sm={activeTab === "gallery"}
          class:text-fg-secondary={activeTab !== "gallery"}
          onclick={() => (activeTab = "gallery")}
          data-testid="preview-tab-gallery"
        >
          Multi-Chart Gallery
        </button>
        <button
          type="button"
          class="rounded px-3 py-1 font-medium transition-colors"
          class:bg-surface-card={activeTab === "validator"}
          class:text-fg-primary={activeTab === "validator"}
          class:shadow-sm={activeTab === "validator"}
          class:text-fg-secondary={activeTab !== "validator"}
          onclick={() => (activeTab = "validator")}
          data-testid="preview-tab-validator"
        >
          AI Chat DSL Guard
        </button>
      </nav>

      <!-- Light / Dark mode switcher -->
      <button
        type="button"
        class="rounded-md border border-border bg-surface-card px-3 py-1.5 text-xs font-medium text-fg-primary hover:bg-surface-hover transition-colors"
        onclick={() => (themeMode = themeMode === "light" ? "dark" : "light")}
        data-testid="preview-theme-toggle"
      >
        {themeMode === "light" ? "☾ Dark Mode" : "☀ Light Mode"}
      </button>
    </div>
  </header>

  <main class="flex-1 mx-auto w-full max-w-[1440px] p-5 space-y-4">
    {#if activeTab === "workbench"}
      <!-- Showcase Presets bar -->
      <div
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-card px-4 py-2.5"
      >
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="text-xs font-semibold text-fg-secondary mr-1">
            Presets:
          </span>
          {#each PREVIEW_PRESETS as preset (preset.id)}
            <button
              type="button"
              class="inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium transition-colors"
              class:border-accent-primary={selectedPresetId === preset.id}
              class:bg-surface-active={selectedPresetId === preset.id}
              class:text-fg-accent={selectedPresetId === preset.id}
              class:border-border={selectedPresetId !== preset.id}
              class:text-fg-secondary={selectedPresetId !== preset.id}
              onclick={() => (selectedPresetId = preset.id)}
              data-testid="preview-preset-{preset.id}"
            >
              <span>{preset.label}</span>
              <span
                class="rounded bg-surface-subtle px-1 py-0 text-[9px] font-mono uppercase text-fg-muted"
              >
                {preset.badge}
              </span>
            </button>
          {/each}
        </div>
        <span class="text-[11px] text-fg-muted">
          {activePreset.description}
        </span>
      </div>

      {#key activePreset.id}
        <VbiChartWorkbench
          rows={activePreset.rows}
          schema={activePreset.schema}
          initialDsl={activePreset.initialDsl}
          tableName={activePreset.tableName}
          title={activePreset.label}
          defaultShowFilters={activePreset.defaultShowFilters ?? false}
          {themeMode}
          height="420px"
        />
      {/key}
    {:else if activeTab === "gallery"}
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {#each GALLERY_CARDS as card (card.id)}
          <section
            class="flex flex-col rounded-lg border border-border bg-surface-card overflow-hidden shadow-sm"
            data-testid="gallery-card-{card.id}"
          >
            <div
              class="flex items-center justify-between border-b border-border bg-surface-subtle px-3.5 py-2"
            >
              <div>
                <h2 class="text-xs font-semibold text-fg-primary">
                  {card.title}
                </h2>
                <p class="text-[11px] text-fg-muted">{card.subtitle}</p>
              </div>
              <span
                class="rounded bg-surface-card border border-border px-2 py-0.5 text-[10px] font-mono text-fg-secondary"
              >
                {card.dsl.chartType}
              </span>
            </div>
            <div class="p-2">
              <VbiChartCanvas
                dsl={card.dsl}
                rows={AD_BIDS_ROWS}
                schema={AD_BIDS_SCHEMA}
                {themeMode}
                height="300px"
              />
            </div>
          </section>
        {/each}
      </div>
    {:else}
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <section
          class="flex flex-col rounded-lg border border-border bg-surface-card overflow-hidden"
        >
          <div
            class="flex items-center justify-between border-b border-border bg-surface-subtle px-3.5 py-2"
          >
            <span class="text-xs font-semibold text-fg-primary">
              Untrusted AI Chat `vbiSpec` Input
            </span>
            <div class="flex items-center gap-1.5">
              <button
                type="button"
                class="rounded border border-border bg-surface-card px-2 py-0.5 text-[11px] text-fg-secondary hover:bg-surface-hover"
                onclick={() => (jsonInput = VALID_CHAT_VBI_JSON)}
                data-testid="validator-load-valid"
              >
                Load Valid DSL
              </button>
              <button
                type="button"
                class="rounded border border-border bg-surface-card px-2 py-0.5 text-[11px] text-fg-secondary hover:bg-surface-hover"
                onclick={() => (jsonInput = INVALID_CHAT_VBI_JSON)}
                data-testid="validator-load-invalid"
              >
                Load Malformed LLM JSON
              </button>
            </div>
          </div>
          <div class="p-3 flex flex-col gap-2">
            <textarea
              bind:value={jsonInput}
              rows={16}
              class="w-full rounded border border-border bg-surface-subtle p-2.5 font-mono text-[11px] text-fg-primary focus:outline-none"
              aria-label="VBIChartDSL JSON input"
            ></textarea>
            <div
              class="rounded border p-2.5 text-xs"
              class:border-green-500={parsedValidatorState.ok}
              class:bg-green-50={parsedValidatorState.ok &&
                themeMode === "light"}
              class:border-destructive={!parsedValidatorState.ok}
              data-testid="validator-status"
            >
              {#if parsedValidatorState.ok}
                <span class="font-semibold text-green-700 dark:text-green-400">
                  ✓ Valid VBIChartDSL
                </span>
                <span class="text-fg-secondary ml-1">
                  (validated by @visactor/vbi Zod v4 schema without touching
                  host Zod v3)
                </span>
              {:else}
                <span class="font-semibold text-destructive">
                  ✗ Rejected before render:
                </span>
                <span class="text-fg-secondary ml-1">
                  {parsedValidatorState.error}
                </span>
              {/if}
            </div>
          </div>
        </section>

        <section
          class="flex flex-col rounded-lg border border-border bg-surface-card overflow-hidden"
        >
          <div
            class="border-b border-border bg-surface-subtle px-3.5 py-2 text-xs font-semibold text-fg-primary"
          >
            Guarded Canvas Output
          </div>
          <div class="p-3 flex-1">
            {#if parsedValidatorState.ok}
              <VbiChartCanvas
                dsl={parsedValidatorState.dsl}
                rows={AD_BIDS_ROWS}
                schema={AD_BIDS_SCHEMA}
                {themeMode}
                height="380px"
              />
            {:else}
              <VbiChartCanvas
                dsl={{
                  connectorId: "invalid",
                  chartType: "invalid",
                  dimensions: [],
                  measures: [],
                  theme: themeMode,
                  locale: "en-US",
                  version: 0,
                }}
                rows={AD_BIDS_ROWS}
                {themeMode}
                height="380px"
              />
            {/if}
          </div>
        </section>
      </div>
    {/if}
  </main>
</div>
