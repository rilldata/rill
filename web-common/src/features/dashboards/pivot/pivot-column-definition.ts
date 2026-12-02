import PercentageChange from "@rilldata/web-common/components/data-types/PercentageChange.svelte";
import { makeDimensionHref } from "@rilldata/web-common/features/dashboards/dashboard-utils";
import DeltaChange from "@rilldata/web-common/features/dashboards/dimension-table/DeltaChange.svelte";
import DeltaChangePercentage from "@rilldata/web-common/features/dashboards/dimension-table/DeltaChangePercentage.svelte";
import {
  getNextRowLimit,
  LOADING_CELL,
  PIVOT_ROW_HEADER_KEY,
  PIVOT_ROW_TOTAL_KEY,
  SHOW_MORE_BUTTON,
} from "@rilldata/web-common/features/dashboards/pivot/pivot-constants";
import { createMeasureValueFormatter } from "@rilldata/web-common/lib/number-formatting/format-measure-value";
import { formatMeasurePercentageDifference } from "@rilldata/web-common/lib/number-formatting/percentage-formatter";
import { numberPartsToString } from "@rilldata/web-common/lib/number-formatting/utils/number-parts-utils";
import { TIME_GRAIN } from "@rilldata/web-common/lib/time/config";
import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
import { convertISOStringToJSDateWithSameTimeAsSelectedTimeZone } from "@rilldata/web-common/lib/time/timezone";
import type { ColumnDef } from "tanstack-table-8-svelte-5";
import { timeFormat } from "d3-time-format";
import type { ComponentType, SvelteComponent } from "svelte";
import PivotDeltaCell from "./PivotDeltaCell.svelte";
import PivotExpandableCell from "./PivotExpandableCell.svelte";
import PivotMeasureCell from "./PivotMeasureCell.svelte";
import PivotShowMoreCell from "./PivotShowMoreCell.svelte";
import {
  getBaseMeasureNames,
  getRowDimensionForDepth,
  getRowMeasure,
  hasMeasuresLast,
  hasMeasuresOnRows,
} from "./pivot-row-levels";
import {
  cellComponent,
  createIndexMap,
  getAccessorForCell,
  getTimeGrainFromDimension,
  isShowMoreRow,
  isTimeDimension,
} from "./pivot-utils";
import {
  COMPARISON_DELTA,
  COMPARISON_PERCENT,
  PivotChipType,
  type MeasureType,
  type PivotDataRow,
  type PivotDataStoreConfig,
  type PivotMeasureFormatting,
  type PivotTimeConfig,
} from "./types";

function sanitizeHeaderValue(value: unknown): string {
  if (value === "") return "\u00A0";
  if (typeof value === "string") return value;
  return String(value);
}

/***
 * Create nested and grouped column definitions for pivot table
 */
