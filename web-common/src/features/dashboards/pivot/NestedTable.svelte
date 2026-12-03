<script lang="ts">
  import ArrowDown from "@rilldata/web-common/components/icons/ArrowDown.svelte";
  import type { PrecisionChipProps } from "@rilldata/web-common/features/dashboards/exact-measures/exact-measures";
  import { precisionForColumn } from "@rilldata/web-common/features/dashboards/pivot/pivot-utils";
  import Resizer from "@rilldata/web-common/layout/Resizer.svelte";
  import { modified } from "@rilldata/web-common/lib/actions/modified-click";
  import { writable } from "svelte/store";
  import type { Cell, HeaderGroup, Row } from "tanstack-table-8-svelte-5";
  import { flexRender } from "tanstack-table-8-svelte-5";
  import { cellInspectorStore } from "../stores/cell-inspector-store";
  import {
    nestedCellState,
    nestedHeaderState,
    nestedRowState,
  } from "./pivot-cell-classes";
  import {
    dimKeyFromRow,
    nestedDimKeyFromRow,
    type PivotClickSelectionState,
  } from "./pivot-click-selection";
  import {
    getRowNestedLabel,
    type DimensionColumnProps,
    type MeasureColumnProps,
  } from "./pivot-column-definition";
  import {
    calculateMeasureWidth,
    calculateRowDimensionWidth,
    clampColumnWidth,
    fitColumnWidthsToContainer,
    getNestedRowDimensionWidthKey,
    layoutColumnWidths,
    COLUMN_WIDTH_CONSTANTS as WIDTHS,
  } from "./pivot-column-width-utils";
  import PivotExpandableCell from "./PivotExpandableCell.svelte";
  import type { PivotRowSelectionState } from "./pivot-row-selection";
  import {
    computeAncestorRowIds,
    computeCellSelectedColDimGroupIndices,
    computeCellSelectedColIndices,
    computeSelectedColIndices,
    isHeaderInHoveredRange,
    isHoveredHeader,
    isInCellSelectedColRange,
    isInSelectedColRange,
    type HoveredColRange,
  } from "./pivot-selection-indices";
  import {
    type CellFormatter,
    getFormattedMeasureForCell,
  } from "./pivot-conditional-formatting";
  import { getRowMeasure } from "./pivot-row-levels";
  import { isShowMoreRow } from "./pivot-utils";
  import PivotHeaderLabel from "./PivotHeaderLabel.svelte";
  import {
    type PivotColumnAlign,
    type PivotColumnStyles,
    type PivotDataRow,
    type PivotTotalsRowPosition,
  } from "./types";

  // State props
  export let hasColumnDimension: boolean;
  export let widthScopeKey: string;
  export let timeDimension: string;
  export let assembled: boolean;
  export let rowDimensions: DimensionColumnProps;
  export let dataRows: PivotDataRow[];
  // The columns laid out as measure columns: the measures, or the value slots
  // every measure row shares when measures are on rows.
  export let measures: MeasureColumnProps;
  // Every measure's props, which format the tooltips of the value slots with
  // the measure of the row.
  export let measureProps: MeasureColumnProps = measures;
  export let measuresOnRows = false;
  export let cellFormatters: Map<string, CellFormatter> = new Map();
  // The grand-totals row is not part of `rows`; it is a standalone tanstack row
  // pinned to the top of the body or rendered in a sticky <tfoot>.
  export let totalsRow: Row<PivotDataRow> | undefined;
  export let totalsRowPosition: PivotTotalsRowPosition = "top";
  export let canShowDataViewer = false;
  export let enableClickToFilter = false;
  export let rowSelectionState: PivotRowSelectionState | undefined = undefined;
  export let clickSelection: PivotClickSelectionState | undefined = undefined;
  export let activeCell: { rowId: string; columnId: string } | null | undefined;
  // Precision chip for a measure column header; undefined when the measure has no exact variant.
  export let precisionFor:
    | ((measureName: string) => PrecisionChipProps | undefined)
    | undefined = undefined;
  export let fillWidth = false;
  export let containerWidth = 0;
  export let headerHeight = 30;
  // Multiplier of the table's font size; the column width estimates grow with it.
  export let textScale = 1;
  // Per-column presentation overrides keyed by measure name, or by the first
  // row dimension name for the merged row-header column.
  export let columnStyles: PivotColumnStyles = {};
  export let fitToWidth = false;
  export let wrapText = false;
  export let wrapHeaders = false;
  export let onColumnResizeEnd:
    | ((columnId: string, width: number | null) => void)
    | undefined = undefined;

  // Table props
  export let headerGroups: HeaderGroup<PivotDataRow>[];
  export let rows: Row<PivotDataRow>[];
  export let virtualRows: { index: number }[];
  export let after: number;
  export let before: number;
  export let containerRefElement: HTMLDivElement;
  export let scrollLeft: number;
  export let totalRowSize: number;
  export let onMouseMove: (e: MouseEvent) => void;
  export let onCellClick: (e: MouseEvent) => void;
  export let onTableLeave: () => void;
  export let onCellCopy: (e: MouseEvent) => void;
  export let onColumnHeaderClick:
    | ((dimensionPath: Record<string, string>) => void)
    | undefined = undefined;

  const measureLengths = writable(new Map<string, number>());
  const rowDimensionLengths = writable(new Map<string, number>());
  // First estimates, used as the double-click reset widths.
  let rowHeaderEstimate = WIDTHS.ROW_DIMENSION_MIN_WIDTH;
  const measureEstimates = new Map<string, number>();

  // Hover state for column dimension headers
  let hoveredColRange: HoveredColRange | null = null;

  $: hasCrossSelection = clickSelection?.hasCrossSelection ?? false;
  $: selectedColIndices = computeSelectedColIndices(
    clickSelection,
    headerGroups,
  );
  $: cellSelectedColIndices = computeCellSelectedColIndices(
    clickSelection,
    headerGroups,
  );
  $: cellSelectedColDimGroupIndices = computeCellSelectedColDimGroupIndices(
    clickSelection,
    headerGroups,
    rowDimensionNames,
  );
  $: ancestorRowIdsOfSelectedHeaders = computeAncestorRowIds(
    clickSelection,
    rows,
    rowDimensionNames,
  );

  let resizingMeasure = false;
  let initialMeasureIndexOnResize = 0;
  let initLengthOnResize = 0;
  let initScrollOnResize = 0;
  let percentOfChangeDuringResize = 0;

  $: hasRowDimension = rowDimensions.length > 0;
  $: hasExpandableRows = rowDimensions.length > 1;
  $: hasMeasures = measures.length > 0;

  $: totalsRowAtBottom = totalsRowPosition === "bottom";
  $: rowDimensionNames = rowDimensions.map((d) => d.name);
  // The merged row-header column is keyed (for widths and styles) by the
  // first row dimension.
  $: firstRowDimensionName = rowDimensions[0]?.name;
  $: rowDimensionLabel = getRowNestedLabel(rowDimensions);
  $: rowDimensionName = rowDimensionLabel ? rowDimensionLabel : null;
  $: rowDimensionWidthKey = getNestedRowDimensionWidthKey(
    widthScopeKey,
    rowDimensions,
  );

  // Seed the row-header width: the configured width when there is one, else
  // an estimate from the data.
  $: if (
    hasRowDimension &&
    rowDimensionName &&
    firstRowDimensionName &&
    rowDimensionWidthKey &&
    !$rowDimensionLengths.has(rowDimensionWidthKey)
  ) {
    const estimatedWidth = calculateRowDimensionWidth(
      firstRowDimensionName,
      rowDimensionName,
      timeDimension,
      dataRows,
      textScale,
    );
    rowHeaderEstimate = estimatedWidth;
    const configured = columnStyles[firstRowDimensionName]?.width;
    const initialWidth =
      configured === undefined
        ? estimatedWidth
        : clampColumnWidth("dimension", configured);

    rowDimensionLengths.update((rowDimensionLengths) => {
      return rowDimensionLengths.set(rowDimensionWidthKey, initialWidth);
    });
  }

  $: baseRowDimensionWidth =
    (rowDimensionWidthKey && $rowDimensionLengths.get(rowDimensionWidthKey)) ||
    0;

  $: {
    // Get the longest column dimension header to ensure proper width calculation
    const maxColumnDimensionHeader = getMaxColumnDimensionHeader(
      hasColumnDimension,
      headerGroups,
      collapsedLeaf,
    );

    measures.forEach(({ name, label, formatter }) => {
      if (!$measureLengths.has(name)) {
        const estimatedWidth = calculateMeasureWidth(
          name,
          label,
          formatter,
          totalsRow?.original,
          dataRows,
          hasColumnDimension ? maxColumnDimensionHeader : undefined,
          textScale,
        );
        measureEstimates.set(name, estimatedWidth);
        const configured = columnStyles[name]?.width;
        const initialWidth =
          configured === undefined
            ? estimatedWidth
            : clampColumnWidth("measure", configured);

        measureLengths.update((measureLengths) => {
          return measureLengths.set(name, initialWidth);
        });
      }
    });
  }

  // Re-apply configured widths when they change (e.g. the YAML is edited while
  // the table is open) without touching columns the user resized. Compares
  // against the last applied values so unrelated spec emissions are no-ops,
  // and does not read the width stores so it never re-runs per drag frame.
  let appliedConfiguredWidths: Record<string, number> = {};
  $: applyConfiguredWidths(
    columnStyles,
    firstRowDimensionName,
    rowDimensionWidthKey,
  );
  function applyConfiguredWidths(
    styles: PivotColumnStyles,
    rowHeaderId: string | undefined,
    rowHeaderKey: string | undefined,
  ) {
    const next: Record<string, number> = {};
    for (const [id, style] of Object.entries(styles)) {
      if (typeof style?.width === "number") next[id] = style.width;
    }
    const changed = Object.keys(next).filter(
      (id) => appliedConfiguredWidths[id] !== next[id],
    );
    const removed = Object.keys(appliedConfiguredWidths).filter(
      (id) => !(id in next),
    );
    appliedConfiguredWidths = next;
    if (!changed.length && !removed.length) return;

    const isRowHeader = (id: string) => id === rowHeaderId;
    if (rowHeaderId && rowHeaderKey) {
      if (changed.some(isRowHeader)) {
        rowDimensionLengths.update((lengths) =>
          lengths.set(
            rowHeaderKey,
            clampColumnWidth("dimension", next[rowHeaderId]),
          ),
        );
      } else if (removed.some(isRowHeader)) {
        // Dropping the entry makes the seeding above estimate the width again.
        rowDimensionLengths.update((lengths) => {
          lengths.delete(rowHeaderKey);
          return lengths;
        });
      }
    }

    const changedMeasures = changed.filter((id) => !isRowHeader(id));
    const removedMeasures = removed.filter((id) => !isRowHeader(id));
    if (changedMeasures.length || removedMeasures.length) {
      measureLengths.update((lengths) => {
        for (const id of changedMeasures) {
          lengths.set(id, clampColumnWidth("measure", next[id]));
        }
        for (const id of removedMeasures) lengths.delete(id);
        return lengths;
      });
    }
  }

  // Configured columns and columns the user resized in this session keep
  // their width: stretch and fit only move the other columns.
  let draggedIds = new Set<string>();
  $: pinnedIds = new Set<string>([
    ...Object.keys(columnStyles).filter(
      (id) => typeof columnStyles[id]?.width === "number",
    ),
    ...draggedIds,
  ]);

  // The estimates, and any width dragged since, were made for the previous
  // text scale. Dropping them makes the seeding above estimate again.
  let estimateScale = textScale;
  $: if (estimateScale !== textScale) {
    estimateScale = textScale;
    measureEstimates.clear();
    draggedIds = new Set();
    measureLengths.set(new Map());
    rowDimensionLengths.set(new Map());
  }

  $: rowHeaderWrap =
    hasRowDimension &&
    !!firstRowDimensionName &&
    (columnStyles[firstRowDimensionName]?.wrap ?? wrapText);

  // Alignment overrides keyed by measure name, applied to the measure's leaf
  // columns (and its comparison sub-columns) in every column group.
  $: measureAlign = new Map<string, PivotColumnAlign>(
    Object.entries(columnStyles).flatMap(([id, style]) =>
      style?.align ? [[id, style.align] as [string, PivotColumnAlign]] : [],
    ),
  );

  function markDragged(columnId: string) {
    if (draggedIds.has(columnId)) return;
    draggedIds = new Set(draggedIds).add(columnId);
  }

  function unmarkDragged(columnId: string) {
    if (!draggedIds.has(columnId)) return;
    const next = new Set(draggedIds);
    next.delete(columnId);
    draggedIds = next;
  }

  $: if (resizingMeasure && containerRefElement && measureLengths) {
    containerRefElement.scrollTo({
      left:
        initScrollOnResize +
        percentOfChangeDuringResize * (totalLength - initLengthOnResize),
    });
  }

  $: measureCount = measures.length;

  // Resolve conditional-formatting styling for a measure cell. Returns null for
  // cells that should not be formatted (no config, the row-totals column, the
  // grand-totals row, non-numeric values, or no matching threshold rule).
  function getCellFormatting(
    cell: Cell<PivotDataRow, unknown>,
    isTotalsRow: boolean,
  ): { background: string; color: string } | null {
    if (isTotalsRow) return null;
    const measureName = getFormattedMeasureForCell(
      cell.column.columnDef.meta,
      cell.row.original,
    );
    if (!measureName) return null;
    const formatter = cellFormatters.get(measureName);
    if (!formatter) return null;
    const value = cell.getValue();
    if (typeof value !== "number" || !Number.isFinite(value)) return null;
    return formatter(value);
  }

  // The tooltip of a value slot formats with the measure of the row; every
  // other column carries its own tooltip formatter.
  $: tooltipFormattersByMeasure = new Map(
    measureProps.map((measure) => [measure.name, measure.tooltipFormatter]),
  );
  function tooltipValueFor(cell: Cell<PivotDataRow, unknown>) {
    const meta = cell.column.columnDef.meta;
    const value = cell.getValue();
    if (meta?.rowMeasureSuffix !== undefined) {
      const measure = getRowMeasure(cell.row.original);
      const formatter =
        measure === undefined
          ? undefined
          : tooltipFormattersByMeasure.get(
              `${measure}${meta.rowMeasureSuffix}`,
            );
      return formatter ? formatter(value) : value;
    }
    return meta?.tooltipFormatter ? meta.tooltipFormatter(value) : value;
  }

  $: subHeaders = [
    {
      subHeaders: measures.map((m) => ({
        column: { columnDef: { name: m.name } },
      })),
    },
  ];

  // With measures on rows and a single value slot, the slot is folded into the
  // innermost column-dimension header (see pivot-column-definition.ts), so the
  // leaf headers are the column groups themselves.
  $: collapsedLeaf =
    measuresOnRows && hasColumnDimension && measures.length === 1;

  let measureGroups: {
    subHeaders: { column: { columnDef: { name: string } } }[];
  }[];
  // @ts-expect-error - I have manually added the name property in pivot-column-definition.ts
  $: measureGroups = collapsedLeaf
    ? (headerGroups[headerGroups.length - 1]?.headers ?? [])
        .slice(hasRowDimension ? 1 : 0)
        .map((header) => ({ subHeaders: [header] }))
    : (headerGroups[headerGroups.length - 2]?.headers?.slice(
        hasRowDimension ? 1 : 0,
      ) ?? subHeaders);

  $: measureGroupsLength = measureGroups.length;
  $: visibleMeasureColumns = measureGroups.flatMap(({ subHeaders }) =>
    subHeaders.map(
      ({
        column: {
          columnDef: { name },
        },
      }) => ({ name }),
    ),
  );
  $: displayColumnWidths = layoutColumnWidths(
    [
      ...(hasRowDimension
        ? [
            {
              width: baseRowDimensionWidth,
              role: "dimension" as const,
              pinned:
                firstRowDimensionName !== undefined &&
                pinnedIds.has(firstRowDimensionName),
            },
          ]
        : []),
      ...visibleMeasureColumns.map(({ name }) => ({
        width: $measureLengths.get(name) ?? WIDTHS.INIT_MEASURE_WIDTH,
        role: "measure" as const,
        pinned: pinnedIds.has(name),
      })),
    ],
    containerWidth,
    { fill: fillWidth, fit: fitToWidth },
  );
  $: displayRowDimensionWidth = hasRowDimension
    ? (displayColumnWidths[0] ?? baseRowDimensionWidth)
    : 0;
  $: displayMeasureWidths = new Map(
    visibleMeasureColumns.map(({ name }, i) => {
      const offset = hasRowDimension ? 1 : 0;
      return [
        name,
        displayColumnWidths[i + offset] ??
          $measureLengths.get(name) ??
          WIDTHS.INIT_MEASURE_WIDTH,
      ];
    }),
  );
  $: totalMeasureWidth = measures.reduce(
    (acc, { name }) =>
      acc +
      (displayMeasureWidths.get(name) ??
        $measureLengths.get(name) ??
        WIDTHS.INIT_MEASURE_WIDTH),
    0,
  );
  $: totalLength = measureGroupsLength * totalMeasureWidth;

  /**
   * One-shot resize of every column so the table fits the given width.
   * Columns are ordered as rendered: the row dimension column (if any) followed
   * by every visible measure column across all column-dimension groups. The
   * fitted widths are written back into the width stores so subsequent manual
   * resizes start from them and nothing re-fits. Each measure shares one width
   * across groups, so every group yields the same fitted value per measure.
   */
  export function fitColumnsToWidth(availableWidth: number) {
    const fitted = fitColumnWidthsToContainer(
      [
        ...(hasRowDimension
          ? [
              {
                width: baseRowDimensionWidth,
                min: WIDTHS.MIN_COL_WIDTH,
                max: WIDTHS.MAX_COL_WIDTH,
              },
            ]
          : []),
        ...visibleMeasureColumns.map(({ name }) => ({
          width: $measureLengths.get(name) ?? WIDTHS.INIT_MEASURE_WIDTH,
          min: WIDTHS.MIN_MEASURE_WIDTH,
          max: WIDTHS.MAX_MEASURE_WIDTH,
        })),
      ],
      availableWidth,
    );

    const offset = hasRowDimension ? 1 : 0;
    if (hasRowDimension && rowDimensionWidthKey) {
      rowDimensionLengths.update((lengths) =>
        lengths.set(rowDimensionWidthKey, fitted[0]),
      );
    }
    measureLengths.update((lengths) => {
      visibleMeasureColumns.forEach(({ name }, i) =>
        lengths.set(name, fitted[i + offset]),
      );
      return lengths;
    });
  }

  function isMeasureColumn(header, colNumber: number) {
    // Measure columns are the last columns in the header group
    if (header.depth !== headerGroups.length) return;
    // If there is a row dimension, the first column is not a measure column
    if (!rowDimensionName) {
      return true;
    } else return colNumber > 0;
  }

  function onResizeStart(e: MouseEvent) {
    initLengthOnResize = totalLength;
    initScrollOnResize = scrollLeft;

    const offset =
      e.clientX -
      containerRefElement.getBoundingClientRect().left -
      displayRowDimensionWidth -
      measures.reduce((rollingSum, { name }, i) => {
        return i <= initialMeasureIndexOnResize
          ? rollingSum +
              (displayMeasureWidths.get(name) ?? $measureLengths.get(name) ?? 0)
          : rollingSum;
      }, 0) +
      4;

    percentOfChangeDuringResize = (scrollLeft + offset) / totalLength;
  }

  function isCellActive(rowId: string, columnId: string) {
    return rowId === activeCell?.rowId && columnId === activeCell?.columnId;
  }

  function shouldShowHeaderRightBorder(header: any, index: number): boolean {
    const isMeasure = isMeasureColumn(header, index);
    if (!isMeasure) return true;

    let offset = 0;
    if (!hasRowDimension) offset = 1;
    return (index + offset) % measureCount === 0 && index > 0;
  }

  function getMaxColumnDimensionHeader(
    hasColumnDimension: boolean,
    headerGroups: HeaderGroup<PivotDataRow>[],
    collapsedLeaf: boolean,
  ): string {
    if (!hasColumnDimension || headerGroups.length === 0) return "";

    // Get the header group which contains column dimension values: the last
    // one when the leaf is folded into it, else the second-to-last one
    const colDimensionHeaderGroup = collapsedLeaf
      ? headerGroups[headerGroups.length - 1]
      : headerGroups.length >= 2
        ? headerGroups[headerGroups.length - 2]
        : undefined;
    if (!colDimensionHeaderGroup?.headers) return "";

    return colDimensionHeaderGroup.headers.reduce((longest, header) => {
      const headerText = String(header.column?.columnDef?.header ?? "");
      return headerText.length > longest.length ? headerText : longest;
    }, "");
  }

  function shouldShowRightBorder(index: number): boolean {
    let offset = 0;
    if (!hasRowDimension) offset = 1;
    return (index + offset) % measureCount === 0;
  }

  $: totalHeaderHeight = headerGroups.length * headerHeight;
