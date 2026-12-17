---
title: "Pivot and Flat Tables"
description: Pivot
sidebar_label: "Pivot and Flat Tables"
sidebar_position: 30
---


Rill's multi-dimensional pivot provides lightning-fast, Excel-style pivot tables across multiple dimensions, time granularities, and metrics. The interface allows users to drag and drop any combination of fields for quick comparison and report generation. While the Explore view is great for data discovery, the Pivot view serves other use cases like:

- Regular reporting: Monthly financial reports, campaign reporting, client reports
- Time analysis: Dimensions by time columns for daily or weekly comparisons 
- Data export: CSV and XLSX downloads, and scheduled reports delivered by email or Slack


<div style={{ 
  position: "relative", 
  width: "100%", 
  paddingTop: "56.25%", 
  borderRadius: "15px",  /* Softer corners */
  boxShadow: "0px 4px 15px rgba(0, 0, 0, 0.2)"  /* Shadow effect */
}}>
  <iframe credentialless="true"
    src="https://www.youtube.com/embed/mx6o2aAdlEc?si=PAKPa31r-k5pdW8l"
    frameBorder="0"
    allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share"
    allowFullScreen
    style={{
      position: "absolute",
      top: 0,
      left: 0,
      width: "100%",
      height: "100%",
      borderRadius: "10px", 
    }}
  ></iframe>
</div>
<br/>

Prefer video? Check out our [YouTube playlist](https://www.youtube.com/watch?v=wTP46eOzoCk&list=PL_ZoDsg2yFKgi7ud_fOOD33AH8ONWQS7I&index=1) for a quick start!


## Using Rill's Pivot View

Pivots can be split by time, measures, and dimensions. You can drag and drop any of these options to rows and columns to create your pivot table (and can drag between columns/rows as well). Dimensions are also searchable in the top left, or select the ```+``` to see the dimension list. As each dimension is added, you can track the kernels on the top left to see which rows have been added to the table. Each column dimension will also be visualized in the pivot. Like Time Dimension Detail, the same filter bar can be used to filter the pivot table overall. 

![Pivot Overview](/img/explore/pivot/pivot-overview.png)

### Pills

Click a time or measure pill in **Rows** or **Columns** to change it. A time pill sets its grain, and in **Columns** the order of the time columns. A measure pill sets its conditional formatting, and in **Pivot** mode moves all measures to the other zone. Drag a pill to move or reorder it, and select its **×** to remove it.

Settings for the whole table are in the toolbar above it: **Pivot** or **Flat**, **Expand**, **Totals**, **Fit** and **Export**.

### Measures on rows

Measures start out as column splits: each measure gets a column under every column value. To read several metrics down the page instead, with time or a dimension across the columns, put the measures on rows. Drag a measure into the **Rows** zone, or click a measure's pill and select **Move all measures to Rows**. Measures are one axis, so moving one measure moves them all.

With measures on rows, every measure is a row of its own and its cells are that measure's totals per column. A monthly trend of several metrics is the simplest case: measures in the rows, `Time month` in the columns, no dimensions.

With row dimensions, the measures come after them, as they come after the column dimensions in the columns: every value of the last row dimension lists the measures below it, without being expanded. Rows of the other row dimensions expand as in the default layout. The totals column shows each row's total of its measure; there is no totals row, since a total across different measures has no meaning. Time comparison adds the Δ and Δ % columns under every column value, and conditional formatting colors each measure's cells by that measure's values.

Shared links keep the layout: measure names in the `rows` URL parameter place the measures on rows (see [URL parameters](/reference/url-syntax/url-parameters)). Exports and scheduled reports keep it too: each exported row has the row dimensions, then a **Measure** column, then one column per column value. In the scheduled report form, measures can be added to the rows as well.

As new dimensions are added to the table, the comparison will be aggregated by default and can be expanded as you navigate the table. Pivot tables can then be scrolled through to quickly navigate the row/column combinations. If a given split does not have any valid data, ```no data``` will be displayed in the cell. Select the window button on the top left of the pivot table to expand the view to full screen.

To open nested rows without expanding each one, select **Expand** above the pivot table, then **Expand all** to open every row dimension, or a row dimension under **Expand to level** to open down to it. Expand reaches the first 10 row dimensions; open deeper ones by hand. Each opened row lists as many values as **Rows** in the same menu (5 when it is All), followed by **Show more** for the rest; values that **Show more** adds start collapsed. Rows open in the order the table shows them, up to 2,000 rows (measure rows included when measures are on rows); the menu says when some stay closed, and you can open them by hand. You can still expand or collapse rows by hand on top of the level you picked; the button then reads **Expand: custom**. **Collapse all** closes every row.

### Totals

Select **Totals** above the pivot table to show a totals row, at the top or the bottom, and a totals column.


![Pivot](/img/explore/pivot/pivot.gif)

### Time Column Order

When time is split into columns, click the time pill in **Columns** and set **Column order** to run them oldest first (the default) or newest first, so a weekly comparison can start from the latest week. Each time pill in **Columns** keeps its own order, so you can run one time column newest first and leave another oldest first. Rows keep their own sort, which you set by clicking a column header.

:::note Downloads
The order applies to the table on screen. CSV and Excel downloads and scheduled reports of the pivot list the time columns oldest first.
:::

## Flat Tables

While Pivot tables are a powerful tool to slice and dice your data into different configurations, sometimes a simple flat table is all you need. Select **Pivot** or **Flat** in the toolbar to swap between pivot and flat tables. Unlike Pivot, which gives you options to add both row and column dimensions, a flat table will only allow you to add columns.

![Flat Table](/img/explore/pivot/flat-table.png)