function createColumnDefinitionForDimensions(
  config: PivotDataStoreConfig,
  headers: Record<string, string[]>,
  leafData: ColumnDef<PivotDataRow>[],
  totals: PivotDataRow,
  // Fold a single leaf into its innermost column-dimension header, so the
  // header has one row per column dimension and none for the leaf. Used with
  // measures on rows, whose single value slot has nothing to label.
  collapseLeaf = false,
): ColumnDef<PivotDataRow>[] {
  const dimensionNames = config.colDimensionNames;
  const timeConfig = config.time;

  const filterColumns = Boolean(dimensionNames.length);

  const colValuesIndexMaps = dimensionNames?.map((colDimension) =>
    createIndexMap(headers[colDimension]),
  );

  const levels = dimensionNames.length;
  const collapse = collapseLeaf && leafData.length === 1 && levels > 0;

  // Recursive function to create nested columns
  function createNestedColumns(
    level: number,
    colValuePair: { [key: string]: string },
  ): ColumnDef<PivotDataRow>[] {
    if (level === levels) {
      const accessors = getAccessorForCell(
        dimensionNames,
        colValuesIndexMaps,
        leafData.length,
        colValuePair,
      );

      // Base case: return leaf columns
      const leafNodes = leafData.map((leaf, i) => ({
        ...leaf,
        // Change accessor key to match the nested column structure
        accessorKey: accessors[i],
      }));

      if (!filterColumns) {
        return leafNodes;
      }
      return leafNodes.filter((leaf) =>
        Object.keys(totals).includes(leaf.accessorKey),
      );
    }

    // Recursive case: create nested headers
    const headerValues = headers[dimensionNames?.[level]] ?? [];
    return headerValues.flatMap((value): ColumnDef<PivotDataRow>[] => {
      let displayValue = value;
      if (isTimeDimension(dimensionNames?.[level], timeConfig?.timeDimension)) {
        const timeGrain = getTimeGrainFromDimension(dimensionNames?.[level]);

        const dt = convertISOStringToJSDateWithSameTimeAsSelectedTimeZone(
          value,
          timeConfig?.timeZone || "UTC",
        );
        const timeFormatter = timeFormat(
          timeGrain ? TIME_GRAIN[timeGrain].d3format : "%H:%M",
        ) as (d: Date) => string;

        displayValue = timeFormatter(dt);
      }

      const dimensionPath = {
        ...colValuePair,
        [dimensionNames[level]]: value,
      };

      const nestedColumns = createNestedColumns(level + 1, dimensionPath);
      if (nestedColumns.length === 0) return [];

      if (collapse && level === levels - 1) {
        // The single leaf takes the place of its header
        const [leaf] = nestedColumns;
        return [
          {
            ...leaf,
            header: sanitizeHeaderValue(displayValue),
            meta: { ...leaf.meta, dimensionPath },
          },
        ];
      }

      return [
        {
          header: sanitizeHeaderValue(displayValue),
          columns: nestedColumns,
          meta: {
            dimensionPath,
          },
        },
      ];
    });
  }

  // Start the recursion
  return createNestedColumns(0, {});
}

/**
 * Get formatted value for dimension values. Format
 * time dimension values if present.
 */
function formatDimensionValue(
  value: string,
  depth: number,
  timeConfig: PivotTimeConfig,
  rowDimensionNames: string[],
) {
  const dimension = rowDimensionNames?.[depth];
  if (isTimeDimension(dimension, timeConfig?.timeDimension)) {
    if (
      value === "Total" ||
      value === LOADING_CELL ||
      value === undefined ||
      value === null
    )
      return value;

    const timeGrain = getTimeGrainFromDimension(dimension);

    const dt = convertISOStringToJSDateWithSameTimeAsSelectedTimeZone(
      value,
      timeConfig?.timeZone || "UTC",
    );
    const timeFormatter = timeFormat(
      timeGrain ? TIME_GRAIN[timeGrain]?.d3format : "%H:%M",
    ) as (d: Date) => string;

    return timeFormatter(dt);
  }
  return value;
}

export type MeasureColumnProps = Array<{
  label: string;
  icon?: ComponentType<SvelteComponent>;
  formatter: (
    value: string | number | null | undefined,
  ) => string | (null | undefined);
  tooltipFormatter: (value: unknown) => string | null | undefined;
  name: string;
  type: MeasureType;
  lowerIsBetter: boolean;
  description?: string;
  // Base measure name (without comparison suffix), used to key the color domain.
  measureName: string;
  // Conditional formatting for the main measure column (heatmap/data bar).
  conditionalFormat?: PivotMeasureFormatting;
}>;
export function getMeasureColumnProps(
  config: PivotDataStoreConfig,
): MeasureColumnProps {
  const { measureNames } = config;
  return measureNames.map((m) => {
    let measureName = m;
    let label: string = "";
    let icon: ComponentType<SvelteComponent> | undefined;
    let type: MeasureType = "measure";
    if (m.endsWith(COMPARISON_DELTA)) {
      icon = DeltaChange;
      label = "Δ";
      type = "comparison_delta";
      measureName = m.replace(COMPARISON_DELTA, "");
    } else if (m.endsWith(COMPARISON_PERCENT)) {
      icon = DeltaChangePercentage;
      label = "Δ %";
      type = "comparison_percent";
      measureName = m.replace(COMPARISON_PERCENT, "");
    }
    const measure = config.allMeasures.find(
      (measure) => measure.name === measureName,
    );

    if (!measure) {
      console.warn(`Measure ${m} not found in config.allMeasures`);
    }

    const tooltipFormatter: (value: unknown) => string | null | undefined =
      type === "comparison_percent"
        ? (v) =>
            v != null
              ? numberPartsToString(
                  formatMeasurePercentageDifference(v as number),
                )
              : undefined
        : measure
          ? createMeasureValueFormatter<null | undefined>(measure, "tooltip")
          : (v) => (v != null ? String(v) : undefined);

    return {
      label: label || measure?.displayName || measureName,
      formatter: measure
        ? createMeasureValueFormatter<null | undefined>(measure)
        : (v: string | number | null | undefined) => v?.toString(),
      tooltipFormatter,
      name: m,
      type,
      icon,
      lowerIsBetter: measure?.lowerIsBetter ?? false,
      description: measure?.description,
      measureName,
      // Conditional formatting only applies to the main measure column, not its
      // comparison delta/percent sub-columns.
      conditionalFormat:
        type === "measure"
          ? config.pivot.measureFormatting?.[measureName]
          : undefined,
    };
  });
}

