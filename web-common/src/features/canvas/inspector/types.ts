import type { ComponentAlignment } from "@rilldata/web-common/features/canvas/components/types";
import type {
  ChartLegend,
  ChartSortDirectionOptions,
} from "@rilldata/web-common/features/components/charts/types";

type SemanticInputTypes =
  | "metrics"
  | "measure"
  | "dimension"
  | "multi_fields"
  | "multi_fields_format"
  | "adhoc_measures"
  | "metrics_sql";
type NativeInputTypes = "text" | "number" | "boolean" | "textarea" | "select";
type ChartInputTypes = "positional" | "mark" | "tooltip" | "config";
type CustomInputTypes =
  | "rill_time"
  | "sparkline"
  | "comparison_options"
  | "map_color"
  | "map_regions"
  | "vega_spec"
  | "switcher_tab"
  | "ai_generate"
  | "labels"
  | "default_sort";
type PositionalInputTypes = "alignment";

export type InputType =
  | NativeInputTypes
  | SemanticInputTypes
  | ChartInputTypes
  | CustomInputTypes
  | PositionalInputTypes;

export type FilterInputTypes = "time_filters" | "dimension_filters";

export type FieldType = "measure" | "dimension" | "time";

export type SortSelectorConfig = {
  enable: boolean;
  customSortItems?: string[];
  defaultSort?: string;
  options?: ChartSortDirectionOptions[];
};

export type ChartFieldInput = {
  type: FieldType | "value";
  excludedValues?: string[];
  axisTitleSelector?: boolean;
  hideTimeDimension?: boolean;
  geoOnly?: boolean;
  originSelector?: boolean;
  sortSelector?: SortSelectorConfig;
  limitSelector?: { defaultLimit: number };
  colorMappingSelector?: {
    enable: boolean;
    values?: string[];
    isContinuous?: boolean;
  };
  colorRangeSelector?: {
    enable: boolean;
  };
  nullSelector?: boolean;
  labelAngleSelector?: boolean;
  axisRangeSelector?: boolean;
  multiFieldSelector?: boolean;
  /**
   * For combo charts individual field can be a bar or line chart.
   */
  markTypeSelector?: boolean;
  /**
   * The default legend position for the chart.
   * If this key is not specified, legend selector will not be shown.
   */
  defaultLegendOrientation?: ChartLegend;
  /**
   * For measures toggle for displaying measure total value
   */
  totalSelector?: boolean;
  /**
   * Marks a field as optional which can be removed from the chart.
   */
  isRemovable?: boolean;
};

export interface ComponentInputParam {
  type: InputType;
  label?: string;
  showInUI?: boolean; // If not specified, can assume true
  optional?: boolean;
  description?: string; // Tooltip description for the input
  meta?: {
    allowedTypes?: FieldType[]; // Specify which field types are allowed for multi-field selection
    defaultAlignment?: ComponentAlignment;
    chartFieldInput?: ChartFieldInput;
    /**
     * For positional fields whose axis can change (e.g. horizontal bars):
     * the axis the field is currently drawn on, shown beside the label.
     */
    axisLabel?: string;
    /**
     * For a switcher whose value is derived from the spec rather than stored
     * under its key: the value to show. Takes precedence over the spec.
     */
    value?: string;
    /**
     * For a switcher: picking the `default` option removes the property from
     * the spec instead of writing the default value.
     */
    omitDefault?: boolean;
    /**
     * Marks a measure/dimension field as removable, showing a remove button on
     * the selected chip. On removal the property is cleared from the spec.
     */
    isRemovable?: boolean;
    layout?: "default" | "grouped";
    /**
     * If true, the boolean input will be inverted. This is useful when true
     * is the intended default state
     */
    invertBoolean?: boolean;
    [key: string]: any;
  };
}

export interface FilterInputParam {
  type: FilterInputTypes;
  meta?: Record<string, any>;
}

// Extract<..., string> keeps specs with a string index signature (e.g.
// ComponentRefSpec) from widening keys to string | number.
export type AllKeys<T> = T extends any ? Extract<keyof T, string> : never;

export interface InputParams<T> {
  options: Partial<Record<AllKeys<T>, ComponentInputParam>>;
  filter: Partial<Record<FilterInputTypes, FilterInputParam>> | [];
}
