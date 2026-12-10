<script lang="ts">
  import {
    COMPARISON_COLORS,
    SELECTED_NOT_COMPARED_COLOR,
  } from "@rilldata/web-common/features/dashboards/config";
  import Pivot from "@rilldata/web-common/features/dashboards/pivot/RegularTable.svelte";
  import type {
    PivotPos,
    PivotRenderCallback,
  } from "@rilldata/web-common/features/dashboards/pivot/types";
  import { SortType } from "@rilldata/web-common/features/dashboards/proto-state/derived-types";
  import {
    ExcludeIcon,
    ExternalLinkIcon,
    MeasureArrow,
    PieChart,
    PinHoverUnsetIcon,
    PinSetHoverIcon,
    PinSetIcon,
    PinUnsetIcon,
    SelectedCheckmark,
  } from "@rilldata/web-common/features/dashboards/time-dimension-details/TDDIcons";
  import { makeHref } from "@rilldata/web-common/features/dashboards/dashboard-utils";
  import { getClassForCell } from "@rilldata/web-common/features/dashboards/time-dimension-details/util";
  import { copyToClipboard } from "@rilldata/web-common/lib/actions/copy-to-clipboard";
  import { escapeHtml } from "@rilldata/web-common/lib/i18n";
  import { createMeasureValueFormatter } from "@rilldata/web-common/lib/number-formatting/format-measure-value";
  import type { MetricsViewSpecMeasure } from "@rilldata/web-common/runtime-client";
  import type { PrecisionChipProps } from "../exact-measures/exact-measures";
  import {
    PRECISION_CHIP_TOGGLE_ATTRIBUTE,
    precisionChipHTML,
  } from "../exact-measures/precision-chip-html";
  import { lastKnownPosition } from "./time-dimension-data-store";
  import type { TDDComparison, TableData, TablePosition } from "./types";

  export let dimensionLabel: string;
  export let measureLabel: string;
  // Precision chip rendered after the measure label; undefined when the measure has no exact variant.
  export let precision: PrecisionChipProps | undefined = undefined;
  export let excludeMode: boolean;
  export let sortDirection: boolean;
  export let sortType: SortType;
  export let measure: MetricsViewSpecMeasure;
  export let highlightedRow: number | undefined;
  export let highlightedColStart: number | undefined;
  export let highlightedColEnd: number | undefined;
  export let pinIndex: number;
  export let comparing: TDDComparison;
  export let tableData: TableData;
  export let onTogglePin: () => void = () => {};
  export let onToggleFilter: (label: string | null) => void = () => {};
  export let onToggleSort: (type: "dimension" | "value") => void = () => {};
  export let onHighlight: (
    x: number | undefined,
    y: number | undefined,
  ) => void;

  /** Formatter for the time axis in the table*/
  export let timeFormatter: (date: Date) => string;

  /***
   * In case there is no format defined, use the big num context
   * so that the values are within bounds of the column. This is
   * naive solution which should be removed later once we move to pivot
   * UI.
   */
  $: hasNoFormatting = !measure.formatD3 && measure.formatPreset === "";

  $: formatter = createMeasureValueFormatter<null | undefined>(
    measure,
    hasNoFormatting ? "big-number" : "table",
  );

  let pivot;

  let rowIdxHover: number | undefined;
  let colIdxHover: number | undefined;
  let hoveringPin = false;

  function getBodyData(pos: PivotPos) {
    return tableData?.body
      ?.slice(pos.x0, pos.x1)
      .map((row) => row.slice(pos.y0, pos.y1));
  }

  export function getRowHeaderData(pos: PivotPos) {
    return tableData?.rowHeaderData?.slice(pos.y0, pos.y1);
  }

  export function getColumnHeaderData(pos: PivotPos) {
    return tableData?.columnHeaderData?.slice(pos.x0, pos.x1);
  }

  const renderCell: PivotRenderCallback = (data) => {
    const classesToAdd = ["text-right"];
    const classesToRemove = [
      "border-b",
      "bg-surface-hover",
      "bg-gray-100",
      "bg-gray-200",
      "bg-primary-50",
      "bg-primary-100",
      "bg-primary-200",
      "bg-surface-hover/50",
      "bg-gray-100",
      "bg-gray-200",
    ];

    if (pinIndex > -1 && comparing === "dimension" && data.y === pinIndex + 1) {
      classesToAdd.push("border-b");
    }

    if (comparing === "time" && data.y === 2) {
      classesToAdd.push("border-b");
    }

    const palette = data.y === 0 ? "fixed" : "default";

    classesToAdd.push(
      getClassForCell(
        palette,
        rowIdxHover ?? highlightedRow,
        colIdxHover ?? highlightedColStart,
        colIdxHover ?? highlightedColEnd,
        data.y,
        data.x,
      ),
    );
    // Update DOM with consolidated class operations
    data.element.classList.toggle("font-semibold", Boolean(data.y == 0));
    data.element.classList.remove(...classesToRemove);
    data.element.classList.add(...classesToAdd);
  };

  // The header renderers return HTML strings that RegularTable assigns to `innerHTML`.
  // Escape every label and value interpolated into them;
  // only the icon markup is trusted.
  const renderColumnHeader: PivotRenderCallback = (data) => {
    data.element.classList.add("font-medium", "text-right");
    return escapeHtml(timeFormatter(data.value.value));
  };

  // Any time visible line list changes, redraw the table
  $: {
    highlightedColStart;
    highlightedColEnd;
    highlightedRow;
    tableData?.selectedValues;
    pivot?.draw();
  }

  const getPinIcon = () => {
    if (comparing === "dimension") {
      if (tableData?.selectedValues.length === 0) return "";
      else if (pinIndex === tableData?.selectedValues.length - 1)
        return hoveringPin ? PinHoverUnsetIcon : PinSetIcon;
      else return hoveringPin ? PinSetHoverIcon : PinUnsetIcon;
    } else {
      return "";
    }
  };

  const getMarker = (value, y) => {
    if (y === 0) {
      return { icon: "", muted: false };
    }
    const visibleIdx = tableData?.selectedValues.indexOf(value.value);

    if (comparing === "time") {
      let icon = "";
      if (y == 1) icon = SelectedCheckmark("var(--color-theme-500)");
      else if (y == 2) icon = SelectedCheckmark(SELECTED_NOT_COMPARED_COLOR);
      return { icon, muted: false };
    }

    if (visibleIdx > -1) {
      if (excludeMode) return { icon: ExcludeIcon, muted: true };
      // Only show colored markers for first 11 selected values
      else
        return {
          icon: SelectedCheckmark(
            visibleIdx < 11
              ? COMPARISON_COLORS[visibleIdx]
              : SELECTED_NOT_COMPARED_COLOR,
          ),
          muted: false,
        };
    }

    return {
      icon: ``,
      muted: !excludeMode && tableData?.selectedValues.length > 0,
    };
  };

  const renderRowHeader: PivotRenderCallback = ({ value, x, y, element }) => {
    const showBorder =
      (pinIndex > -1 && comparing === "dimension" && y === pinIndex + 1) ||
      (comparing === "time" && y === 2);
    if (showBorder) {
      element.classList.add("border-b");
    } else {
      element.classList.remove("border-b");
    }
    // `String` keeps a null dimension value displayed as "null".
    const total = escapeHtml(
      String(
        value.value !== undefined
          ? isNaN(Number(value.value)) || x == 0
            ? value.value
            : formatter(Number(value.value))
          : "...",
      ),
    );

    const cellBgColor = getClassForCell(
      "fixed",
      rowIdxHover,
      colIdxHover ?? highlightedColStart,
      colIdxHover ?? highlightedColEnd,
      y,
      x - tableData?.fixedColCount,
    );
    if (x > 0) {
      element.classList.remove(
        "bg-surface-hover",
        "bg-surface-hover/50",
        "bg-gray-100",
        "bg-gray-200",
      );
      element.classList.add(cellBgColor);
    }
    if (x === 0) {
      element.classList.add("pl-0");
      const marker = getMarker(value, y);

      // Gray out rows which are not included
      if (marker.muted) {
        element?.parentElement?.classList.add("text-fg-muted");
      } else {
        element?.parentElement?.classList.remove("text-fg-muted");
      }

      const fontWeight = y === 0 ? "font-semibold" : "font-normal";
      // y === 0 is the totals row, which has no dimension value to link to.
      const href = y === 0 ? undefined : makeHref(value.uri, value.value);
      // The link is the only interactive part of the header; the container stays
      // `pointer-events-none` so clicks fall through to the row's selection
      // handler. Hover reveal is driven by `th:hover` in the global styles below.
      const link = href
        ? `<a
            href="${escapeHtml(href)}"
            title="${escapeHtml(href)}"
            target="_blank"
            rel="noopener noreferrer"
            class="tdd-uri-link pointer-events-auto shrink-0 flex items-center justify-center text-primary-600 opacity-0 transition-opacity"
          >${ExternalLinkIcon}</a>`
        : "";
      return `<div class="flex items-center pointer-events-none w-full h-full overflow-hidden pr-2 gap-1">
        <div class="w-5 shrink-0 h-full flex items-center justify-center">${marker.icon}</div>
        <div class="truncate text-xs ${value.value === null ? "italic text-fg-muted" : ""} ${fontWeight}">${total}</div>${link}</div>`;
    } else if (x === 1)
      return `<div class="text-xs pointer-events-none font-semibold text-right flex items-center justify-end gap-2" >
        ${total}
        ${value.spark}
        </div>`;
    else
      return `<div class="text-xs pointer-events-none  font-normal text-right" >${total}</div>`;
  };

  const renderRowCorner: PivotRenderCallback = (data) => {
    data.element.classList.add("bg-surface-base", "z-10");
    if (data.x === 0) {
      const pinIcon = getPinIcon();
      return `
      <div class="flex items-center font-medium text-left">
        <span pin="true" class="pin w-5 pr-1 shrink-0 h-full flex items-center justify-center">${pinIcon} </span>
        <div sort="dimension" class="flex flex-grow items-center">
          <span  class="flex truncate">${escapeHtml(dimensionLabel)} </span>
        ${
          comparing === "dimension" && sortType === SortType.DIMENSION
            ? `<span>${MeasureArrow(sortDirection)}</span>`
            : ``
        }
        </div>
      </div>`;
    }

    if (data.x === 1)
      return `<div class="text-right font-medium flex items-center" sort="value">
        <span class="truncate">${escapeHtml(measureLabel)} </span>
        ${precision ? precisionChipHTML(precision) : ""}
        ${
          comparing === "dimension" &&
          tableData?.fixedColCount === 2 &&
          sortType === SortType.VALUE
            ? `<span>${MeasureArrow(sortDirection)}</span>`
            : ``
        }
      </div>`;
    if (data.x === 2)
      return `<div class="flex items-center justify-end" sort="value">${PieChart} % 
        ${
          comparing === "dimension" && sortType === SortType.VALUE
            ? MeasureArrow(sortDirection)
            : ``
        }
      </div>`;
  };

  const getColumnWidth = () => {
    return 75;
  };

  const getRowHeaderWidth = (x: number) => {
    return [250, 130, 50][x];
  };

  // Visible line list
  const toggleVisible = (n) => {
    n = parseInt(n);
    if (comparing != "dimension" || n == 0) return;
    const label = tableData?.rowHeaderData[n][0].value;
    if (label !== undefined) onToggleFilter(label);
  };

  const togglePin = () => {
    onTogglePin();
  };

  const handleEvent = (evt, table, attribute, callback) => {
    let currentNode = evt.target;

    let found = currentNode.hasAttribute(attribute);
    while (!found && currentNode !== table) {
      currentNode = currentNode.parentNode;
      found = currentNode.hasAttribute(attribute);
    }
    if (found) {
      const attributeValue = currentNode.getAttribute(attribute);
      callback(attributeValue);
    }
  };

  const handleMouseDown = (evt, table) => {
    // Let URI links navigate without toggling the row's selection.
    if (evt.target.closest("a[href]")) {
      return;
    }
    if (evt.shiftKey && evt.target.title) {
      copyToClipboard(evt.target.title);
      return;
    }
    // The precision chip sits inside the sortable measure header; toggling it
    // must not also change the sort.
    if (evt.target.closest(`[${PRECISION_CHIP_TOGGLE_ATTRIBUTE}]`)) {
      precision?.onToggle?.();
      return;
    }
    handleEvent(evt, table, "__row", toggleVisible);
    handleEvent(evt, table, "sort", (type) => onToggleSort(type));
    handleEvent(evt, table, "pin", togglePin);
  };

  const handleMouseHover = (evt, table) => {
    let newRowIdxHover;
    let newColIdxHover;
    let newHoveringPin = hoveringPin;
    if (evt.type === "mouseout") {
      newRowIdxHover = undefined;
      newColIdxHover = undefined;
      newHoveringPin = false;
    } else {
      handleEvent(evt, table, "__row", (n) => (newRowIdxHover = parseInt(n)));
      handleEvent(evt, table, "__col", (n) => (newColIdxHover = parseInt(n)));
      handleEvent(evt, table, "pin", () => (newHoveringPin = true));
    }

    if (hoveringPin !== newHoveringPin) {
      hoveringPin = newHoveringPin;
      pivot?.draw();
    }

    if (newRowIdxHover !== rowIdxHover && newColIdxHover !== colIdxHover) {
      rowIdxHover = newRowIdxHover;
      colIdxHover = newColIdxHover;
      onHighlight(colIdxHover, rowIdxHover);
      pivot?.draw();
    }
  };

  function resetHighlight() {
    rowIdxHover = undefined;
    colIdxHover = undefined;
    onHighlight(colIdxHover, rowIdxHover);
    pivot?.draw();
  }

  // Scroll to previous position in case of dashboard refresh during reconcile
  let currentPosition: TablePosition;
  let hasScrolled = false;
  let isInitialized;
  function handlePos(pos: PivotPos) {
    currentPosition = pos;
    isInitialized = pivot?.isInitialized();
    if (!$lastKnownPosition || hasScrolled) lastKnownPosition.set(pos);
  }

  $: if (isInitialized && !hasScrolled && $lastKnownPosition) {
    pivot?.scrollToCell($lastKnownPosition?.x0, $lastKnownPosition?.y0);
    hasScrolled =
      currentPosition?.x0 === $lastKnownPosition?.x0 &&
      currentPosition?.y0 === $lastKnownPosition?.y0;
  }

  // Hack: for some reason, not enough columns are being drawn on first render.
  // Force a second initial render to workaround it.
  $: {
    if (pivot) {
      setTimeout(pivot.draw, 0);
    }
  }

  // Add a CSS variable to control the cursor style as table element is not
  // directly available
  $: cssVarStyles = `--cursor: ${
    comparing === "dimension" ? "pointer" : "default"
  }`;