/**
 * A value slot of a pivot with measures on rows: the value, or one of the
 * comparison columns while comparing. Every measure row shares the slots and
 * formats each cell with its own measure.
 */
export type RowMeasureSlot = {
  // The comparison suffix of the slot; "" for the value
  suffix: string;
  // The column id and width key. It is also the key of the row's total in the
  // slot, which the totals column reads.
  name: string;
  label: string;
  icon?: ComponentType<SvelteComponent>;
  type: MeasureType;
};

export function getRowMeasureSlots(
  config: PivotDataStoreConfig,
): RowMeasureSlot[] {
  const slots: RowMeasureSlot[] = [
    {
      suffix: "",
      name: PIVOT_ROW_TOTAL_KEY,
      label: m.pivot_value_header(),
      type: "measure",
    },
  ];
  if (config.enableComparison) {
    slots.push(
      {
        suffix: COMPARISON_DELTA,
        name: `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_DELTA}`,
        label: "Δ",
        icon: DeltaChange,
        type: "comparison_delta",
      },
      {
        suffix: COMPARISON_PERCENT,
        name: `${PIVOT_ROW_TOTAL_KEY}${COMPARISON_PERCENT}`,
        label: "Δ %",
        icon: DeltaChangePercentage,
        type: "comparison_percent",
      },
    );
  }
  return slots;
}

/**
 * The value slots in the shape the table components use for measure columns
 * (widths, borders and header rows), from the measures' column props (see
 * getMeasureColumnProps). The formatter is the first measure's and only sizes
 * the columns; the cells format with the measure of their row.
 */
export function getRowMeasureSlotProps(
  config: PivotDataStoreConfig,
  measures: MeasureColumnProps,
): MeasureColumnProps {
  const [firstMeasure] = getBaseMeasureNames(config);
  return getRowMeasureSlots(config).map((slot) => {
    const sample = measures.find(
      (measure) => measure.name === `${firstMeasure}${slot.suffix}`,
    );
    return {
      label: slot.label,
      icon: slot.icon,
      formatter:
        sample?.formatter ??
        ((v: string | number | null | undefined) => v?.toString()),
      tooltipFormatter:
        sample?.tooltipFormatter ??
        ((v: unknown) => (v != null ? String(v) : undefined)),
      name: slot.name,
      type: slot.type,
      lowerIsBetter: false,
      measureName: "",
    };
  });
}

export type DimensionColumnProps = Array<{
  label: string;
  name: string;
  description?: string;
}>;

export function getDimensionColumnProps(
  dimensionNames: string[],
  config: PivotDataStoreConfig,
): DimensionColumnProps {
  return dimensionNames.map((d) => {
    const dimension = config.allDimensions.find(
      (dimension) => dimension.name === d || dimension.column === d,
    );
    let label = dimension?.displayName || d;
    let description = dimension?.description;
    if (isTimeDimension(d, config.time.timeDimension)) {
      const timeGrain = getTimeGrainFromDimension(d);
      const grainLabel = TIME_GRAIN[timeGrain]?.label || d;
      // Display-only column header; the stable backend key stays `name` (below).
      label = m.pivot_time_dimension_header({ grain: grainLabel });
      description = undefined;
    }
    return {
      label,
      name: d,
      description,
    };
  });
}

/**
 * Create column definitions object for pivot table
 * as required by Tanstack Table
 */
