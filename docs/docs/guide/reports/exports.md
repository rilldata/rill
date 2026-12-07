---
title: "Exports & Scheduled Reports"
description: Downloading and exporting data from Rill
sidebar_label: "Exports & Scheduled Reports"
sidebar_position: 38
---


Rill provides the ability to export data from multiple locations - leaderboards, Time Dimension detail, and Pivot Tables (_coming soon_). In addition to direct downloads, you can also set up recurring reports to your inbox. Scheduled Reports allow you to effortlessly generate and manage email reports for any exportable content within your Rill Cloud dashboard. 

- [Exporting from Rill](#exporting-from-rill)
- [How to Schedule an Email Report](#how-to-schedule-an-email-report)
- [Managing Scheduled Reports](#managing-scheduled-reports)

<div style={{ 
  position: "relative", 
  width: "100%", 
  paddingTop: "56.25%", 
  borderRadius: "15px",  /* Softer corners */
  boxShadow: "0px 4px 15px rgba(0, 0, 0, 0.2)"  /* Shadow effect */
}}>
  <iframe credentialless="true"
    src="https://www.youtube.com/embed/yNfQ505Fnsg?si=-BvtTwHE7hpSMIPT"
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

## Exporting from Rill

There are several places to export your data from Rill. In each case, you will see options for exporting to CSV, XLSX, or Parquet formats.

Exports are available from:

- Leaderboards: expand a leaderboard in Explore and select Export on the top right
- Time Dimension Detail: after choosing a comparison, select Export on the time series chart
- Pivot Tables: select Export above the pivot table. The file holds every combination of the row dimensions, whether or not those rows are expanded in the table. Excel files keep the pivot's conditional formatting (heatmaps, data bars and rules) as Excel conditional formatting. Rules follow the values in the file. Heatmaps and data bars keep the range of the exported values: if you change a value to one outside that range, that cell gets the color or bar at the end of the range, and the other cells keep theirs. Excel data bars only grow for positive values, so zero and negative values get a short bar of the same length, where the dashboard sizes a negative value's bar by its absolute value. A very wide pivot with several measures may not keep all of its formatting: an Excel file holds at most 100,000 formatted cell ranges, and each heatmap, data bar or rule takes one for every pivoted column of its measure. The file then keeps the formatting that fits, in order, and a line above the table says how many of the formats it kept.

## How to Schedule an Email Report

<div style={{ 
  position: "relative", 
  width: "100%", 
  paddingTop: "56.25%", 
  borderRadius: "15px",  /* Softer corners */
  boxShadow: "0px 4px 15px rgba(0, 0, 0, 0.2)"  /* Shadow effect */
}}>
  <iframe credentialless="true"
    src="https://www.youtube.com/embed/EodttApEOvI?si=w59is3vvrm6hD2Es"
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

Follow these simple steps to schedule an email report:

1. **Navigate to Content:** Expand a dimension table by clicking on the dimension name.
2. **Export Options:** Click on the Export button and select "Create scheduled report..." Filters, comparisons, and sort orders will be preserved for your report.
3. **Configure Report Settings:** Choose a frequency and set a time to receive the output. Choose a report format (CSV/Excel/Parquet) and specify a list of recipients.
4. **Complete and Enjoy:** Click "Done." User-created reports will be delivered directly to your inbox 🎉.


![Scheduled](/img/explore/exports/scheduled.png)

### Attaching the File to Emails

Reports that run as the **Creator** can attach the exported CSV, Excel, or Parquet file to the report email, so recipients don't have to download it. Select **Attach file to emails** when you create or edit the report.

- Files larger than 10 MB are not attached. The email says so and still includes the download link.
- Only emails include the attachment. Slack notifications include the download link.
- Attachments are not available for reports that run as the recipient, or for canvas dashboard (PDF) reports.

### Choosing the Email's Design

If your project has [notification templates](/developers/build/notification-templates), the report dialog has a **Template** field that sets the design, wording and sender name of the report's emails. The project's default template is selected for you. Select **Preview email** to see the email with the report's name and format, and **Send me a test** to get it in your inbox.

## Managing Scheduled Reports

Reports are managed from your home screen. To navigate to the report admin page, select the Home button on the top left and the Reports tab from your homepage.

- **Accessing Reports:** When browsing projects, find related assets for each project, including dashboards, reports, and logs.
- **Permissions:** Viewers can see their own reports, while administrators can view both their own and other users' reports.
- **Report Details:** Click into a report to view schedule details, next run information, recipients, and execution history.
- **Deletion:** To delete a report, click the three-dot menu next to the report name and select "Delete Report."
- **Unsubscribe Option:** Recipients have the option to unsubscribe by clicking the provided link within the report delivery email.