</script>

<div
  class="w-full absolute top-0 z-50 flex pointer-events-none"
  style:width="{totalLength + displayRowDimensionWidth}px"
  style:height="{totalRowSize + totalHeaderHeight + headerGroups.length}px"
>
  <div
    style:width="{displayRowDimensionWidth}px"
    class="sticky left-0 flex-none flex"
  >
    <Resizer
      side="right"
      direction="EW"
      min={WIDTHS.MIN_COL_WIDTH}
      max={WIDTHS.MAX_COL_WIDTH}
      basis={(firstRowDimensionName &&
        columnStyles[firstRowDimensionName]?.width) ||
        rowHeaderEstimate}
      dimension={baseRowDimensionWidth}
      onUpdate={(d: number) => {
        if (!rowDimensionWidthKey) return;
        // Pinned once the pointer has actually moved, not on mousedown.
        if (firstRowDimensionName) markDragged(firstRowDimensionName);

        rowDimensionLengths.update((rowDimensionLengths) => {
          return rowDimensionLengths.set(rowDimensionWidthKey, d);
        });
      }}
      onMouseDown={(e: MouseEvent) => {
        resizingMeasure = false;
        onResizeStart(e);
      }}
      onMouseUp={(d: number, moved: boolean) => {
        resizingMeasure = false;
        // A click without movement must neither persist nor pin the column.
        if (moved && firstRowDimensionName) {
          onColumnResizeEnd?.(firstRowDimensionName, d);
        }
      }}
      onReset={() => {
        if (!firstRowDimensionName) return;
        unmarkDragged(firstRowDimensionName);
        onColumnResizeEnd?.(firstRowDimensionName, null);
      }}
    >
      <div class="resize-bar"></div>
    </Resizer>
  </div>

  {#each measureGroups as { subHeaders }, groupIndex (groupIndex)}
    <div class="h-full z-50 flex" style:width="{totalMeasureWidth}px">
      {#each subHeaders as { column: { columnDef: { name } } }, i (name)}
        {@const baseLength =
          $measureLengths.get(name) ?? WIDTHS.INIT_MEASURE_WIDTH}
        {@const length = displayMeasureWidths.get(name) ?? baseLength}
        {@const last =
          i === subHeaders.length - 1 &&
          groupIndex === measureGroups.length - 1}
        <div style:width="{length}px" class="h-full relative">
          <Resizer
            side="right"
            direction="EW"
            min={WIDTHS.MIN_MEASURE_WIDTH}
            max={WIDTHS.MAX_MEASURE_WIDTH}
            basis={columnStyles[name]?.width ??
              measureEstimates.get(name) ??
              WIDTHS.INIT_MEASURE_WIDTH}
            dimension={baseLength}
            justify={last ? "end" : "center"}
            hang={!last}
            onUpdate={(d: number) => {
              // Pinned once the pointer has actually moved, not on mousedown.
              markDragged(name);
              measureLengths.update((measureLengths) => {
                return measureLengths.set(name, d);
              });
            }}
            onMouseDown={(e: MouseEvent) => {
              resizingMeasure = true;
              onResizeStart(e);
            }}
            onMouseUp={(d: number, moved: boolean) => {
              resizingMeasure = false;
              // A click without movement must neither persist nor pin the column.
              if (moved) onColumnResizeEnd?.(name, d);
            }}
            onReset={() => {
              unmarkDragged(name);
              onColumnResizeEnd?.(name, null);
            }}
          >
            <div class="resize-bar"></div>
          </Resizer>
        </div>
      {/each}
    </div>
  {/each}
</div>

<table
  class:with-row-dimension={hasRowDimension}
  class:with-col-dimension={hasColumnDimension}
  class:with-expandable-rows={hasExpandableRows}
  class:with-measures={hasMeasures}
  role="presentation"
  style:width="{totalLength + displayRowDimensionWidth}px"
  onclick={modified({ shift: onCellCopy, click: onCellClick })}
  onmousemove={onMouseMove}
  onmouseleave={() => {
    hoveredColRange = null;
    onTableLeave();
  }}
>
  <colgroup>
    {#if rowDimensionName && displayRowDimensionWidth}
      <col
        style:width="{displayRowDimensionWidth}px"
        style:max-width="{displayRowDimensionWidth}px"
      />
    {/if}

    {#each measureGroups as { subHeaders }, i (i)}
      {#each subHeaders as { column: { columnDef: { name } } } (name)}
        {@const length =
          displayMeasureWidths.get(name) ??
          $measureLengths.get(name) ??
          WIDTHS.INIT_MEASURE_WIDTH}
        <col style:width="{length}px" style:max-width="{length}px" />
      {/each}
    {/each}
  </colgroup>

  <thead>
    {#each headerGroups as headerGroup (headerGroup.id)}
      <tr>
        {#each headerGroup.headers as header, i (header.id)}
          {@const sortDirection = header.column.getIsSorted()}
          {@const dimMeta = header.column.columnDef.meta}
          {@const icon = dimMeta?.icon}
          {@const isColDimHeader =
            !header.isPlaceholder && !!dimMeta?.dimensionPath}
          {@const headerAlign = measureAlign.get(dimMeta?.measureName ?? "")}
          {@const colStart = headerGroup.headers
            .slice(0, i)
            .reduce((sum, h) => sum + h.colSpan, 0)}
          {@const inHoverRange = isHeaderInHoveredRange(
            colStart,
            header.colSpan,
            hoveredColRange,
          )}
          {@const isSelfSelected =
            isColDimHeader &&
            !!dimMeta.dimensionPath &&
            (clickSelection?.isColumnHeaderSelected(dimMeta.dimensionPath) ??
              false)}
          {@const hs = nestedHeaderState({
            isTheHoveredHeader:
              inHoverRange &&
              isHoveredHeader(colStart, header.colSpan, hoveredColRange),
            inHoverRange,
            isSelfSelected,
            inSelectedRange: isInSelectedColRange(
              colStart,
              header.colSpan,
              isSelfSelected,
              selectedColIndices,
            ),
            inCellSelectedCol: isInCellSelectedColRange(
              colStart,
              header.colSpan,
              cellSelectedColIndices,
            ),
            isAncestorOfSelected:
              isColDimHeader &&
              !isSelfSelected &&
              !!dimMeta.dimensionPath &&
              (clickSelection?.isAncestorOfSelectedColumnHeader(
                dimMeta.dimensionPath,
              ) ??
                false),
          })}

          <th
            colSpan={header.colSpan}
            class:col-dim-hover-self={hs.colDimHoverSelf}
            class:col-dim-hover-child={hs.colDimHoverChild}
            class:selected-col-header={hs.selectedColHeader}
            class:in-selected-col-range={hs.inSelectedColRange}
            class:cell-selected-col-header={hs.cellSelectedColHeader}
            class:ancestor-selected-col-header={hs.ancestorSelectedColHeader}
            onmouseenter={() => {
              if (isColDimHeader) {
                hoveredColRange = {
                  start: colStart,
                  size: header.colSpan,
                };
              }
            }}
            onmouseleave={() => {
              hoveredColRange = null;
            }}
          >
            <button
              class="header-cell"
              class:cursor-pointer={header.column.getCanSort() ||
                (isColDimHeader && !!onColumnHeaderClick)}
              class:select-none={header.column.getCanSort()}
              class:flex-row-reverse={isMeasureColumn(header, i) &&
                headerAlign !== "left" &&
                headerAlign !== "center"}
              class:justify-center={headerAlign === "center"}
              class:border-r={shouldShowHeaderRightBorder(header, i)}
              onclick={(e) => {
                if (isColDimHeader && onColumnHeaderClick) {
                  onColumnHeaderClick(dimMeta.dimensionPath ?? {});
                } else {
                  header.column.getToggleSortingHandler()?.(e);
                }
              }}
            >
              {#if !header.isPlaceholder}
                {#if icon}
                  <svelte:component this={icon} />
                {:else if !dimMeta?.dimensionPath && header.column.columnDef.header}
                  <PivotHeaderLabel
                    label={String(header.column.columnDef.header)}
                    description={dimMeta?.description}
                    wrap={wrapHeaders}
                    precision={precisionForColumn(header.column, precisionFor)}
                  />
                {:else}
                  <p
                    class:truncate={!wrapHeaders}
                    class:wrap-text={wrapHeaders}
                  >
                    {header.column.columnDef.header}
                  </p>
                {/if}
                {#if sortDirection}
                  <span
                    class="transition-transform -mr-1"
                    class:-rotate-180={sortDirection === "asc"}
                  >
                    <ArrowDown />
                  </span>
                {/if}
              {/if}
            </button>
          </th>
        {/each}
      </tr>
    {/each}
  </thead>
  <tbody>
    <tr style:height="{before}px"></tr>
    {#if totalsRow && !totalsRowAtBottom}
      {@render pivotRow(totalsRow, true)}
    {/if}
    {#each virtualRows as virtualRow (virtualRow.index)}
      {@render pivotRow(rows[virtualRow.index], false)}
    {/each}
    <tr style:height="{after}px"></tr>
  </tbody>
  {#if totalsRow && totalsRowAtBottom}
    <tfoot>
      {@render pivotRow(totalsRow, true)}
    </tfoot>
  {/if}
</table>

{#snippet pivotRow(row: Row<PivotDataRow>, isTotalsRow: boolean)}
  {@const cells = row.getVisibleCells()}
  {@const rowData = row.original}
  {@const dk =
    row.depth > 0
      ? nestedDimKeyFromRow(row, rowDimensionNames)
      : dimKeyFromRow(rowData, rowDimensionNames)}
  {@const filterSelected =
    rowSelectionState?.isRowSelected(
      rowData,
      row.depth,
      row.getParentRows().map((r) => r.original),
    ) ?? false}
  {@const isRowHeaderSelected =
    clickSelection?.isRowHeaderSelected(dk) ?? false}
  {@const hasClickedCell = clickSelection?.hasSelectedCellInRow(dk) ?? false}
  {@const isSelected =
    row.depth > 0 && clickSelection?.hasAnySelection
      ? filterSelected && (isRowHeaderSelected || hasClickedCell)
      : filterSelected}
  {@const isAncestorOfSelectedHeader = ancestorRowIdsOfSelectedHeaders.has(
    row.id,
  )}
  {@const isShowMore = isShowMoreRow(row)}
  {@const rs = nestedRowState({
    isSelected,
    hasSelection: rowSelectionState?.hasActiveSelection ?? false,
    isRowHeaderSelected,
    hasClickedCell,
    hasCrossSelection,
    isAncestorOfSelectedHeader,
    isShowMore,
  })}
  <tr
    class:totals-row={isTotalsRow}
    class:show-more-row={rs.showMoreRow}
    class:selected-row={rs.selectedRow}
    class:dimmed-row={rs.dimmedRow}
    class:ancestor-of-selected-row={rs.ancestorOfSelectedRow}
  >
    {#each cells as cell, i (cell.id)}
      {@const result =
        typeof cell.column.columnDef.cell === "function"
          ? cell.column.columnDef.cell(cell.getContext())
          : cell.column.columnDef.cell}
      {@const cs = nestedCellState({
        isActive: isCellActive(cell.row.id, cell.column.id),
        isClicked: clickSelection?.isCellSelected(dk, cell.column.id) ?? false,
        cellIndex: i,
        hasClickedCell,
        inHoveredCol: isHeaderInHoveredRange(i, 1, hoveredColRange),
        inSelectedCol: selectedColIndices.has(i),
        inCellSelectedColDimGroup: cellSelectedColDimGroupIndices.has(i),
        isRowHeaderSelected,
        hasCrossSelection,
        isAncestorOfSelectedHeader,
        isTotalsRow,
        isShowMore,
        canShowDataViewer,
        enableClickToFilter,
      })}
      {@const tooltipValue = tooltipValueFor(cell)}
      {@const cellFmt = getCellFormatting(cell, isTotalsRow)}
      {@const isRowHeaderCell = hasRowDimension && i === 0}
      {@const wrapCell = isRowHeaderCell && rowHeaderWrap}
      {@const cellAlign = isRowHeaderCell
        ? undefined
        : measureAlign.get(cell.column.columnDef.meta?.measureName ?? "")}
      <td
        class="ui-copy-number cell group/cell"
        class:truncate={!wrapCell}
        class:wrap-cell={wrapCell}
        class:has-conditional-format={cellFmt !== null}
        style:--cf-bg={cellFmt?.background ?? null}
        style:--cf-color={cellFmt?.color ?? null}
        style:text-align={cellAlign ?? null}
        class:active-cell={cs.activeCell}
        class:selected-cell={cs.selectedCell}
        class:col-dim-hover-body={cs.colDimHoverBody}
        class:selected-col-body={cs.selectedColBody}
        class:cell-selected-col-dim-group-body={cs.cellSelectedColDimGroupBody}
        class:out-of-group-row-cell={cs.outOfGroupRowCell}
        class:cell-selected-row-header={cs.cellSelectedRowHeader}
        class:cross-intersection={cs.crossIntersection}
        class:cross-row-arm={cs.crossRowArm}
        class:cross-col-arm={cs.crossColArm}
        class:partial-aggregate-cell={cs.partialAggregateCell}
        class:cross-selected-row-header={cs.crossSelectedRowHeader}
        class:interactive-cell={cs.interactiveCell}
        class:border-r={shouldShowRightBorder(i)}
        data-value={tooltipValue}
        data-rowid={cell.row.id}
        data-columnid={cell.column.id}
        data-rowheader={i === 0 || undefined}
        class:totals-column={i > 0 && i <= measureCount}
        onmouseover={() =>
          cellInspectorStore.updateValue(cell.getValue(), tooltipValue)}
        onfocus={() =>
          cellInspectorStore.updateValue(cell.getValue(), tooltipValue)}
      >
        {#if result?.component && result?.props}
          <svelte:component
            this={result.component}
            {...result.props}
            {assembled}
            {...wrapCell && result.component === PivotExpandableCell
              ? { wrap: true }
              : {}}
          />
        {:else if typeof result === "string" || typeof result === "number"}
          {result}
        {:else}
          <svelte:component
            this={flexRender(cell.column.columnDef.cell, cell.getContext())}
          />
        {/if}
      </td>
    {/each}
  </tr>
{/snippet}

<style lang="postcss">
  * {
    @apply border-gray-200;
  }

  .resize-bar {
    @apply bg-primary-500 w-1 h-full;
  }

  table {
    @apply p-0 m-0 border-spacing-0 border-separate w-fit;
    @apply font-normal cursor-default;
    @apply bg-surface-background table-fixed;
  }

  /* Pin header */
  thead {
    @apply sticky top-0;
    @apply z-30 bg-surface-background;
  }

  .with-row-dimension thead tr th:first-of-type .header-cell {
    @apply flex-row-reverse;
  }

  .with-row-dimension thead tr:last-of-type th:first-of-type .header-cell {
    @apply flex-row;
  }

  tbody .cell,
  tfoot .cell {
    height: var(--row-height);
  }

  th {
    @apply p-0 m-0;
    @apply relative;
  }

  thead tr:last-of-type th {
    @apply border-b;
  }

  th:last-of-type,
  td:last-of-type {
    @apply border-r-0;
  }

  /* Tailwind's `text-xs`, multiplied by the table's text scale (see PivotTable). */
  th,
  td {
    @apply whitespace-nowrap;
    font-size: calc(0.75rem * var(--text-scale, 1));
    line-height: calc(1rem * var(--text-scale, 1));
  }

  td {
    @apply text-right;
    @apply p-0 m-0;
  }

  .header-cell {
    @apply px-2 size-full;
    @apply flex items-center gap-x-1 w-full truncate;
    @apply text-fg-primary font-medium;
    height: var(--header-height);
  }

  .cell {
    @apply size-full p-1 px-2 text-fg-primary;
  }

  /* Wrapped row-header cells: the row keeps its fixed height and the text is
     clamped to --wrap-lines lines */
  td.wrap-cell {
    @apply whitespace-normal;
  }

  .wrap-text {
    @apply whitespace-normal overflow-hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: var(--wrap-lines, 2);
    overflow-wrap: anywhere;
    line-height: calc(1rem * var(--text-scale, 1));
  }

  /* Conditional formatting (heatmap / data bar). Placed before the
     selection/hover rules below and kept at equal specificity (0,2,0) so
     those win by source order, keeping selected and hovered cells legible. */
  .cell.has-conditional-format {
    background: var(--cf-bg);
    color: var(--cf-color);
  }

  /* When a hover/selection state replaces the conditional background with a
     light surface color, the formatter's text color (which may be white, chosen
     for a dark heatmap fill) becomes illegible. Revert to the default
     foreground so the value stays readable. */
  tbody tr:hover td.cell.has-conditional-format,
  td.cell.has-conditional-format.active-cell,
  td.cell.has-conditional-format.selected-cell,
  td.cell.has-conditional-format.selected-col-body,
  td.cell.has-conditional-format.cell-selected-col-dim-group-body,
  td.cell.has-conditional-format.col-dim-hover-body,
  td.cell.has-conditional-format.out-of-group-row-cell,
  td.cell.has-conditional-format.cross-intersection,
  td.cell.has-conditional-format.cross-row-arm,
  td.cell.has-conditional-format.cross-col-arm,
  td.cell.has-conditional-format.partial-aggregate-cell,
  .selected-row td.cell.has-conditional-format {
    @apply text-fg-primary;
  }

  /* The leftmost header cells have no bottom border unless they're the last row */
  .with-row-dimension thead > tr:not(:last-of-type) > th:first-of-type {
    @apply border-b-0;
  }

  .with-row-dimension tr > th:first-of-type {
    @apply sticky left-0 z-20;
    @apply bg-surface-base;
  }

  .with-row-dimension tr > td:first-of-type {
    @apply sticky left-0 z-10;
    @apply bg-surface-base;
  }

  .with-row-dimension tr:hover > td:first-of-type {
    @apply bg-surface-hover;
  }

  .with-row-dimension.with-col-dimension tr > th:first-of-type {
    @apply bg-surface-background;
  }

  /* The totals row: pinned under the header, or above the bottom edge when
     rendered in the tfoot */
  tbody > tr.totals-row,
  tfoot > tr.totals-row {
    @apply bg-surface-background sticky z-20;
    height: calc(var(--row-height) + 2px);
  }
  tbody > tr.totals-row {
    top: var(--total-header-height);
  }
  tfoot > tr.totals-row {
    @apply bottom-0;
  }
  tfoot > tr.totals-row > td {
    @apply border-t;
  }

  /* The totals row header - only apply when there are actual measures and totals */
  .with-row-dimension.with-measures tr.totals-row > td:first-of-type {
    @apply font-semibold bg-surface-background;
  }

  .with-expandable-rows tr.totals-row > td:first-of-type {
    @apply pl-5;
  }

  tbody tr:hover,
  tbody tr:hover .cell,
  tfoot tr:hover,
  tfoot tr:hover .cell {
    @apply bg-surface-hover;
  }

  tbody tr:hover .active-cell,
  tfoot tr:hover .active-cell {
    @apply bg-primary-100;
  }

  .interactive-cell {
    @apply cursor-pointer;
  }
  .interactive-cell.cell:hover {
    @apply bg-primary-100;
  }
  .active-cell.cell {
    @apply bg-primary-50;
  }

  td.selected-cell.cell {
    @apply bg-primary-50 relative z-[1];
    box-shadow: 0 0 0 1px theme(colors.primary.400);
  }
  /* The sticky row header (z-10) covers the outset left shadow; add inset left border */
  td.cell-selected-row-header + td.selected-cell.cell {
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 1px 0 0 0 theme(colors.primary.400);
  }
  /* The totals row is z-20 and covers the outset top shadow; add inset top border */
  tbody > tr.totals-row + tr > td.selected-cell.cell {
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 0 1px 0 0 theme(colors.primary.400);
  }
  /* Both: right after totals AND next to sticky row header */
  tbody
    > tr.totals-row
    + tr
    > td.cell-selected-row-header
    + td.selected-cell.cell {
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 1px 1px 0 0 theme(colors.primary.400);
  }
  td.selected-cell.cell:hover {
    @apply bg-primary-100;
  }

  .selected-row .cell {
    @apply bg-primary-50;
  }
  .selected-row:hover .cell {
    @apply bg-primary-100;
  }
  .with-row-dimension .selected-row > td:first-of-type {
    @apply bg-primary-100;
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 0 -1px 0 0 theme(colors.primary.400);
  }
  .with-row-dimension .selected-row:hover > td:first-of-type {
    @apply bg-primary-100;
  }

  /* Cross-selection: intersection cells (both selected row + selected col) */
  .cross-intersection.cell {
    @apply bg-primary-50;
  }
  .cross-intersection.cell:hover {
    @apply bg-primary-100;
  }
  tbody tr:hover .cross-intersection.cell {
    @apply bg-primary-100;
  }

  /* Cross-selection: arm cells (muted) */
  .cross-row-arm.cell,
  .cross-col-arm.cell {
    @apply bg-surface-muted;
  }
  tbody tr:hover .cross-row-arm.cell,
  tbody tr:hover .cross-col-arm.cell {
    @apply bg-surface-muted;
  }

  /* Cross-selection: row header cell for selected row (stays highlighted) */
  .with-row-dimension tr > td.cross-selected-row-header:first-of-type {
    @apply bg-primary-100;
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 0 -1px 0 0 theme(colors.primary.400);
  }
  .with-row-dimension tr:hover > td.cross-selected-row-header:first-of-type {
    @apply bg-primary-100;
  }

  .dimmed-row .cell {
    @apply text-fg-primary/50;
  }

  /* Show more row styling */
  .show-more-row,
  .show-more-row .cell {
    @apply bg-surface-background;
  }

  .show-more-row:hover,
  .show-more-row:hover .cell {
    @apply bg-gray-100;
  }

  /* Column dimension header hover: the hovered header itself */
  .col-dim-hover-self .header-cell {
    @apply bg-primary-100;
  }

  /* Column dimension header hover: child headers below the hovered one */
  .col-dim-hover-child .header-cell,
  .col-dim-hover-body.cell {
    @apply bg-primary-50;
  }

  .selected-col-header .header-cell {
    @apply bg-primary-100;
  }
  .selected-col-header {
    @apply relative z-[1];
    box-shadow:
      0 0 0 1px theme(colors.primary.400),
      inset 0 -1px 0 0 theme(colors.primary.400);
  }

  .in-selected-col-range .header-cell,
  .selected-col-body.cell,
  .cell-selected-col-dim-group-body.cell {
    @apply bg-primary-50;
  }

  /* Cells in the clicked row that fall outside the clicked cell's
     col-dim group (e.g. other measure groups in the same row) */
  .out-of-group-row-cell.cell {
    @apply bg-surface-muted;
  }
  tbody tr:hover .out-of-group-row-cell.cell {
    @apply bg-surface-muted;
  }

  /* Cross-highlights for cell click-to-filter selections */
  .cell-selected-col-header .header-cell {
    @apply bg-primary-50;
  }
  .cell-selected-col-header.col-dim-hover-self .header-cell {
    @apply bg-primary-100;
  }

  .cell-selected-row-header.cell {
    @apply bg-primary-50;
  }
  .with-row-dimension tr > td.cell-selected-row-header:first-of-type {
    @apply bg-primary-50;
  }
  .with-row-dimension tr:hover > td.cell-selected-row-header:first-of-type {
    @apply bg-primary-100;
  }

  /* Parent row header highlight when a child row header is selected */
  .with-row-dimension .ancestor-of-selected-row > td:first-of-type {
    @apply bg-primary-50;
  }
  .with-row-dimension .ancestor-of-selected-row:hover > td:first-of-type {
    @apply bg-primary-100;
  }

  /* Grey background for data cells on parent rows that partially contain filtered data */
  .partial-aggregate-cell.cell {
    @apply bg-surface-muted;
  }

  /* Parent column header highlight when a child column header is selected */
  .ancestor-selected-col-header .header-cell {
    @apply bg-primary-50;
  }
</style>