export function getColumnDefForPivot(
  config: PivotDataStoreConfig,
  columnDimensionAxes: Record<string, string[]> | undefined,
  totals: PivotDataRow,
) {
  const { rowDimensionNames, colDimensionNames, isFlat } = config;

  const measures = getMeasureColumnProps(config);
  const rowDimensions = getDimensionColumnProps(rowDimensionNames, config);
  const colDimensions = getDimensionColumnProps(colDimensionNames, config);

  return isFlat
    ? getFlatColumnDef(config, measures, rowDimensions, rowDimensionNames)
    : getNestedColumnDef(
        config,
        measures,
        rowDimensions,
        colDimensions,
        columnDimensionAxes,
        totals,
        rowDimensionNames,
      );
}

function getFlatColumnDef(
  config: PivotDataStoreConfig,
  measures: MeasureColumnProps,
  rowDimensions: DimensionColumnProps,
  rowDimensionNames: string[],
): ColumnDef<PivotDataRow>[] {
  const rowDefinitions: ColumnDef<PivotDataRow>[] = rowDimensions.map(
    (d, i) => {
      return {
        id: d.name,
        accessorFn: (row) => row[d.name],
        header: d.label || d.name,
        meta: {
          description: d.description,
        },
        cell: ({ row, getValue }) => {
          const rawValue = getValue() as string;
          const value = formatDimensionValue(
            rawValue,
            i,
            config.time,
            rowDimensionNames,
          );
          const href = makeDimensionHref(row.original, d.name, rawValue);
          if (href) {
            return cellComponent(PivotExpandableCell, {
              value: value === null ? "null" : value,
              row,
              href,
              expandable: false,
            });
          }
          if (value === null) return "null";
          return value;
        },
      };
    },
  );

  const leafColumns: ColumnDef<PivotDataRow>[] = measures.map((m) => {
    return {
      accessorKey: m.name,
      header: m.label || m.name,
      name: m.name,
      meta: {
        icon: m.icon,
        tooltipFormatter: m.tooltipFormatter,
        description: m.description,
        conditionalFormat: m.conditionalFormat,
        measureName: m.measureName,
      },
      cell: (info) => {
        const measureValue = info.getValue() as number | null | undefined;
        const row = info.row;
        const isShowMore = isShowMoreRow(row);

        if (m.type === "comparison_percent") {
          return cellComponent(PercentageChange, {
            isNull: measureValue == null,
            color: "text-fg-secondary",
            value:
              measureValue !== null && measureValue !== undefined
                ? formatMeasurePercentageDifference(measureValue)
                : null,
            inTable: true,
            lowerIsBetter: m.lowerIsBetter,
          });
        } else if (m.type === "comparison_delta") {
          return cellComponent(PivotDeltaCell, {
            formattedValue: m.formatter(measureValue),
            value: measureValue,
            lowerIsBetter: m.lowerIsBetter,
          });
        }
        const value = m.formatter(measureValue);

        if (value == null)
          return cellComponent(PivotMeasureCell, { isShowMoreRow: isShowMore });
        return value;
      },
    };
  });

  const columns = config.pivot.columns;
  const timeDimension = config.time?.timeDimension;

  const measureDefMap = new Map<string, ColumnDef<PivotDataRow>>();
  const dimensionDefMap = new Map<string, ColumnDef<PivotDataRow>>();

  measures.forEach((m, i) => {
    measureDefMap.set(m.name, leafColumns[i]);
  });

  rowDimensions.forEach((d, i) => {
    dimensionDefMap.set(d.name, rowDefinitions[i]);
  });

  // Final column definitions in the order they should appear
  const orderedColumnDefs: ColumnDef<PivotDataRow>[] = [];

  // Process columns in the original order
  columns.forEach((column) => {
    const id = column.id;
    const type = column.type;

    if (type === PivotChipType.Measure) {
      // Add the main measure
      const measureDef = measureDefMap.get(id);
      if (measureDef) {
        orderedColumnDefs.push(measureDef);

        // Add any associated comparison measures right after
        const deltaMeasureName = `${id}${COMPARISON_DELTA}`;
        const deltaMeasureDef = measureDefMap.get(deltaMeasureName);
        if (deltaMeasureDef) {
          orderedColumnDefs.push(deltaMeasureDef);
        }

        const percentMeasureName = `${id}${COMPARISON_PERCENT}`;
        const percentMeasureDef = measureDefMap.get(percentMeasureName);
        if (percentMeasureDef) {
          orderedColumnDefs.push(percentMeasureDef);
        }
      }
    } else {
      let dimensionId = id;
      if (type === PivotChipType.Time) {
        dimensionId = `${timeDimension}_rill_${id}`;
      }

      const dimensionDef = dimensionDefMap.get(dimensionId);
      if (dimensionDef) {
        orderedColumnDefs.push(dimensionDef);
      }
    }
  });

  return orderedColumnDefs;
}

