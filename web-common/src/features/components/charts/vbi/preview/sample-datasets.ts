import type { VBIChartDSLInput } from "@visactor/vbi";
import type { VbiColumnSchema, VbiRow } from "../types";

export interface PreviewPreset {
  id: string;
  label: string;
  badge: string;
  description: string;
  tableName: string;
  schema: VbiColumnSchema[];
  rows: VbiRow[];
  initialDsl: VBIChartDSLInput;
  defaultShowFilters?: boolean;
}

export const AD_BIDS_SCHEMA: VbiColumnSchema[] = [
  { name: "event_date", type: "date", label: "Event Date" },
  { name: "region", type: "string", label: "Region" },
  { name: "channel", type: "string", label: "Channel" },
  { name: "revenue_usd", type: "number", label: "Revenue (USD)" },
  { name: "impressions", type: "number", label: "Impressions" },
  { name: "clicks", type: "number", label: "Clicks" },
  { name: "ecpm", type: "number", label: "eCPM ($)" },
];

export const AD_BIDS_ROWS: VbiRow[] = [
  // 2026-01
  {
    event_date: "2026-01-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 184200,
    impressions: 1420000,
    clicks: 68400,
    ecpm: 12.97,
  },
  {
    event_date: "2026-01-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 132500,
    impressions: 1180000,
    clicks: 49200,
    ecpm: 11.23,
  },
  {
    event_date: "2026-01-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 96400,
    impressions: 740000,
    clicks: 28900,
    ecpm: 13.03,
  },
  {
    event_date: "2026-01-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 121800,
    impressions: 1030000,
    clicks: 46100,
    ecpm: 11.83,
  },
  {
    event_date: "2026-01-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 88900,
    impressions: 840000,
    clicks: 33400,
    ecpm: 10.58,
  },
  {
    event_date: "2026-01-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 94200,
    impressions: 910000,
    clicks: 41200,
    ecpm: 10.35,
  },
  // 2026-02
  {
    event_date: "2026-02-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 198600,
    impressions: 1510000,
    clicks: 73200,
    ecpm: 13.15,
  },
  {
    event_date: "2026-02-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 146800,
    impressions: 1290000,
    clicks: 54100,
    ecpm: 11.38,
  },
  {
    event_date: "2026-02-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 112300,
    impressions: 820000,
    clicks: 34200,
    ecpm: 13.7,
  },
  {
    event_date: "2026-02-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 134100,
    impressions: 1110000,
    clicks: 50300,
    ecpm: 12.08,
  },
  {
    event_date: "2026-02-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 95400,
    impressions: 890000,
    clicks: 36800,
    ecpm: 10.72,
  },
  {
    event_date: "2026-02-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 108900,
    impressions: 1020000,
    clicks: 46800,
    ecpm: 10.68,
  },
  // 2026-03
  {
    event_date: "2026-03-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 224500,
    impressions: 1680000,
    clicks: 82400,
    ecpm: 13.36,
  },
  {
    event_date: "2026-03-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 164200,
    impressions: 1410000,
    clicks: 61200,
    ecpm: 11.65,
  },
  {
    event_date: "2026-03-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 129800,
    impressions: 910000,
    clicks: 39100,
    ecpm: 14.26,
  },
  {
    event_date: "2026-03-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 148900,
    impressions: 1220000,
    clicks: 55800,
    ecpm: 12.2,
  },
  {
    event_date: "2026-03-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 109600,
    impressions: 980000,
    clicks: 41500,
    ecpm: 11.18,
  },
  {
    event_date: "2026-03-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 126400,
    impressions: 1160000,
    clicks: 53900,
    ecpm: 10.9,
  },
  // 2026-04
  {
    event_date: "2026-04-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 241800,
    impressions: 1790000,
    clicks: 88900,
    ecpm: 13.51,
  },
  {
    event_date: "2026-04-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 178400,
    impressions: 1520000,
    clicks: 66800,
    ecpm: 11.74,
  },
  {
    event_date: "2026-04-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 144200,
    impressions: 990000,
    clicks: 43800,
    ecpm: 14.57,
  },
  {
    event_date: "2026-04-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 162400,
    impressions: 1310000,
    clicks: 61400,
    ecpm: 12.4,
  },
  {
    event_date: "2026-04-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 118200,
    impressions: 1050000,
    clicks: 44900,
    ecpm: 11.26,
  },
  {
    event_date: "2026-04-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 141200,
    impressions: 1280000,
    clicks: 60100,
    ecpm: 11.03,
  },
  // 2026-05
  {
    event_date: "2026-05-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 268400,
    impressions: 1940000,
    clicks: 97400,
    ecpm: 13.84,
  },
  {
    event_date: "2026-05-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 194500,
    impressions: 1640000,
    clicks: 72400,
    ecpm: 11.86,
  },
  {
    event_date: "2026-05-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 161900,
    impressions: 1090000,
    clicks: 48600,
    ecpm: 14.85,
  },
  {
    event_date: "2026-05-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 176800,
    impressions: 1410000,
    clicks: 66200,
    ecpm: 12.54,
  },
  {
    event_date: "2026-05-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 129400,
    impressions: 1130000,
    clicks: 49200,
    ecpm: 11.45,
  },
  {
    event_date: "2026-05-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 158700,
    impressions: 1410000,
    clicks: 67200,
    ecpm: 11.26,
  },
  // 2026-06
  {
    event_date: "2026-06-15",
    region: "North America",
    channel: "Search",
    revenue_usd: 292100,
    impressions: 2090000,
    clicks: 106200,
    ecpm: 13.98,
  },
  {
    event_date: "2026-06-15",
    region: "North America",
    channel: "Social",
    revenue_usd: 212300,
    impressions: 1760000,
    clicks: 79100,
    ecpm: 12.06,
  },
  {
    event_date: "2026-06-15",
    region: "North America",
    channel: "Video",
    revenue_usd: 179400,
    impressions: 1190000,
    clicks: 54200,
    ecpm: 15.08,
  },
  {
    event_date: "2026-06-15",
    region: "Europe",
    channel: "Search",
    revenue_usd: 191200,
    impressions: 1510000,
    clicks: 71800,
    ecpm: 12.66,
  },
  {
    event_date: "2026-06-15",
    region: "Europe",
    channel: "Social",
    revenue_usd: 141800,
    impressions: 1220000,
    clicks: 53900,
    ecpm: 11.62,
  },
  {
    event_date: "2026-06-15",
    region: "APAC",
    channel: "Search",
    revenue_usd: 176500,
    impressions: 1540000,
    clicks: 74600,
    ecpm: 11.46,
  },
];

