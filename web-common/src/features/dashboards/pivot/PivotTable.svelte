<script lang="ts">
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import VirtualTooltip from "@rilldata/web-common/components/virtualized-table/VirtualTooltip.svelte";
  import type { PrecisionChipProps } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import FlatTable from "@rilldata/web-common/features/dashboards/pivot/FlatTable.svelte";
  import type { PivotClickSelectionState } from "@rilldata/web-common/features/dashboards/pivot/pivot-click-selection";
  import {
    getDimensionColumnProps,
    getMeasureColumnProps,
    getRowMeasureSlotProps,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-column-definition";
  import {
    getNextRowLimit,
    PIVOT_ROW_HEADER_KEY,
    PIVOT_TOTALS_ROW_ID,
    SHOW_MORE_BUTTON,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
  import {
    getRowExpansion,
    toExpandedOverrides,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-level";
  import {
    getMeasureRowCount,
    getRowLevelKeys,
    hasMeasureSubRows,
    hasMeasuresOnRows,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-row-levels";
  import { NUM_ROWS_PER_PAGE } from "@rilldata/web-common/features/dashboards/pivot/pivot-infinite-scroll";
  import type { PivotRowSelectionState } from "@rilldata/web-common/features/dashboards/pivot/pivot-row-selection";
  import {
    fromTableSorting,
    toTableSorting,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-sorting";
  import {
    isElement,
    isShowMoreRow,
    splitPivotChips,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
  import {
    buildExpandKey,
    childExpandKey,
    parentExpandKey,
  } from "@rilldata/web-common/features/dashboards/pivot/pivot-expand-keys";
  import { copyToClipboard } from "@rilldata/web-common/lib/actions/copy-to-clipboard";
  import { createVirtualizer } from "@tanstack/svelte-virtual";
  import { onMount } from "svelte";
  import type { Readable } from "svelte/store";
  import { derived } from "svelte/store";
  import {
    type Column,
    type ExpandedState,
    type SortingState,
    type TableOptions,
    createRow,
    createSvelteTable,
    expandRows,
    getCoreRowModel,
    memo,
  } from "tanstack-table-8-svelte-5";
  import NestedTable from "./NestedTable.svelte";
  import {
    type CellFormatter,
    computePivotMeasureDomains,
    makeCellFormatter,
  } from "./pivot-conditional-formatting";
  import type {
    PivotColumnStyles,
    PivotDataRow,
    PivotDataStore,
    PivotDataStoreConfig,
    PivotState,
  } from "./types";

  // Distance threshold (in pixels) for triggering data fetch
  const ROW_THRESHOLD = 200;
  // Rows and headers keep a uniform height: the text-xs line height per line
  // plus the cell's vertical padding, so virtualization stays fixed-size.
  // That is 24px for a row and 30px for a header of one line.
  const LINE_HEIGHT = 16;
  const CELL_VERTICAL_PADDING = 8;
  const HEADER_VERTICAL_PADDING = 14;

  export let pivotDataStore: PivotDataStore;
  export let widthScopeKey: string;
  export let config: Readable<PivotDataStoreConfig>;
  export let pivotState: Readable<PivotState>;
  // Precision chip for a measure column header; undefined when the measure has no exact variant.
  export let precisionFor:
    | ((measureName: string) => PrecisionChipProps | undefined)
    | undefined = undefined;
  export let canShowDataViewer = false;
  export let border = true;
  export let overscan = 20;
  export let rounded = true;
  export let fillWidth = false;
  // Per-column presentation overrides keyed by column id (see PivotColumnStyles).
  export let columnStyles: PivotColumnStyles = {};
  // Shrink the columns so the table fits the container instead of scrolling.
  // Only applied with fillWidth, since otherwise the wrapper tracks the content
  // width and a reactive fit would feed back on itself.
  export let fitToWidth = false;
  // Wrap dimension cells / header labels over `wrapLines` lines.
  export let wrapText = false;
  export let wrapHeaders = false;
  export let wrapLines = 2;
  // Multiplier for the table's font size, such as a canvas component's text
  // size preset. Row heights and the column width estimates follow it.
  export let textScale = 1;
  // Called when the user finishes resizing a column; null means the column was
  // reset to its automatic width.
  export let onColumnResizeEnd:
    | ((columnId: string, width: number | null) => void)
    | undefined = undefined;
  export let setPivotExpanded: (expanded: ExpandedState) => void;
  export let setPivotSort: (sorting: SortingState) => void;
  export let setPivotRowPage: (page: number) => void;
  export let setPivotActiveCell:
    | ((rowId: string, columnId: string) => void)
    | undefined = undefined;
  export let setPivotOutermostRowLimit: ((limit: number) => void) | undefined =
    undefined;
  export let setPivotRowLimitForExpanded:
    | ((expandIndex: string, limit: number) => void)
    | undefined = undefined;
  export let onCellClickToFilter:
    | ((
        rowId: string,
        columnId: string,
        isRowHeader: boolean,
        rowData: PivotDataRow,
      ) => void)
    | undefined = undefined;
  export let onColumnHeaderClick:
    | ((dimensionPath: Record<string, string>) => void)
    | undefined = undefined;
  export let enableClickToFilter = false;
  export let rowSelectionState: PivotRowSelectionState | undefined = undefined;
  export let clickSelection: PivotClickSelectionState | undefined = undefined;

  const options: Readable<TableOptions<PivotDataRow>> = derived(
    [pivotDataStore, pivotState, config],
    ([pivotData, state, cfg]) => {
      const rowDims = cfg.rowDimensionNames;
      // The levels of a nested table: the measures come last when they are on rows.
      const rowLevels = getRowLevelKeys(cfg);
      // The table reads every expanded loaded row, whether the expand level
      // or a hand toggle opened it; a toggle is stored as a hand toggle.
      const expansion = getRowExpansion(state, rowDims, pivotData.data, {
        measureRows: getMeasureRowCount(cfg),
      });
      const expanded: Record<string, boolean> = Object.fromEntries(
        expansion.keys.map((key) => [key, true]),
      );
      // With measures on rows, a sort on the first row dimension shows on the
      // merged row header.
      const tableSorting = toTableSorting(state.sorting, cfg);
      return {
        // Copy the array: expanded sub-rows are merged into the existing rows
        // in place, and tanstack only rebuilds its row model when the data
        // array identity changes.
        data: [...pivotData.data],
        columns: pivotData.columnDef,
        // Value-based, hierarchical row ids (parent id + this row's dimension
        // and value) so expansion survives sorting, adding a field, and data
        // refreshes.
        getRowId: (row, _index, parent) => {
          if (cfg.isFlat) {
            return buildExpandKey(
              rowDims,
              rowDims.map((dim) => row[dim]),
            );
          }
          // Nested rows store their own value under rowLevels[0] at every depth.
          const depth = parent ? parent.depth + 1 : 0;
          return childExpandKey(
            parent?.id ?? "",
            rowLevels[depth],
            row[rowLevels[0]],
          );
        },
        state: {
          expanded,
          sorting: tableSorting,
        },
        onExpandedChange: (updater) => {
          const next =
            typeof updater === "function" ? updater(expanded) : updater;
          setPivotExpanded(
            toExpandedOverrides(state, expansion.levelKeys, expanded, next),
          );
        },
        getSubRows: (row) => row.subRows,
        // With measures on rows, the rows of the last row dimension always
        // show their measure rows, with no caret to hide them.
        getIsRowExpanded: (row) =>
          hasMeasureSubRows(cfg, row.depth) || !!expanded[row.id],
        getRowCanExpand: (row) =>
          !hasMeasureSubRows(cfg, row.depth) && !!row.subRows?.length,
        onSortingChange: (updater) => {
          const sorting =
            typeof updater === "function" ? updater(tableSorting) : updater;
          setPivotSort(fromTableSorting(sorting, cfg));
        },
        // Each row, then its sub-rows when getIsRowExpanded says so. tanstack's
        // getExpandedRowModel expands nothing while the expanded state is
        // empty, but the measure rows show whatever the state; and tanstack
        // keeps the first row model a table is given, so this one has to serve
        // both layouts.
        getExpandedRowModel: (table) =>
          memo(
            () => [table.getState().expanded, table.getPreExpandedRowModel()],
            (_expanded, rowModel) => expandRows(rowModel),
            { key: false },
          ),
        getCoreRowModel: getCoreRowModel(),
        enableSortingRemoval: false,
        enableExpanding: true,
      };
    },
  );

  $: table = createSvelteTable(options);

  let containerRefElement: HTMLDivElement;
  let containerWidth = 0;
  let flatTable: FlatTable | undefined;
  let nestedTable: NestedTable | undefined;
  let rowScrollOffset = 0;
  let scrollLeft = 0;
  let timeout: ReturnType<typeof setTimeout>;
  let leftCell = true;
  let ignoreInitialTimeout = false;

  $: timeDimension = $config.time.timeDimension;
  $: hasColumnDimension =
    splitPivotChips($pivotState.columns).dimension.length > 0;
  $: reachedEndForRows = !!$pivotDataStore?.reachedEndForRowData;
  $: assembled = $pivotDataStore.assembled;
  $: dataRows = $pivotDataStore.data;
  $: totalsRowPosition = $pivotState.totalsRowPosition ?? "top";
  $: isFlat = $config.isFlat;
  $: hasMeasureContextColumns = $config.enableComparison;

  $: measuresOnRows = hasMeasuresOnRows($config);
  // Every measure's props: the leaf columns of the classic layout, and the
  // per-row formatting of a pivot with measures on rows.
  $: measureProps = getMeasureColumnProps($config);
  // The columns the table lays out as measure columns: the measures, or the
  // value slots every measure row shares when measures are on rows.
  $: measures = measuresOnRows
    ? getRowMeasureSlotProps($config, measureProps)
    : measureProps;
  // The row levels: the measures are the last level when they are on rows.
  $: rowDimensions = [
    ...getDimensionColumnProps($config.rowDimensionNames, $config),
    ...(measuresOnRows
      ? [{ label: m.dashboard_measures(), name: PIVOT_ROW_HEADER_KEY }]
      : []),
  ];

  // Per-measure conditional formatting, with the color domains of
  // computePivotMeasureDomains. The row-totals column is always excluded, and
  // the grand-totals row is not part of the data. Recomputes when the data,
  // the columns or the formatting config changes.
  $: cellFormatters = buildCellFormatters(
    $pivotDataStore.data,
    $table.getAllLeafColumns(),
    $config.pivot.measureFormatting,
    $config.allMeasures,
  );

  $: effectiveFitToWidth = fitToWidth && fillWidth;
  $: wrapAnyCells =
    wrapText || Object.values(columnStyles).some((style) => style?.wrap);
  // The line height follows the text scale; the padding does not.
  $: lineHeight = LINE_HEIGHT * textScale;
  $: rowHeight = Math.round(
    lineHeight * (wrapAnyCells ? wrapLines : 1) + CELL_VERTICAL_PADDING,
  );
  $: headerHeight = Math.round(
    lineHeight * (wrapHeaders ? wrapLines : 1) + HEADER_VERTICAL_PADDING,
  );

  $: headerGroups = $table.getHeaderGroups();
  $: totalHeaderHeight = headerGroups.length * headerHeight;

  $: rows = $table.getRowModel().rows;

  // The grand-totals row is kept out of the row model so data row ids match
  // their index in the pivot data. It is a standalone tanstack row (built
  // against the same table so the column cell renderers work unchanged) that
  // the table components pin to the top or the bottom of the body.
  $: totalsRow = $pivotDataStore.totalsRowData
    ? createRow(
        $table,
        PIVOT_TOTALS_ROW_ID,
        $pivotDataStore.totalsRowData,
        0,
        0,
      )
    : undefined;

  $: virtualizer = createVirtualizer<HTMLDivElement, HTMLTableRowElement>({
    count: rows.length,
    getScrollElement: () => containerRefElement,
    estimateSize: () => rowHeight,
    overscan,
    initialOffset: rowScrollOffset,
  });

  $: virtualRows = $virtualizer.getVirtualItems();
  $: totalRowSize = $virtualizer.getTotalSize();

  // A store that queries only shown rows loads an expanded row's children once
  // the row, or one of its children such as their loading row, is in view.
  // Rows rendered as overscan don't count: before its children load,
  // an expanded row takes only two rows, so the overscan alone would reach
  // dozens of them.
  $: visibleRange = $virtualizer.range;
  $: $pivotDataStore.showRows?.(
    visibleRange
      ? rows
          .slice(visibleRange.startIndex, visibleRange.endIndex + 1)
          .flatMap((row) => [
            ...(row.getIsExpanded() ? [row.id] : []),
            ...(row.parentId ? [row.parentId] : []),
          ])
      : [],
  );

  $: rowScrollOffset = $virtualizer?.scrollOffset || 0;

  // In this virtualization model, we create buffer rows before and after our real data
  // This maintains the "correct" scroll position when the user scrolls
  $: [before, after] = virtualRows.length
    ? [
        virtualRows[0].start,
        totalRowSize - virtualRows[virtualRows.length - 1].end,
      ]
    : [0, 0];

  $: clickToFilterEnabled = enableClickToFilter && !!onCellClickToFilter;
  function getCustomShortcuts(rowHeader: boolean) {
    if (clickToFilterEnabled) {
      return [
        { description: m.dashboard_filter_by_value(), shortcut: "Click" },
      ];
    }
    if (canShowDataViewer && !rowHeader) {
      return [
        {
          description: m.dashboard_view_raw_aggregated_data(),
          shortcut: "Click",
        },
      ];
    }
    return [];
  }

  function buildCellFormatters(
    rows: PivotDataRow[],
    leafColumns: Column<PivotDataRow>[],
    measureFormatting: PivotState["measureFormatting"],
    allMeasures: PivotDataStoreConfig["allMeasures"],
  ): Map<string, CellFormatter> {
    const formatters = new Map<string, CellFormatter>();
    if (!measureFormatting || Object.keys(measureFormatting).length === 0) {
      return formatters;
    }

    // The columns that show a formatted measure's values: not its comparison
    // columns, which carry no format, nor the row totals. The value column of
    // a pivot with measures on rows names no measure: its cells take the
    // measure of their row.
    const domains = computePivotMeasureDomains(
      rows,
      leafColumns.flatMap(({ columnDef }) => {
        const meta = columnDef.meta;
        if (!("accessorKey" in columnDef) || !meta || meta.isRowTotal) {
          return [];
        }
        const key = String(columnDef.accessorKey);
        if (meta.rowMeasureSuffix !== undefined) {
          return meta.rowMeasureSuffix === "" ? [{ key }] : [];
        }
        return meta.conditionalFormat && meta.measureName
          ? [{ key, measureName: meta.measureName }]
          : [];
      }),
      measureFormatting,
    );
    for (const [measureName, fmt] of Object.entries(measureFormatting)) {
      if (fmt.mode === "rules") {
        formatters.set(measureName, makeCellFormatter(fmt));
        continue;
      }
      const domain = domains.get(measureName);
      if (domain) {
        // Heatmap gradients flip for lower-is-better measures so low values
        // get the "good" end of the scheme.
        const lowerIsBetter =
          allMeasures.find((m) => m.name === measureName)?.lowerIsBetter ??
          false;
        formatters.set(
          measureName,
          makeCellFormatter(fmt, domain, lowerIsBetter),
        );
      }
    }
    return formatters;
  }

  /**
   * One-shot resize of every column so the table fits the space available to
   * it. The wrapper is `w-fit`, so its own width tracks the content; the
   * available width is measured from the parent's content box instead, minus
   * the wrapper's own horizontal border.
   */
  export function fitColumnsToWidth() {
    const parent = containerRefElement?.parentElement;
    if (!parent) return;
    const parentStyle = getComputedStyle(parent);
    const wrapperStyle = getComputedStyle(containerRefElement);
    const availableWidth =
      parent.clientWidth -
      parseFloat(parentStyle.paddingLeft) -
      parseFloat(parentStyle.paddingRight) -
      parseFloat(wrapperStyle.borderLeftWidth) -
      parseFloat(wrapperStyle.borderRightWidth);
    if (!(availableWidth > 0)) return;
    (isFlat ? flatTable : nestedTable)?.fitColumnsToWidth(availableWidth);
  }

  const handleScroll = (containerRefElement?: HTMLDivElement | null) => {
    if (containerRefElement) {
      if (hovering) hovering = null;
      const { scrollHeight, scrollTop, clientHeight } = containerRefElement;
      const bottomEndDistance = scrollHeight - scrollTop - clientHeight;
      scrollLeft = containerRefElement.scrollLeft;

      const isReachingPageEnd = bottomEndDistance < ROW_THRESHOLD;
      const canFetchMoreData =
        !$pivotDataStore.isFetching && !reachedEndForRows;
      const hasMoreDataThanOnePage = rows.length >= NUM_ROWS_PER_PAGE;

      if (isReachingPageEnd && hasMoreDataThanOnePage && canFetchMoreData) {
        setPivotRowPage($pivotState.rowPage + 1);
      }
    }
  };

  onMount(() => {
    // wait for layout to be calculated
    requestAnimationFrame(() => {
      handleScroll(containerRefElement);
    });
  });

  let hoverPosition: DOMRect;
  let hovering: HoveringData | null = null;

  type HoveringData = {
    value: string | number | null;
    rowHeader: boolean;
  };

  function onCellClick(e: MouseEvent) {
    if (!(e.target instanceof HTMLElement)) return;

    // Find the closest td element that has the data attributes
    const td = e.target.closest("td");
    if (!td || !(td instanceof HTMLElement)) return;

    const rowId = td.dataset.rowid;
    const columnId = td.dataset.columnid;
    const rowHeader = td.dataset.rowheader === "true";

    if (rowId === undefined || columnId === undefined) return;

    if (rowId === PIVOT_TOTALS_ROW_ID) {
      // The totals row is not in the row model. It never filters, but the
      // Explore data viewer can still show the rows behind a totals cell.
      if (
        !rowHeader &&
        !onCellClickToFilter &&
        setPivotActiveCell &&
        canShowDataViewer
      ) {
        setPivotActiveCell(rowId, columnId);
      }
      return;
    }

    const row = $table.getRow(rowId);
    if (!row) return;

    // "Show More" rows only respond to a row-header click, which increases the
    // limit. All other cells in that row are inert (no filtering / active cell).
    if (isShowMoreRow(row)) {
      if (!rowHeader) return;

      const rowData = row.original;
      const currentLimit = rowData.__currentLimit as number;
      const nextLimit = getNextRowLimit(currentLimit);

      if (!nextLimit) return;

      // The outermost "Show more" row sits at the top level (its parent key
      // is the root ""); a nested one has a real parent node whose child
      // limit we raise.
      const parentKey = parentExpandKey(rowId);

      if (parentKey === "") {
        // Handle outermost dimension "Show more" click
        if (setPivotOutermostRowLimit) {
          setPivotOutermostRowLimit(nextLimit);
        }
      } else {
        // Handle nested dimension "Show more" click
        if (setPivotRowLimitForExpanded) {
          setPivotRowLimitForExpanded(parentKey, nextLimit);
        }
      }
      return;
    }

    if (rowHeader && !onCellClickToFilter) {
      // Legacy expand behavior: when no filter callback, row headers expand/collapse.
      // When onCellClickToFilter is present, expand is handled by the chevron icon
      // in PivotExpandableCell (stopPropagation), so row header clicks filter instead.
      if (row.getCanExpand()) row.getToggleExpandedHandler()();
    } else {
      // Set active cell for Explore data viewer (if enabled)
      if (setPivotActiveCell && canShowDataViewer) {
        setPivotActiveCell(rowId, columnId);
      }

      // Apply click-to-filter (Canvas or future Explore)
      if (onCellClickToFilter) {
        onCellClickToFilter(rowId, columnId, rowHeader, row.original);
      }
    }
  }

  function onTableLeave() {
    clearTimeout(timeout);

    hovering = null;
    ignoreInitialTimeout = false;
  }

  function handleClick(e: MouseEvent) {
    if (!isElement(e.target)) return;

    // Row dimension cells render an inner component (PivotExpandableCell), so the
    // event target is a child element. Resolve the cell that carries the data attributes.
    const td = e.target.closest("td");
    const value = td?.dataset.value;
    if (value === undefined || value === SHOW_MORE_BUTTON) return;

    copyToClipboard(value);
  }

  function onMouseMove(
    e: MouseEvent & {
      target: EventTarget & Window;
    },
  ) {
    clearTimeout(timeout);

    if (ignoreInitialTimeout) {
      handleTooltip(e);
      return;
    } else {
      timeout = setTimeout(() => {
        handleTooltip(e);
      }, 400);
    }
  }

  function handleTooltip(e: MouseEvent) {
    // Element is not a cell or we haven't left the cell for the current tooltip
    if (!leftCell || !(e.target instanceof HTMLElement)) return;

    // Row dimension cells render an inner component (PivotExpandableCell), so the
    // event target is a child element. Resolve the cell that carries the data attributes.
    const td = e.target.closest("td");
    const value = td?.dataset.value;

    if (!td || value === undefined) return;

    if (value === SHOW_MORE_BUTTON) return;

    leftCell = false;
    td.addEventListener("mouseleave", () => (leftCell = true), {
      once: true,
    });

    ignoreInitialTimeout = true;

    hovering = {
      value,
      rowHeader: td.dataset.rowheader === "true",
    };
    hoverPosition = td.getBoundingClientRect();
  }
</script>

<div
  class:border
  class:rounded-sm={rounded}
  class="table-wrapper relative"
  style:--row-height="{rowHeight}px"
  style:--header-height="{headerHeight}px"
  style:--total-header-height="{totalHeaderHeight + 1}px"
  style:--wrap-lines={wrapLines}
  style:--text-scale={textScale === 1 ? undefined : textScale}
  bind:this={containerRefElement}
  bind:clientWidth={containerWidth}
  class:w-full={fillWidth}
  class:w-fit={!fillWidth}
  onscroll={() => handleScroll(containerRefElement)}
>
  {#if isFlat}
    <FlatTable
      bind:this={flatTable}
      {headerGroups}
      {rows}
      {virtualRows}
      {measures}
      {cellFormatters}
      {totalsRow}
      {totalsRowPosition}
      {dataRows}
      {before}
      {after}
      {totalRowSize}
      {canShowDataViewer}
      {enableClickToFilter}
      {hasMeasureContextColumns}
      {rowSelectionState}
      {clickSelection}
      config={$config}
      activeCell={$pivotState.activeCell}
      {precisionFor}
      {assembled}
      {onMouseMove}
      {onCellClick}
      {onTableLeave}
      {fillWidth}
      {containerWidth}
      {headerHeight}
      {textScale}
      {columnStyles}
      fitToWidth={effectiveFitToWidth}
      {wrapText}
      {wrapHeaders}
      {onColumnResizeEnd}
      onCellCopy={handleClick}
    />
  {:else}
    <NestedTable
      bind:this={nestedTable}
      {headerGroups}
      {rows}
      {virtualRows}
      {widthScopeKey}
      {before}
      {after}
      {timeDimension}
      {totalsRow}
      {totalsRowPosition}
      {totalRowSize}
      {rowDimensions}
      {hasColumnDimension}
      {dataRows}
      {measures}
      {measureProps}
      {measuresOnRows}
      {cellFormatters}
      {canShowDataViewer}
      {enableClickToFilter}
      {rowSelectionState}
      {clickSelection}
      {onColumnHeaderClick}
      activeCell={$pivotState.activeCell}
      {precisionFor}
      {assembled}
      {scrollLeft}
      {containerRefElement}
      {onMouseMove}
      {onCellClick}
      {onTableLeave}
      {fillWidth}
      {containerWidth}
      {headerHeight}
      {textScale}
      {columnStyles}
      fitToWidth={effectiveFitToWidth}
      {wrapText}
      {wrapHeaders}
      {onColumnResizeEnd}
      onCellCopy={handleClick}
    />
  {/if}
</div>

{#if hovering}
  <VirtualTooltip
    sortable
    {hovering}
    {hoverPosition}
    pinned={false}
    customShortcuts={getCustomShortcuts(hovering.rowHeader)}
  />
{/if}

<style lang="postcss">
  .table-wrapper {
    @apply overflow-auto h-fit max-h-full max-w-full;
    @apply z-40 select-none;
  }

  /* With `fillWidth` the columns fill the wrapper's client width,
     which a classic vertical scrollbar narrows when it appears.
     A table that fits only without scrollbars then loops:
     the narrowed columns drop the scrollbars, the wider client width widens the columns,
     and the overflow brings the scrollbars back on the next frame.
     Reserving the scrollbar's space keeps the client width fixed. */
  .table-wrapper.w-full {
    scrollbar-gutter: stable;
  }
</style>