</script>

<div
  role="grid"
  tabindex="0"
  onmouseleave={resetHighlight}
  style:height={comparing === "none" ? "80px" : "calc(100% - 50px)"}
  style={cssVarStyles}
  class="w-full relative h-full select-none pl-4 bg-surface-base"
>
  <Pivot
    bind:this={pivot}
    {getRowHeaderData}
    {getColumnHeaderData}
    {getBodyData}
    rowCount={tableData?.rowCount}
    columnCount={tableData?.columnCount}
    rowHeaderDepth={4}
    columnHeaderDepth={1}
    {renderCell}
    {renderColumnHeader}
    {renderRowHeader}
    {renderRowCorner}
    {getColumnWidth}
    {formatter}
    {getRowHeaderWidth}
    onMouseDown={handleMouseDown}
    onMouseHover={handleMouseHover}
    onPositionChange={handlePos}
  />
</div>

<style>
  /* Define cursor styles */
  :global(regular-table table, regular-table div[sort]) {
    cursor: var(--cursor, default);
  }

  :global(regular-table table tbody tr:first-child, regular-table thead) {
    cursor: default;
  }

  :global(regular-table thead tr:last-child th) {
    border-bottom: solid 1px var(--border);
  }
  :global(.pin) {
    cursor: pointer;
    margin-top: 2px;
  }

  /* Reveal the URI link when hovering its row header. The link itself lives in
     a `pointer-events-none` container, so `group-hover` cannot be used. */
  :global(regular-table th:hover .tdd-uri-link) {
    opacity: 0.7;
  }
</style>