export const PREVIEW_PRESETS: PreviewPreset[] = [
  {
    id: "nested-filter-column",
    label: "Nested AND/OR Filter + Date Bucketing",
    badge: "Filter Tree",
    description:
      "Monthly revenue grouped by Region with a live recursive WHERE (Region IN (...) AND (Channel = 'Search' OR Revenue >= 140000)) + HAVING SUM(Revenue) >= 120000.",
    tableName: "ad_bids_metrics",
    schema: AD_BIDS_SCHEMA,
    rows: AD_BIDS_ROWS,
    defaultShowFilters: true,
    initialDsl: {
      connectorId: "preview-nested-filter",
      chartType: "columnParallel",
      dimensions: [
        {
          id: "dim-month",
          field: "event_date",
          alias: "Month",
          encoding: "xAxis",
          aggregate: { func: "toMonth" },
        },
        {
          id: "dim-region",
          field: "region",
          alias: "Region",
          encoding: "color",
        },
      ],
      measures: [
        {
          id: "mea-rev",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "yAxis",
          aggregate: { func: "sum" },
          format: {
            autoFormat: false,
            type: "number",
            prefix: "$",
            thousandSeparator: true,
            fractionDigits: 0,
          },
        },
      ],
      whereFilter: {
        id: "root",
        op: "and",
        conditions: [
          {
            id: "wf-region",
            field: "region",
            op: "in",
            value: ["North America", "Europe"],
          },
          {
            id: "fg-or-branch",
            op: "or",
            conditions: [
              {
                id: "wf-channel",
                field: "channel",
                op: "=",
                value: "Search",
              },
              {
                id: "wf-high-rev",
                field: "revenue_usd",
                op: ">=",
                value: 140000,
              },
            ],
          },
        ],
      },
      havingFilter: {
        id: "root",
        op: "and",
        conditions: [
          {
            id: "hf-sum-rev",
            field: "revenue_usd",
            aggregate: { func: "sum" },
            op: ">=",
            value: 120000,
          },
        ],
      },
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "dual-axis-channels",
    label: "Dual Axis (Primary + Secondary Y)",
    badge: "Multi-Channel",
    description:
      "Visual channel mapping binding Revenue to Primary Y (USD) and Clicks to Secondary Y (Compact K) over Monthly date buckets.",
    tableName: "ad_bids_metrics",
    schema: AD_BIDS_SCHEMA,
    rows: AD_BIDS_ROWS,
    defaultShowFilters: false,
    initialDsl: {
      connectorId: "preview-dual-axis",
      chartType: "dualAxis",
      dimensions: [
        {
          id: "da-month",
          field: "event_date",
          alias: "Month",
          encoding: "xAxis",
          aggregate: { func: "toMonth" },
        },
      ],
      measures: [
        {
          id: "da-rev",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "primaryYAxis",
          aggregate: { func: "sum" },
          format: {
            autoFormat: false,
            type: "number",
            prefix: "$",
            thousandSeparator: true,
            fractionDigits: 0,
          },
        },
        {
          id: "da-clicks",
          field: "clicks",
          alias: "Clicks",
          encoding: "secondaryYAxis",
          aggregate: { func: "sum" },
          format: {
            autoFormat: false,
            type: "number",
            ratio: 1000,
            symbol: "K",
            fractionDigits: 1,
          },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "scatter-4-channel",
    label: "Scatter (X · Y · Size · Color)",
    badge: "4 Channels",
    description:
      "Multi-channel scatter encoding Impressions (X), Revenue (Y), Clicks (Size), and Channel (Color) with Month detail.",
    tableName: "ad_bids_metrics",
    schema: AD_BIDS_SCHEMA,
    rows: AD_BIDS_ROWS,
    defaultShowFilters: false,
    initialDsl: {
      connectorId: "preview-scatter",
      chartType: "scatter",
      dimensions: [
        {
          id: "sc-channel",
          field: "channel",
          alias: "Channel",
          encoding: "color",
        },
        {
          id: "sc-month",
          field: "event_date",
          alias: "Month",
          encoding: "detail",
          aggregate: { func: "toMonth" },
        },
      ],
      measures: [
        {
          id: "sc-imp",
          field: "impressions",
          alias: "Impressions",
          encoding: "xAxis",
          aggregate: { func: "sum" },
        },
        {
          id: "sc-rev",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "yAxis",
          aggregate: { func: "sum" },
        },
        {
          id: "sc-clicks",
          field: "clicks",
          alias: "Clicks",
          encoding: "size",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "pivot-table-explorer",
    label: "Canvas PivotTable (Rows × Cols)",
    badge: "PivotTable",
    description:
      "Hierarchical VTable Canvas PivotTable with Region > Channel rows, Quarter columns, and SUM(Revenue) + AVG(eCPM) measures.",
    tableName: "ad_bids_metrics",
    schema: AD_BIDS_SCHEMA,
    rows: AD_BIDS_ROWS,
    defaultShowFilters: false,
    initialDsl: {
      connectorId: "preview-pivot",
      chartType: "pivotTable",
      dimensions: [
        { id: "pv-region", field: "region", alias: "Region", encoding: "row" },
        {
          id: "pv-channel",
          field: "channel",
          alias: "Channel",
          encoding: "row",
        },
        {
          id: "pv-quarter",
          field: "event_date",
          alias: "Quarter",
          encoding: "column",
          aggregate: { func: "toQuarter" },
        },
      ],
      measures: [
        {
          id: "pv-rev",
          field: "revenue_usd",
          alias: "Revenue",
          aggregate: { func: "sum" },
          format: {
            autoFormat: false,
            type: "number",
            prefix: "$",
            thousandSeparator: true,
            fractionDigits: 0,
          },
        },
        {
          id: "pv-ecpm",
          field: "ecpm",
          alias: "Avg eCPM",
          aggregate: { func: "avg" },
          format: {
            autoFormat: false,
            type: "number",
            thousandSeparator: true,
            fractionDigits: 2,
          },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
];

export interface GalleryCardSpec {
  id: string;
  title: string;
  subtitle: string;
  dsl: VBIChartDSLInput;
}

export const GALLERY_CARDS: GalleryCardSpec[] = [
  {
    id: "dual-axis",
    title: "Dual Axis · Revenue vs Clicks",
    subtitle: "VChart Canvas · primaryYAxis + secondaryYAxis",
    dsl: {
      connectorId: "gallery",
      chartType: "dualAxis",
      dimensions: [
        {
          id: "g1-d1",
          field: "event_date",
          alias: "Month",
          encoding: "xAxis",
          aggregate: { func: "toMonth" },
        },
      ],
      measures: [
        {
          id: "g1-m1",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "primaryYAxis",
          aggregate: { func: "sum" },
        },
        {
          id: "g1-m2",
          field: "clicks",
          alias: "Clicks",
          encoding: "secondaryYAxis",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "pivot-table",
    title: "Canvas PivotTable · Region × Channel",
    subtitle: "VTable Canvas · Multi-measure hierarchical aggregation",
    dsl: {
      connectorId: "gallery",
      chartType: "pivotTable",
      dimensions: [
        { id: "g2-d1", field: "region", alias: "Region", encoding: "row" },
        { id: "g2-d2", field: "channel", alias: "Channel", encoding: "row" },
        {
          id: "g2-d3",
          field: "event_date",
          alias: "Quarter",
          encoding: "column",
          aggregate: { func: "toQuarter" },
        },
      ],
      measures: [
        {
          id: "g2-m1",
          field: "revenue_usd",
          alias: "Revenue",
          aggregate: { func: "sum" },
        },
        {
          id: "g2-m2",
          field: "clicks",
          alias: "Clicks",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "stacked-area",
    title: "Stacked Area · Regional Growth",
    subtitle: "VChart Canvas · Temporal trend + color series",
    dsl: {
      connectorId: "gallery",
      chartType: "area",
      dimensions: [
        {
          id: "g3-d1",
          field: "event_date",
          alias: "Month",
          encoding: "xAxis",
          aggregate: { func: "toMonth" },
        },
        { id: "g3-d2", field: "region", alias: "Region", encoding: "color" },
      ],
      measures: [
        {
          id: "g3-m1",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "yAxis",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "scatter",
    title: "Scatter · Impressions vs Revenue (Size = Clicks)",
    subtitle: "VChart Canvas · 4-channel bi-variate correlation",
    dsl: {
      connectorId: "gallery",
      chartType: "scatter",
      dimensions: [
        { id: "g4-d1", field: "channel", alias: "Channel", encoding: "color" },
        {
          id: "g4-d2",
          field: "event_date",
          alias: "Month",
          encoding: "detail",
          aggregate: { func: "toMonth" },
        },
      ],
      measures: [
        {
          id: "g4-m1",
          field: "impressions",
          alias: "Impressions",
          encoding: "xAxis",
          aggregate: { func: "sum" },
        },
        {
          id: "g4-m2",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "yAxis",
          aggregate: { func: "sum" },
        },
        {
          id: "g4-m3",
          field: "clicks",
          alias: "Clicks",
          encoding: "size",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "donut",
    title: "Donut · Revenue Share by Channel",
    subtitle: "VChart Canvas · Polar angle encoding",
    dsl: {
      connectorId: "gallery",
      chartType: "donut",
      dimensions: [
        { id: "g5-d1", field: "channel", alias: "Channel", encoding: "color" },
      ],
      measures: [
        {
          id: "g5-m1",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "angle",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
  {
    id: "heatmap",
    title: "Heatmap · Region × Month Revenue",
    subtitle: "VChart Canvas · Matrix intensity encoding",
    dsl: {
      connectorId: "gallery",
      chartType: "heatmap",
      dimensions: [
        {
          id: "g6-d1",
          field: "event_date",
          alias: "Month",
          encoding: "xAxis",
          aggregate: { func: "toMonth" },
        },
        { id: "g6-d2", field: "region", alias: "Region", encoding: "yAxis" },
      ],
      measures: [
        {
          id: "g6-m1",
          field: "revenue_usd",
          alias: "Revenue (USD)",
          encoding: "color",
          aggregate: { func: "sum" },
        },
      ],
      theme: "light",
      locale: "en-US",
      version: 0,
    },
  },
];

export const VALID_CHAT_VBI_JSON = JSON.stringify(
  {
    connectorId: "rill-ai-chat",
    chartType: "bar",
    dimensions: [
      { id: "chat-d1", field: "channel", alias: "Channel", encoding: "yAxis" },
      { id: "chat-d2", field: "region", alias: "Region", encoding: "color" },
    ],
    measures: [
      {
        id: "chat-m1",
        field: "revenue_usd",
        alias: "Revenue (USD)",
        encoding: "xAxis",
        aggregate: { func: "sum" },
      },
    ],
    whereFilter: {
      id: "root",
      op: "and",
      conditions: [
        {
          id: "chat-wf1",
          field: "region",
          op: "in",
          value: ["North America", "Europe"],
        },
      ],
    },
    theme: "light",
    locale: "en-US",
    version: 0,
  },
  null,
  2,
);

export const INVALID_CHAT_VBI_JSON = JSON.stringify(
  {
    connectorId: "rill-ai-chat",
    chartType: "hallucinated_3d_chart",
    dimensions: "region",
    measures: [],
    theme: "light",
    locale: "en-US",
    version: 0,
  },
  null,
  2,
);