export function getRowNestedLabel(
  rowDimensions: Array<{ label: string; name: string }>,
) {
  return rowDimensions.map((d) => d.label || d.name).join(" > ");
}

/**
 * A cell of a measure column: the comparison components for the delta and
 * percent columns, the formatted value otherwise. A null value and the
 * "show more" row render the empty measure cell.
 */
function renderMeasureCell(
  measure: MeasureColumnProps[number],
  measureValue: number | null | undefined,
  isShowMore: boolean,
) {
  if (isShowMore) {
    return cellComponent(PivotMeasureCell, { isShowMoreRow: true });
  }

  if (measure.type === "comparison_percent") {
    return cellComponent(PercentageChange, {
      isNull: measureValue == null,
      color: "text-fg-secondary",
      value:
        measureValue !== null && measureValue !== undefined
          ? formatMeasurePercentageDifference(measureValue)
          : null,
      inTable: true,
      lowerIsBetter: measure.lowerIsBetter,
    });
  } else if (measure.type === "comparison_delta") {
    return cellComponent(PivotDeltaCell, {
      formattedValue: measure.formatter(measureValue),
      value: measureValue,
      lowerIsBetter: measure.lowerIsBetter,
    });
  }
  const value = measure.formatter(measureValue);

  if (value == null) {
    return cellComponent(PivotMeasureCell, { isShowMoreRow: false });
  }
  return value;
}

/**
 * The merged row-header column of the classic layout. It is keyed by the
 * first row dimension; the rows nested below store their value under the same
 * key, and the depth of a row tells which dimension the value belongs to.
 */
function getRowHeaderColumnDefs(
  config: PivotDataStoreConfig,
  rowDimensions: DimensionColumnProps,
  rowDimensionNames: string[],
): ColumnDef<PivotDataRow>[] {
  // For nested tables, we only use the first row dimension in the column definition
  const rowDimensionsForColumnDef = rowDimensions.slice(0, 1);
  const nestedLabel = getRowNestedLabel(rowDimensions);

  // Check if there are nested dimensions (more than one row dimension)
  const hasNestedDimensions = rowDimensions.length > 1;

  return rowDimensionsForColumnDef.map((d) => {
    return {
      id: d.name,
      accessorFn: (row) => row[d.name],
      header: nestedLabel,
      meta: {
        // The header collapses multiple row dimensions into one label, so a
        // single description only makes sense when there is one row dimension.
        description: rowDimensions.length === 1 ? d.description : undefined,
      },
      cell: ({ row, getValue }) => {
        const value = getValue() as string;

        // Handle Show More button
        if (value === SHOW_MORE_BUTTON) {
          const currentLimit = row.original.__currentLimit as number;
          return cellComponent(PivotShowMoreCell, {
            row,
            dimensionLabel:
              rowDimensions?.[row.depth]?.label ||
              rowDimensions?.[row.depth]?.name,
            currentLimit,
            nextLimit: getNextRowLimit(currentLimit),
            hasNestedDimensions,
          });
        }

        const formattedDimensionValue = formatDimensionValue(
          value,
          row.depth,
          config.time,
          rowDimensionNames,
        );

        // The value at a given depth belongs to that depth's dimension, so
        // resolve the URI against the dimension at the row's depth.
        const href = makeDimensionHref(
          row.original,
          rowDimensionNames[row.depth],
          value,
        );

        return cellComponent(PivotExpandableCell, {
          value: formattedDimensionValue,
          row,
          hasNestedDimensions,
          href,
        });
      },
    };
  });
}

/**
 * The merged row-header column of a pivot with measures on rows. It shows the
 * measure's display name on the measure rows and the dimension values on the
 * other rows. With the measures first those are nested below the measures and
 * belong to the dimension one level up; with the measures last they come
 * first, and the measure rows are the innermost level.
 */
function getMeasureRowHeaderColumnDefs(
  config: PivotDataStoreConfig,
  measures: MeasureColumnProps,
  rowDimensions: DimensionColumnProps,
  rowDimensionNames: string[],
): ColumnDef<PivotDataRow>[] {
  const measureLabels = new Map(
    measures
      .filter((measure) => measure.type === "measure")
      .map((measure) => [measure.name, measure.label]),
  );
  const measureLevel = {
    label: m.dashboard_measures(),
    name: PIVOT_ROW_HEADER_KEY,
  };
  const nestedLabel = getRowNestedLabel(
    hasMeasuresLast(config)
      ? [...rowDimensions, measureLevel]
      : [measureLevel, ...rowDimensions],
  );
  const hasNestedDimensions = rowDimensions.length > 0;
  // The row dimension of a row's depth, as an index into rowDimensions
  const dimensionIndex = (depth: number) => {
    const dimension = getRowDimensionForDepth(config, depth);
    return dimension === undefined ? -1 : rowDimensionNames.indexOf(dimension);
  };

  return [
    {
      id: PIVOT_ROW_HEADER_KEY,
      accessorFn: (row) => row[PIVOT_ROW_HEADER_KEY],
      header: nestedLabel,
      cell: ({ row, getValue }) => {
        const value = getValue() as string;

        // Handle Show More button
        if (value === SHOW_MORE_BUTTON) {
          const dimension = rowDimensions[dimensionIndex(row.depth)];
          const currentLimit = row.original.__currentLimit as number;
          return cellComponent(PivotShowMoreCell, {
            row,
            dimensionLabel: dimension?.label || dimension?.name,
            currentLimit,
            nextLimit: getNextRowLimit(currentLimit),
            hasNestedDimensions,
          });
        }

        const dimensionDepth = dimensionIndex(row.depth);
        if (dimensionDepth === -1) {
          return cellComponent(PivotExpandableCell, {
            value: measureLabels.get(value) ?? value,
            row,
            hasNestedDimensions,
          });
        }

        const formattedDimensionValue = formatDimensionValue(
          value,
          dimensionDepth,
          config.time,
          rowDimensionNames,
        );
        const href = makeDimensionHref(
          row.original,
          rowDimensionNames[dimensionDepth],
          value,
        );

        return cellComponent(PivotExpandableCell, {
          value: formattedDimensionValue,
          row,
          hasNestedDimensions,
          href,
        });
      },
    },
  ];
}

/** The leaf columns of the classic layout: one per measure. */
function getMeasureLeafColumnDefs(
  measures: MeasureColumnProps,
): (ColumnDef<PivotDataRow> & { name: string })[] {
  return measures.map((m) => {
    return {
      accessorKey: m.name,
      header: m.label || m.name,
      name: m.name,
      meta: {
        icon: m.icon,
        tooltipFormatter: m.tooltipFormatter,
        description: m.description,
        conditionalFormat: m.conditionalFormat,
        measureName: m.measureName,
      },
      cell: (info) =>
        renderMeasureCell(
          m,
          info.getValue() as number | null | undefined,
          isShowMoreRow(info.row),
        ),
    };
  });
}

/**
 * The leaf columns of a pivot with measures on rows: one per value slot. The
 * cells format with the measure of their row, so the columns carry no measure
 * of their own. A row without a measure, the dimension rows above the measure
 * rows when the measures are last, has no values and leaves its cells blank.
 */
function getRowMeasureSlotColumnDefs(
  config: PivotDataStoreConfig,
  measures: MeasureColumnProps,
): (ColumnDef<PivotDataRow> & { name: string })[] {
  const measuresByName = new Map(
    measures.map((measure) => [measure.name, measure]),
  );
  return getRowMeasureSlots(config).map((slot) => {
    return {
      accessorKey: slot.name,
      header: slot.label,
      name: slot.name,
      meta: {
        icon: slot.icon,
        rowMeasureSuffix: slot.suffix,
      },
      cell: (info) => {
        const isShowMore = isShowMoreRow(info.row);
        const rowMeasure = getRowMeasure(info.row.original);
        const measure =
          rowMeasure === undefined
            ? undefined
            : measuresByName.get(`${rowMeasure}${slot.suffix}`);
        if (!measure) {
          return cellComponent(PivotMeasureCell, {
            isShowMoreRow: isShowMore || rowMeasure === undefined,
          });
        }
        return renderMeasureCell(
          measure,
          info.getValue() as number | null | undefined,
          isShowMore,
        );
      },
    };
  });
}

function getNestedColumnDef(
  config: PivotDataStoreConfig,
  measures: MeasureColumnProps,
  rowDimensions: DimensionColumnProps,
  colDimensions: DimensionColumnProps,
  columnDimensionAxes: Record<string, string[]> | undefined,
  totals: PivotDataRow,
  rowDimensionNames: string[],
): ColumnDef<PivotDataRow>[] {
  const measuresOnRows = hasMeasuresOnRows(config);

  const rowDefinitions = measuresOnRows
    ? getMeasureRowHeaderColumnDefs(
        config,
        measures,
        rowDimensions,
        rowDimensionNames,
      )
    : getRowHeaderColumnDefs(config, rowDimensions, rowDimensionNames);

  // The leaf columns: one per measure, or one per value slot (the value, plus
  // the delta and percent while comparing) when measures are on rows.
  const leafColumns = measuresOnRows
    ? getRowMeasureSlotColumnDefs(config, measures)
    : getMeasureLeafColumnDefs(measures);
  const collapseLeaf = measuresOnRows && leafColumns.length === 1;

  const hasRows = measuresOnRows || config.rowDimensionNames.length > 0;
  const hasColumns = config.colDimensionNames.length > 0;

  // The row-header column nests under one group per column dimension so it is
  // as deep as the data columns. A collapsed leaf takes one level away, so the
  // innermost column dimension's label is dropped from the header corner.
  const groupDimensions = collapseLeaf
    ? colDimensions.slice(0, -1)
    : colDimensions;

  let firstDimensionColumns: ColumnDef<PivotDataRow>[] = rowDefinitions;
  if (hasRows && hasColumns) {
    firstDimensionColumns = groupDimensions.reduceRight((acc, dimension) => {
      const { label, name, description } = dimension;

      const headColumn = {
        id: name,
        header: label || name,
        meta: {
          description,
        },
        columns: acc,
      };

      return [headColumn];
    }, rowDefinitions);
  }

  // Create grouped column definitions
  const groupedColDef = createColumnDefinitionForDimensions(
    config,
    columnDimensionAxes || {},
    leafColumns,
    totals,
    collapseLeaf,
  );

  // Construct column def for Row Totals
  let rowTotalsColumns: ColumnDef<PivotDataRow>[] = [];
  if (config.pivot.showTotalsColumn !== false && hasRows && hasColumns) {
    // A column dimension value can itself read "Total".
    // The totals then take the longer label, so the two groups can be told apart.
    const totalsHeader = groupedColDef.some(
      (column) => column.header === m.pivot_totals_column_header(),
    )
      ? m.pivot_grand_total_column_header()
      : m.pivot_totals_column_header();
    // The row-totals column reuses the leaf measure defs but holds aggregate
    // values, so mark them to exclude from conditional formatting (their
    // magnitudes would dominate the per-measure color domain).
    const totalsLeafData = leafColumns.map((leaf) => {
      const totalsLeaf: ColumnDef<PivotDataRow> = {
        ...leaf,
        meta: { ...leaf.meta, isRowTotal: true },
      };
      // A collapsed leaf has no label of its own: it carries the totals label
      // when there is no group above it, and stays blank below a labeled group.
      if (collapseLeaf) {
        totalsLeaf.header = groupDimensions.length ? "\u00A0" : totalsHeader;
      }
      return totalsLeaf;
    });
    // The totals get one group per column dimension, so they sit under the same header rows as the other columns.
    // Only the outermost group is labeled:
    // the header rows have no lines between them, so the label reads as one header spanning all levels.
    rowTotalsColumns = groupDimensions.reduceRight((acc, dimension, i) => {
      const { name } = dimension;

      const headColumn = {
        id: name,
        header: i === 0 ? totalsHeader : "",
        columns: acc,
      };

      return [headColumn];
    }, totalsLeafData);
  }

  return [...firstDimensionColumns, ...rowTotalsColumns, ...groupedColDef];
}
