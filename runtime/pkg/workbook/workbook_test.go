package workbook

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/conditionalformat"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func testPNG(t *testing.T, width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func row(t *testing.T, values ...any) *structpb.ListValue {
	lv, err := structpb.NewList(values)
	require.NoError(t, err)
	return lv
}

// newRequest returns req as Write receives it: its data sheets as Unmarshal decodes them from the body the browser sends,
// and the rest as it is, so requests past Unmarshal's caps on the rest still reach Write's budgets.
func newRequest(t *testing.T, req *runtimev1.CanvasWorkbookExportRequest) *Request {
	t.Helper()
	body, err := protojson.Marshal(&runtimev1.CanvasWorkbookExportRequest{DataSheets: req.DataSheets})
	require.NoError(t, err)
	wb, err := Unmarshal(body)
	require.NoError(t, err)
	rest := proto.Clone(req).(*runtimev1.CanvasWorkbookExportRequest)
	rest.DataSheets = wb.pb.DataSheets
	wb.pb = rest
	return wb
}

func num(v float64) *structpb.Value {
	return structpb.NewNumberValue(v)
}

func geo(x, y, width, height uint32) *runtimev1.WorkbookGeometry {
	return &runtimev1.WorkbookGeometry{XPx: x, YPx: y, WidthPx: width, HeightPx: height}
}

// testRequest covers every block type and column type on one dashboard sheet, with a second sheet for a tab.
func testRequest(t *testing.T) *runtimev1.CanvasWorkbookExportRequest {
	return &runtimev1.CanvasWorkbookExportRequest{
		Canvas: "campaign",
		Meta: &runtimev1.WorkbookMeta{
			Title:          "Campaign report",
			GeneratedAt:    "2026-10-21 18:40 UTC",
			DashboardUrl:   "https://ui.rilldata.com/org/proj/canvas/campaign",
			TimeRangeText:  "Jan 1 – Mar 31, 2026",
			ComparisonText: "Oct 1 – Dec 31, 2025",
			TimeZone:       "UTC",
			FilterLines:    []string{"Brand: Northwind"},
		},
		DataSheets: []*runtimev1.WorkbookDataSheet{
			{
				Id:    "trend",
				Title: "Spend and CPA by week",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "week", DisplayName: "Week ending", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_DATE},
					{Name: "spend", DisplayName: "Client Spend", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: `"$"#,##0.00`},
					{Name: "cpa", DisplayName: "CPA", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: `"$"#,##0.00`},
				},
				Rows: []*structpb.ListValue{
					row(t, "2026-01-04", 71.28, 17.82),
					row(t, "2026-01-11", 17239.29, 4.91),
					row(t, "2026-01-18", nil, 3.02),
				},
			},
			{
				Id:    "lines",
				Title: "Line items",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "line_item", DisplayName: "Line Item", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "impressions", DisplayName: "Impressions", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: "#,##0"},
					{Name: "active", DisplayName: "Active", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_BOOL},
					{Name: "updated", DisplayName: "Updated", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_TIMESTAMP},
				},
				Rows: []*structpb.ListValue{
					row(t, "Display", 43196497, true, "2026-03-31T13:31:01Z"),
					row(t, "Video", "1641148", "false", "2026-03-30T00:00:00"),
				},
				ConditionalFormats: []*runtimev1.WorkbookConditionalFormat{{
					Columns: []string{"impressions"},
					Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_DataBar{DataBar: &runtimev1.ExportDataBar{Color: "#638ec6"}}},
				}},
			},
			{
				Id:      "empty",
				Title:   "Empty",
				Columns: []*runtimev1.WorkbookColumn{{Name: "a", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING}},
			},
			{
				Id:    "kpis-trend",
				Title: "Overall trend",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "time", DisplayName: "Time", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_DATE},
					{Name: "kpi_0", DisplayName: "Impressions", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: "#,##0"},
				},
				Rows: []*structpb.ListValue{
					row(t, "2026-01-01", 10),
					row(t, "2026-01-02", 12),
					row(t, "2026-01-03", 9),
				},
			},
		},
		DashboardSheets: []*runtimev1.WorkbookDashboardSheet{
			{
				Title: "Campaign report",
				Notes: []string{"Tab group: Overview: see the sheet of the same name"},
				Blocks: []*runtimev1.WorkbookBlock{
					{
						Component: "combo", Title: "Spend and CPA by Week", Geometry: geo(0, 0, 600, 300),
						Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
							DataSheetId:    "trend",
							Type:           runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_COMBO,
							CategoryColumn: "week",
							Series: []*runtimev1.WorkbookChartSeries{
								{Column: "spend", Mark: runtimev1.WorkbookSeriesMark_WORKBOOK_SERIES_MARK_BAR},
								{Column: "cpa", Mark: runtimev1.WorkbookSeriesMark_WORKBOOK_SERIES_MARK_LINE, SecondaryAxis: true},
							},
							LegendPosition: "top",
							XAxisTitle:     "Week Ending",
							YAxisTitle:     "Client Spend",
							NumberFormat:   `"$"#,##0`,
						}},
					},
					{
						Component: "pie", Title: "Impressions by line item", Geometry: geo(620, 0, 400, 300),
						Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
							DataSheetId:    "lines",
							Type:           runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_PIE,
							CategoryColumn: "line_item",
							Series:         []*runtimev1.WorkbookChartSeries{{Column: "impressions"}},
						}},
					},
					{
						Component: "snapshot", Title: "Heatmap", Geometry: geo(0, 320, 400, 200),
						Content: &runtimev1.WorkbookBlock_Image{Image: &runtimev1.WorkbookImageBlock{Png: testPNG(t, 800, 400)}},
					},
					{
						Component: "kpis", Title: "Overall", Geometry: geo(420, 320, 600, 200),
						Content: &runtimev1.WorkbookBlock_Kpi{Kpi: &runtimev1.WorkbookKpiBlock{
							TrendDataSheetId: "kpis-trend",
							Values: []*runtimev1.WorkbookKpiValue{
								{Label: "Impressions", Value: num(44837645), NumberFormat: "#,##0", ComparisonLabel: "Previous quarter", ComparisonValue: num(41200000), Delta: num(3637645), DeltaPercent: num(0.088), TrendColumn: "kpi_0"},
								{Label: "CTR", Value: structpb.NewNullValue(), NumberFormat: "0.00%"},
							},
						}},
					},
					{
						Component: "table", Title: "Line item performance", Geometry: geo(0, 540, 1000, 160),
						Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"lines"}}},
					},
					{
						Component: "md", Geometry: geo(0, 680, 400, 60),
						Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: "Prepared by the analytics team"}},
					},
					{
						Component: "broken", Title: "Funnel", Geometry: geo(420, 680, 400, 60),
						Content: &runtimev1.WorkbookBlock_Note{Note: &runtimev1.WorkbookNoteBlock{Text: "No data"}},
					},
				},
			},
			{Title: "Overview"},
		},
	}
}

func TestWrite(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, testRequest(t))))

	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	require.Equal(t, []string{dashboard, "Overview", "Data - Spend and CPA by week", "Data - Line items", "Data - Empty", "Data - Overall trend"}, f.GetSheetList())

	cell := func(sheet, ref string) string {
		v, err := f.GetCellValue(sheet, ref)
		require.NoError(t, err)
		return v
	}

	t.Run("header", func(t *testing.T) {
		require.Equal(t, "Campaign report", cell(dashboard, "A1"))
		require.Equal(t, "Jan 1 – Mar 31, 2026 vs Oct 1 – Dec 31, 2025 · UTC", cell(dashboard, "A2"))
		require.Equal(t, "Brand: Northwind", cell(dashboard, "A3"))
		require.Equal(t, "Generated 2026-10-21 18:40 UTC", cell(dashboard, "A4"))
		require.Equal(t, "Open in Rill", cell(dashboard, "A5"))
		ok, link, err := f.GetCellHyperLink(dashboard, "A5")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "https://ui.rilldata.com/org/proj/canvas/campaign", link)
		require.Equal(t, "Tab group: Overview: see the sheet of the same name", cell(dashboard, "A6"))
		// The tab's sheet repeats the workbook header with its own title.
		require.Equal(t, "Overview", cell("Overview", "A1"))
		require.Equal(t, "Jan 1 – Mar 31, 2026 vs Oct 1 – Dec 31, 2025 · UTC", cell("Overview", "A2"))
	})

	t.Run("data sheets", func(t *testing.T) {
		const trend = "Data - Spend and CPA by week"
		require.Equal(t, "Week ending", cell(trend, "A1"))
		require.Equal(t, "Client Spend", cell(trend, "B1"))
		require.Equal(t, "2026-01-04", cell(trend, "A2"))
		require.Equal(t, "$71.28", cell(trend, "B2"))
		require.Equal(t, "", cell(trend, "B4"))
		require.Equal(t, "$3.02", cell(trend, "C4"))
		tables, err := f.GetTables(trend)
		require.NoError(t, err)
		require.Len(t, tables, 1)
		require.Equal(t, "Table_Spend_and_CPA_by_week", tables[0].Name)
		require.Equal(t, "A1:C4", tables[0].Range)

		const lines = "Data - Line items"
		require.Equal(t, "43,196,497", cell(lines, "B2"))
		require.Equal(t, "TRUE", cell(lines, "C2"))
		require.Equal(t, "2026-03-31 13:31:01", cell(lines, "D2"))
		// Numbers and booleans sent as strings are still typed.
		require.Equal(t, "1,641,148", cell(lines, "B3"))
		require.Equal(t, "FALSE", cell(lines, "C3"))
		require.Equal(t, "2026-03-30 00:00:00", cell(lines, "D3"))

		// The conditional format covers the column's data rows.
		formats, err := f.GetConditionalFormats(lines)
		require.NoError(t, err)
		require.Len(t, formats["B2:B3"], 1)
		require.Equal(t, "data_bar", formats["B2:B3"][0].Type)
		require.Equal(t, "638EC6", formats["B2:B3"][0].BarColor)
		// The bars run from zero to the largest value in the column, written as numbers.
		require.Equal(t, "0", formats["B2:B3"][0].MinValue)
		require.Equal(t, "4.3196497E+07", formats["B2:B3"][0].MaxValue)

		// A sheet without rows keeps its header but gets no table.
		require.Equal(t, "a", cell("Data - Empty", "A1"))
		tables, err = f.GetTables("Data - Empty")
		require.NoError(t, err)
		require.Empty(t, tables)
	})

	mergedRanges := func() []string {
		merged, err := f.GetMergeCells(dashboard)
		require.NoError(t, err)
		ranges := make([]string, len(merged))
		for i, m := range merged {
			ranges[i] = m.GetStartAxis() + ":" + m.GetEndAxis()
		}
		return ranges
	}

	// The body starts at row 8, after the six header lines and a blank row; 64 px per column and
	// 20 px per row, with every block inset by 10 px.
	t.Run("kpi block", func(t *testing.T) {
		// The 600 px block spans nine columns, so each of its two KPIs gets four.
		require.Equal(t, "Overall", cell(dashboard, "G24"))
		require.Contains(t, mergedRanges(), "G24:O24")
		require.Equal(t, "Impressions", cell(dashboard, "G25"))
		require.Equal(t, "44.8M", cell(dashboard, "G26"))
		require.Contains(t, mergedRanges(), "G26:J26")
		require.Equal(t, "Previous quarter", cell(dashboard, "G27"))
		require.Equal(t, "41.2M", cell(dashboard, "J27"))
		require.Equal(t, "Change", cell(dashboard, "G28"))
		require.Equal(t, "3.6M", cell(dashboard, "J28"))
		require.Equal(t, "% change", cell(dashboard, "G29"))
		require.Equal(t, "8.8%", cell(dashboard, "J29"))
		// The second KPI has no value and no comparison rows.
		require.Equal(t, "CTR", cell(dashboard, "K25"))
		require.Equal(t, "No data", cell(dashboard, "K26"))
		require.Equal(t, "", cell(dashboard, "K27"))
		// The first KPI's sparkline fills the rest of its band below the comparison rows, bound to the trend sheet.
		require.Contains(t, mergedRanges(), "G30:J32")
		sheet := sheetXML(t, buf.Bytes(), "sheet1.xml")
		require.Contains(t, sheet, "<x14:sparkline>")
		require.Contains(t, sheet, "Data - Overall trend&#39;!$B$2:$B$4")
		require.Contains(t, sheet, "<xm:sqref>G30</xm:sqref>")
	})

	t.Run("table preview", func(t *testing.T) {
		// Title, a blank row, then the header: text columns span three grid columns, numbers two.
		require.Equal(t, "Line item performance", cell(dashboard, "A35"))
		require.Equal(t, "", cell(dashboard, "A36"))
		require.Equal(t, "Line Item", cell(dashboard, "A37"))
		require.Equal(t, "Impressions", cell(dashboard, "D37"))
		require.Equal(t, "Updated", cell(dashboard, "H37"))
		require.Equal(t, "Display", cell(dashboard, "A38"))
		require.Equal(t, "43.2M", cell(dashboard, "D38"))
		require.Equal(t, "Video", cell(dashboard, "A39"))
		// The header is filled like a table header and the rows are banded.
		headerStyle, err := f.GetCellStyle(dashboard, "A37")
		require.NoError(t, err)
		header, err := f.GetStyle(headerStyle)
		require.NoError(t, err)
		require.Equal(t, []string{"4472C4"}, header.Fill.Color)
		require.True(t, header.Font.Bold)
		first, err := f.GetCellStyle(dashboard, "A38")
		require.NoError(t, err)
		second, err := f.GetCellStyle(dashboard, "A39")
		require.NoError(t, err)
		require.NotEqual(t, first, second)
		banded, err := f.GetStyle(first)
		require.NoError(t, err)
		require.Equal(t, []string{"D9E1F2"}, banded.Fill.Color)
		// The preview's numbers get the data sheet's conditional format, scaled to the full sheet.
		formats, err := f.GetConditionalFormats(dashboard)
		require.NoError(t, err)
		require.Len(t, formats["D38:D39"], 1)
		require.Equal(t, "data_bar", formats["D38:D39"][0].Type)
		require.Equal(t, "4.3196497E+07", formats["D38:D39"][0].MaxValue)
		require.Equal(t, "Full data: Data - Line items (2 rows)", cell(dashboard, "A40"))
		ok, link, err := f.GetCellHyperLink(dashboard, "A40")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "'Data - Line items'!A1", link)
	})

	t.Run("text and note blocks", func(t *testing.T) {
		require.Equal(t, "Prepared by the analytics team", cell(dashboard, "A42"))
		require.Contains(t, mergedRanges(), "A42:E43")
		require.Equal(t, "Funnel", cell(dashboard, "G42"))
		require.Equal(t, "No data", cell(dashboard, "G43"))
	})

	t.Run("image", func(t *testing.T) {
		pictures, err := f.GetPictures(dashboard, "A24")
		require.NoError(t, err)
		require.Len(t, pictures, 1)
		require.Equal(t, ".png", pictures[0].Extension)
	})

	t.Run("charts", func(t *testing.T) {
		charts := chartParts(t, buf.Bytes())
		require.Len(t, charts, 2)
		// The chart XML uses the default namespace, and the sheet quotes are XML-escaped.
		var combo, pie string
		for _, c := range charts {
			if strings.Contains(c, "<pieChart>") {
				pie = c
			} else {
				combo = c
			}
		}
		require.Contains(t, combo, "<barChart>")
		require.Contains(t, combo, "<lineChart>")
		require.Contains(t, combo, "Data - Spend and CPA by week&#39;!$A$2:$A$4")
		require.Contains(t, combo, "Data - Spend and CPA by week&#39;!$B$2:$B$4")
		require.Contains(t, combo, "Data - Spend and CPA by week&#39;!$C$2:$C$4")
		require.Contains(t, combo, "Data - Spend and CPA by week&#39;!$B$1")
		require.Contains(t, combo, "Spend and CPA by Week")
		require.Contains(t, combo, "Week Ending")
		require.Contains(t, combo, `<legendPos val="t">`)
		// The value axis abbreviates thousands and millions; the category axis follows the date cells.
		require.Contains(t, combo, `formatCode="[&gt;=1000000]&#34;$&#34;#,##0.0,,&#34;M&#34;;[&gt;=1000]&#34;$&#34;#,##0.0,&#34;k&#34;;&#34;$&#34;#,##0"`)
		require.Contains(t, combo, `formatCode="yyyy-mm-dd" sourceLinked="true"`)
		// Two value axes: the line series sits on the secondary axis.
		require.Equal(t, 2, strings.Count(combo, "<valAx>"))
		// The secondary axis shows its own measure in that measure's format (CPA keeps its cents).
		secondaryAxis := combo[strings.LastIndex(combo, "<valAx>"):]
		require.Contains(t, secondaryAxis, `formatCode="[&gt;=1000000]&#34;$&#34;#,##0.0,,&#34;M&#34;;[&gt;=1000]&#34;$&#34;#,##0.0,&#34;k&#34;;&#34;$&#34;#,##0.00"`)

		require.Contains(t, pie, "Data - Line items&#39;!$A$2:$A$3")
		require.Contains(t, pie, "Data - Line items&#39;!$B$2:$B$3")
	})
}

// TestWriteRoundTrip checks that what excelize adds to a dashboard sheet besides its cells survives the sheet being streamed,
// and that excelize reads the file back, saves it and reads it again with all of it:
// the charts and the snapshot keep the anchors the blocks' places give them,
// and the merged ranges, links, conditional formats, picture and sparklines (which the sheet keeps in its extLst) are there.
// Every row keeps the grid's height, too: Excel fits a row without one to its largest font, which would push the blocks below it down.
func TestWriteRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, testRequest(t))))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()
	saved, err := f.WriteToBuffer()
	require.NoError(t, err)
	g, err := excelize.OpenReader(bytes.NewReader(saved.Bytes()))
	require.NoError(t, err)
	defer g.Close()

	const dashboard = "Campaign report"
	for _, tc := range []struct {
		name string
		data []byte
		file *excelize.File
	}{{"written", buf.Bytes(), f}, {"saved again", saved.Bytes(), g}} {
		t.Run(tc.name, func(t *testing.T) {
			// From and to cells (counted from zero) with offsets in EMUs, 9,525 a pixel:
			// the body starts on the eighth row, and the blocks are inset by 10 px.
			drawing := packagePart(t, tc.data, "xl/drawings/drawing1.xml")
			for _, anchor := range []string{
				// The combo chart, 600 by 300 px at the top left of the body, and the pie chart beside it.
				"<xdr:from><xdr:col>0</xdr:col><xdr:colOff>95250</xdr:colOff><xdr:row>7</xdr:row><xdr:rowOff>95250</xdr:rowOff></xdr:from>" +
					"<xdr:to><xdr:col>8</xdr:col><xdr:colOff>514350</xdr:colOff><xdr:row>23</xdr:row><xdr:rowOff>19050</xdr:rowOff></xdr:to>",
				"<xdr:from><xdr:col>9</xdr:col><xdr:colOff>514350</xdr:colOff><xdr:row>7</xdr:row><xdr:rowOff>95250</xdr:rowOff></xdr:from>" +
					"<xdr:to><xdr:col>15</xdr:col><xdr:colOff>304800</xdr:colOff><xdr:row>23</xdr:row><xdr:rowOff>19050</xdr:rowOff></xdr:to>",
				// The snapshot below the combo chart.
				"<xdr:from><xdr:col>0</xdr:col><xdr:colOff>95250</xdr:colOff><xdr:row>23</xdr:row><xdr:rowOff>95250</xdr:rowOff></xdr:from>" +
					"<xdr:to><xdr:col>5</xdr:col><xdr:colOff>523875</xdr:colOff><xdr:row>33</xdr:row><xdr:rowOff>95250</xdr:rowOff></xdr:to>",
			} {
				require.Contains(t, drawing, anchor)
			}
			require.Len(t, chartParts(t, tc.data), 2)
			sheet := packagePart(t, tc.data, "xl/worksheets/sheet1.xml")
			require.Contains(t, sheet, "<x14:sparkline><xm:f>&#39;Data - Overall trend&#39;!$B$2:$B$4</xm:f><xm:sqref>G30</xm:sqref></x14:sparkline>")
			rows := regexp.MustCompile(`<row r="(\d+)"[^>]*>`).FindAllStringSubmatch(sheet, -1)
			require.NotEmpty(t, rows)
			for _, row := range rows {
				height := `ht="15"`
				if row[1] == "1" {
					height = `ht="24"`
				}
				require.Contains(t, row[0], height)
			}

			merged, err := tc.file.GetMergeCells(dashboard)
			require.NoError(t, err)
			require.Len(t, merged, strings.Count(sheetXML(t, buf.Bytes(), "sheet1.xml"), "<mergeCell "))
			require.Contains(t, merged, excelize.MergeCell{"G30:J32", ""})
			for cell, target := range map[string]string{"A5": "https://ui.rilldata.com/org/proj/canvas/campaign", "A40": "'Data - Line items'!A1"} {
				ok, link, err := tc.file.GetCellHyperLink(dashboard, cell)
				require.NoError(t, err)
				require.True(t, ok)
				require.Equal(t, target, link)
			}
			formats, err := tc.file.GetConditionalFormats(dashboard)
			require.NoError(t, err)
			require.Len(t, formats["D38:D39"], 1)
			require.Equal(t, "data_bar", formats["D38:D39"][0].Type)
			pictures, err := tc.file.GetPictures(dashboard, "A24")
			require.NoError(t, err)
			require.Len(t, pictures, 1)
		})
	}
}

// sheetXML returns the XML of one worksheet part of the workbook.
func sheetXML(t *testing.T, data []byte, name string) string {
	return packagePart(t, data, "xl/worksheets/"+name)
}

// packagePart returns one part of the workbook's package.
func packagePart(t *testing.T, data []byte, name string) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	for _, file := range zr.File {
		if file.Name != name {
			continue
		}
		rc, err := file.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		return string(content)
	}
	t.Fatalf("part %q not found", name)
	return ""
}

// chartParts returns the XML of every chart in the workbook.
func chartParts(t *testing.T, data []byte) []string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var charts []string
	for _, file := range zr.File {
		if !strings.HasPrefix(file.Name, "xl/charts/chart") {
			continue
		}
		rc, err := file.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		charts = append(charts, string(content))
	}
	return charts
}

func TestWriteSupportsEveryChartType(t *testing.T) {
	for _, typ := range []runtimev1.WorkbookChartType{
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_COLUMN,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_BAR,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_LINE,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_AREA,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_PIE,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_DOUGHNUT,
		runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_SCATTER,
	} {
		for _, stacked := range []bool{false, true} {
			req := testRequest(t)
			req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
				Component: "chart", Title: typ.String(), Geometry: geo(0, 0, 600, 300),
				Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
					DataSheetId:    "trend",
					Type:           typ,
					CategoryColumn: "week",
					Series:         []*runtimev1.WorkbookChartSeries{{Column: "spend"}, {Column: "cpa"}},
					Stacked:        stacked,
					PercentStacked: stacked,
				}},
			}}
			var buf bytes.Buffer
			require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)), "%s stacked=%v", typ, stacked)
			require.Len(t, chartParts(t, buf.Bytes()), 1)
		}
	}
}

func TestWriteChartOptions(t *testing.T) {
	// A horizontal bar chart keeps the canvas order (first category at the top), and a hidden legend stays hidden.
	req := testRequest(t)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "bars", Title: "Spend by week", Geometry: geo(0, 0, 600, 300),
		Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
			DataSheetId:    "trend",
			Type:           runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_BAR,
			CategoryColumn: "week",
			Series:         []*runtimev1.WorkbookChartSeries{{Column: "spend"}},
			LegendPosition: "none",
		}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	charts := chartParts(t, buf.Bytes())
	require.Len(t, charts, 1)
	require.Contains(t, charts[0], `<orientation val="maxMin">`)
	valAx := charts[0][strings.Index(charts[0], "<valAx>"):]
	require.Contains(t, valAx, `<tickLblPos val="high">`)
	require.NotContains(t, charts[0], "<legend>")
}

func TestWriteTablePreviewLayout(t *testing.T) {
	// A leaderboard with two dimensions previews its data sheets side by side, each within its share of the block,
	// and a sheet that holds only the first rows of its source says so.
	req := testRequest(t)
	req.DataSheets[0].MoreRows = true
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "leaderboard", Title: "Top", Geometry: geo(0, 0, 600, 200),
		Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"lines", "trend"}}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	cell := func(ref string) string {
		v, err := f.GetCellValue(dashboard, ref)
		require.NoError(t, err)
		return v
	}
	// The 600 px block spans nine columns, so each sheet gets four:
	// the label column narrows to two so the first number fits beside it.
	require.Equal(t, "Top", cell("A8"))
	require.Equal(t, "Line Item", cell("A10"))
	require.Equal(t, "Impressions", cell("C10"))
	require.Equal(t, "Display", cell("A11"))
	require.Equal(t, "43.2M", cell("C11"))
	require.Equal(t, "Full data: Data - Line items (2 rows), 2 more columns", cell("A13"))
	require.Equal(t, "Week ending", cell("F10"))
	require.Equal(t, "Client Spend", cell("H10"))
	require.Equal(t, "2026-01-04", cell("F11"))
	require.Equal(t, "Data: Data - Spend and CPA by week (first 3 rows), 1 more column", cell("F14"))
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	var ranges []string
	for _, m := range merged {
		ranges = append(ranges, m.GetStartAxis()+":"+m.GetEndAxis())
	}
	require.Contains(t, ranges, "A10:B10")
	require.Contains(t, ranges, "C10:D10")
	require.Contains(t, ranges, "F10:G10")
	require.Contains(t, ranges, "H10:I10")
}

// TestWriteConditionalFormatCost checks that conditional formats cost their data sheet's cells once, however many formats and previews there are,
// and that the formats repeated on table previews are capped.
func TestWriteConditionalFormatCost(t *testing.T) {
	// scaledRequest adds a data sheet of rows rows with formats color scales over its two number columns,
	// and previews it with tables table blocks on the "Overview" sheet.
	// The scales have no domain, so their ends come from the numbers in their columns.
	scaledRequest := func(t *testing.T, rows, formats, tables int) *runtimev1.CanvasWorkbookExportRequest {
		req := testRequest(t)
		ds := &runtimev1.WorkbookDataSheet{
			Id:    "scaled",
			Title: "Scaled",
			Columns: []*runtimev1.WorkbookColumn{
				{Name: "label", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
				{Name: "up", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				{Name: "down", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
			},
		}
		for i := range rows {
			ds.Rows = append(ds.Rows, row(t, "x", float64(i), float64(-i)))
		}
		for range formats {
			ds.ConditionalFormats = append(ds.ConditionalFormats, &runtimev1.WorkbookConditionalFormat{
				Columns: []string{"up", "down"},
				Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}},
			})
		}
		req.DataSheets = append(req.DataSheets, ds)
		for i := range tables {
			req.DashboardSheets[1].Blocks = append(req.DashboardSheets[1].Blocks, &runtimev1.WorkbookBlock{
				Component: fmt.Sprintf("preview %d", i),
				Geometry:  geo(0, uint32(i)*200, 600, 180),
				Content:   &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"scaled"}}},
			})
		}
		return req
	}

	t.Run("each column is scanned once", func(t *testing.T) {
		// Scanning the columns for every format and preview would take an allocation per number each time:
		// 999 formats × 20,000 numbers × 2 (the data sheet and its preview), about 40 million.
		// Scanning each column once leaves the allocations of writing the sheets, about 1.5 million.
		req := scaledRequest(t, 10_000, conditionalformat.MaxFormats-1, 1)
		wb := newRequest(t, req)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, wb))
		runtime.ReadMemStats(&after)
		require.Less(t, after.Mallocs-before.Mallocs, uint64(8_000_000))

		// The scales span the numbers of both columns, on the data sheet and on the preview.
		scale := `<cfvo type="num" val="-9999"></cfvo><cfvo type="num" val="9999"></cfvo>`
		data := sheetXML(t, buf.Bytes(), "sheet7.xml")
		require.Equal(t, conditionalformat.MaxFormats-1, strings.Count(data, `<conditionalFormatting sqref="B2:B10001 C2:C10001">`))
		require.Equal(t, conditionalformat.MaxFormats-1, strings.Count(data, scale))
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")
		require.Equal(t, conditionalformat.MaxFormats-1, strings.Count(overview, "<conditionalFormatting "))
		require.Equal(t, conditionalformat.MaxFormats-1, strings.Count(overview, scale))
	})

	t.Run("each data sheet's first preview gets its rules before repeats", func(t *testing.T) {
		// Sheet A has 200 scales on a column its narrow previews show and 200 on one they don't.
		// It's previewed five times, by a table and a text block on the first sheet and three tables on "Overview",
		// before sheet B's only preview, of its 300 scales, which comes last.
		req := testRequest(t)
		scales := func(column string, n int) []*runtimev1.WorkbookConditionalFormat {
			var res []*runtimev1.WorkbookConditionalFormat
			for range n {
				res = append(res, &runtimev1.WorkbookConditionalFormat{
					Columns: []string{column},
					Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}},
				})
			}
			return res
		}
		req.DataSheets = append(req.DataSheets,
			&runtimev1.WorkbookDataSheet{
				Id:    "a",
				Title: "A",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "label", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "shown", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
					{Name: "note", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "hidden", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows:               []*structpb.ListValue{row(t, "x", 1, "n", 1), row(t, "y", 2, "n", 2), row(t, "z", 3, "n", 3)},
				ConditionalFormats: append(scales("shown", 200), scales("hidden", 200)...),
			},
			&runtimev1.WorkbookDataSheet{
				Id:    "b",
				Title: "B",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "name", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "value", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows:               []*structpb.ListValue{row(t, "p", 5), row(t, "q", 15), row(t, "r", 25)},
				ConditionalFormats: scales("value", 300),
			},
		)
		// 300 px blocks show a sheet's first two columns.
		table := func(id string, y uint32) *runtimev1.WorkbookBlock {
			return &runtimev1.WorkbookBlock{
				Component: fmt.Sprintf("table %s %d", id, y),
				Geometry:  geo(0, y, 300, 180),
				Content:   &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{id}}},
			}
		}
		req.DashboardSheets[0].Blocks = append(req.DashboardSheets[0].Blocks, table("a", 800), &runtimev1.WorkbookBlock{
			Component: "markdown",
			Geometry:  geo(0, 1000, 300, 180),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Parts: []*runtimev1.WorkbookTextPart{
				{Part: &runtimev1.WorkbookTextPart_DataSheetId{DataSheetId: "a"}},
			}}},
		})
		req.DashboardSheets[1].Blocks = []*runtimev1.WorkbookBlock{table("a", 0), table("a", 200), table("a", 400), table("b", 600)}
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))

		// The first previews of the line items (one data bar), A and B take 501 of the 1,000 rules.
		// A's repeats get the rest in workbook order: the text block's and the first on "Overview" fit, the last two don't.
		require.Equal(t, 1+200+200, strings.Count(sheetXML(t, buf.Bytes(), "sheet1.xml"), "<conditionalFormatting "))
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")
		require.Equal(t, 200+300, strings.Count(overview, "<conditionalFormatting "))
		require.Equal(t, 2, strings.Count(overview, `tooltip="This preview leaves out its conditional formatting`))
		// The data sheets keep all their formats.
		require.Equal(t, 400, strings.Count(sheetXML(t, buf.Bytes(), "sheet7.xml"), "<conditionalFormatting "))
		require.Equal(t, 300, strings.Count(sheetXML(t, buf.Bytes(), "sheet8.xml"), "<conditionalFormatting "))

		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		rows, err := f.GetRows("Overview")
		require.NoError(t, err)
		var links []string
		var aHeader, bHeader int
		for i, r := range rows {
			switch {
			case len(r) == 0:
			case r[0] == "label" && aHeader == 0:
				aHeader = i + 1
			case r[0] == "name":
				bHeader = i + 1
			case strings.Contains(r[0], "Data - "):
				links = append(links, r[0])
			}
		}
		require.Equal(t, []string{
			"Full data: Data - A (3 rows), 2 more columns",
			"Formatting omitted · Full data: Data - A (3 rows), 2 more columns",
			"Formatting omitted · Full data: Data - A (3 rows), 2 more columns",
			"Full data: Data - B (3 rows)",
		}, links)
		// B's preview shows its values with all of its rules, spanning B's numbers, added after those of A's preview above it.
		require.NotZero(t, bHeader)
		require.Equal(t, []string{"p", "", "5"}, rows[bHeader][:3])
		require.Equal(t, []string{"r", "", "25"}, rows[bHeader+2][:3])
		aRange := fmt.Sprintf("C%d:C%d", aHeader+1, aHeader+3)
		bRange := fmt.Sprintf("C%d:C%d", bHeader+1, bHeader+3)
		formats, err := f.GetConditionalFormats("Overview")
		require.NoError(t, err)
		require.Len(t, formats, 2)
		require.Len(t, formats[aRange], 200)
		require.Len(t, formats[bRange], 300)
		require.Equal(t, "5", formats[bRange][0].MinValue)
		require.Equal(t, "25", formats[bRange][0].MaxValue)
		require.Less(t, strings.Index(overview, `sqref="`+aRange+`"`), strings.Index(overview, `sqref="`+bRange+`"`))
	})

	t.Run("narrow previews beyond the cap say so at the start of their links", func(t *testing.T) {
		// A table shows the sheet's 600 formats, then a narrow leaderboard repeats the sheet twice side by side,
		// where each link cell is cut off by the next one.
		req := scaledRequest(t, 3, 600, 0)
		req.DashboardSheets[1].Blocks = []*runtimev1.WorkbookBlock{
			{Component: "table", Geometry: geo(0, 0, 600, 180), Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"scaled"}}}},
			{Component: "leaderboard", Geometry: geo(0, 200, 600, 180), Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"scaled", "scaled"}}}},
		}
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")
		require.Equal(t, 600, strings.Count(overview, "<conditionalFormatting "))
		require.Equal(t, 2, strings.Count(overview, `tooltip="This preview leaves out its conditional formatting: the table previews of a workbook hold at most 1000 conditional formats. The data sheet has all of them."`))

		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		rows, err := f.GetRows("Overview")
		require.NoError(t, err)
		// The leaderboard's previews, each four grid columns wide with a gap column between them, keep their values and links.
		var header int
		for i, r := range rows {
			if len(r) > 5 && r[0] == "label" && r[5] == "label" {
				header = i
			}
		}
		require.NotZero(t, header)
		require.Equal(t, []string{"label", "", "up", "", "", "label", "", "up"}, rows[header][:8])
		require.Equal(t, []string{"x", "", "0", "", "", "x", "", "0"}, rows[header+1][:8])
		require.Equal(t, []string{"x", "", "2", "", "", "x", "", "2"}, rows[header+3][:8])
		link := "Formatting omitted · Full data: Data - Scaled (3 rows), 1 more column"
		require.Equal(t, []string{link, "", "", "", "", link}, rows[header+4][:6])
	})

	t.Run("color scales without numbers cost previews nothing", func(t *testing.T) {
		// A sparse sheet: one cell rule, and as many color scales as the request has room for (998, beside the line items' data bar)
		// over 50 columns without numbers, which have nothing to color. 50 previews show all the columns.
		// Building the scales' ranges for every preview would take 2.5 million ranges, and about 12 million allocations,
		// for rules that are never added; the previews themselves take about half a million.
		req := testRequest(t)
		ds := &runtimev1.WorkbookDataSheet{
			Id:      "sparse",
			Title:   "Sparse",
			Columns: []*runtimev1.WorkbookColumn{{Name: "label", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING}},
			Rows:    []*structpb.ListValue{row(t, "x"), row(t, "y")},
		}
		var empty []string
		for i := range 50 {
			name := fmt.Sprintf("n%d", i)
			ds.Columns = append(ds.Columns, &runtimev1.WorkbookColumn{Name: name, Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER})
			empty = append(empty, name)
		}
		ds.ConditionalFormats = append(ds.ConditionalFormats, &runtimev1.WorkbookConditionalFormat{
			Columns: []string{"label"},
			Format: &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_CellRule{CellRule: &runtimev1.ExportCellRule{
				Operator:  runtimev1.ExportCellRuleOperator_EXPORT_CELL_RULE_OPERATOR_GREATER_THAN,
				FillColor: "#c6efce",
			}}},
		})
		for range conditionalformat.MaxFormats - 2 {
			ds.ConditionalFormats = append(ds.ConditionalFormats, &runtimev1.WorkbookConditionalFormat{
				Columns: empty,
				Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}},
			})
		}
		req.DataSheets = append(req.DataSheets, ds)
		// 6,700 px is 104 grid columns: three for the label and two for each number column.
		req.DashboardSheets[1].Blocks = nil
		for i := range 50 {
			req.DashboardSheets[1].Blocks = append(req.DashboardSheets[1].Blocks, &runtimev1.WorkbookBlock{
				Component: fmt.Sprintf("preview %d", i),
				Geometry:  geo(0, uint32(i)*200, 6700, 180),
				Content:   &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"sparse"}}},
			})
		}
		wb := newRequest(t, req)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, wb))
		runtime.ReadMemStats(&after)
		require.Less(t, after.Mallocs-before.Mallocs, uint64(3_000_000))

		// Every preview shows all the columns and gets the cell rule, and only that.
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")
		require.Equal(t, 50, strings.Count(overview, "<conditionalFormatting "))
		require.Equal(t, 50, strings.Count(overview, `type="expression"`))
		require.NotContains(t, overview, "colorScale")
		data := sheetXML(t, buf.Bytes(), "sheet7.xml")
		require.Equal(t, 1, strings.Count(data, "<conditionalFormatting "))
		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		rows, err := f.GetRows("Overview")
		require.NoError(t, err)
		var headers, links int
		for _, r := range rows {
			switch {
			case len(r) == 0:
			case r[0] == "label":
				headers++
				require.Equal(t, "n49", r[len(r)-1])
			case strings.Contains(r[0], "Data - "):
				links++
				require.Equal(t, "Full data: Data - Sparse (2 rows)", r[0])
			}
		}
		require.Equal(t, 50, headers)
		require.Equal(t, 50, links)
	})

	// planned writes a request with data sheets A (400 color scales on its number column) and B (formats of B's columns
	// x and y, which follow its label), previewed by the given blocks on "Overview",
	// and returns the rules on "Overview" and the preview links there, top to bottom.
	planned := func(t *testing.T, bFormats map[string]int, blocks ...*runtimev1.WorkbookBlock) (int, []string) {
		req := testRequest(t)
		scales := func(column string, n int) []*runtimev1.WorkbookConditionalFormat {
			var res []*runtimev1.WorkbookConditionalFormat
			for range n {
				res = append(res, &runtimev1.WorkbookConditionalFormat{
					Columns: []string{column},
					Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}},
				})
			}
			return res
		}
		req.DataSheets = append(req.DataSheets,
			&runtimev1.WorkbookDataSheet{
				Id:    "a",
				Title: "A",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "name", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "value", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows:               []*structpb.ListValue{row(t, "p", 5), row(t, "q", 15), row(t, "r", 25)},
				ConditionalFormats: scales("value", 400),
			},
			&runtimev1.WorkbookDataSheet{
				Id:    "b",
				Title: "B",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "name", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "x", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
					{Name: "y", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows:               []*structpb.ListValue{row(t, "s", 1, 10), row(t, "t", 2, 20), row(t, "u", 3, 30)},
				Totals:             row(t, "Total", 6, 60),
				ConditionalFormats: append(scales("x", bFormats["x"]), scales("y", bFormats["y"])...),
			},
		)
		req.DashboardSheets[1].Blocks = blocks
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")

		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		rows, err := f.GetRows("Overview")
		require.NoError(t, err)
		var links []string
		for _, r := range rows {
			if len(r) > 0 && strings.Contains(r[0], "Data - ") {
				links = append(links, r[0])
			}
		}
		return strings.Count(overview, "<conditionalFormatting "), links
	}
	// A 300 px table shows a sheet's name and first number column; a 600 px one shows B's three columns.
	table := func(id string, y, width, height uint32) *runtimev1.WorkbookBlock {
		return &runtimev1.WorkbookBlock{
			Component: fmt.Sprintf("table %s %d", id, y),
			Geometry:  geo(0, y, width, height),
			Content:   &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{id}}},
		}
	}

	t.Run("previews whose rules fit the cap all get them", func(t *testing.T) {
		// Two previews of A need 400 rules each. B's preview, last, shows x, so it needs B's 100 rules on x
		// and none of the 200 on y: 900 rules in all.
		rules, links := planned(t, map[string]int{"x": 100, "y": 200},
			table("a", 0, 300, 180), table("a", 200, 300, 180), table("b", 400, 300, 180))
		require.Equal(t, 900, rules)
		require.Equal(t, []string{
			"Full data: Data - A (3 rows)",
			"Full data: Data - A (3 rows)",
			"Full data: Data - B (3 rows), 1 more column",
		}, links)
	})

	t.Run("a data sheet's first preview that needs rules gets them", func(t *testing.T) {
		// B's 300 rules are all on y. Its first preview needs none of them, because it doesn't show y,
		// or because its only row holds the totals. Two previews of A follow, then a preview of B that shows y and its rows.
		for name, c := range map[string]struct {
			first *runtimev1.WorkbookBlock
			link  string
		}{
			"columns":     {table("b", 0, 300, 180), "Full data: Data - B (3 rows), 1 more column"},
			"totals only": {table("b", 0, 600, 80), "Full data: Data - B (3 rows)"},
		} {
			t.Run(name, func(t *testing.T) {
				rules, links := planned(t, map[string]int{"y": 300},
					c.first, table("a", 200, 300, 180), table("a", 400, 300, 180), table("b", 600, 600, 180))
				// The first preview of A and the last of B get their rules; the repeat of A doesn't fit beside them.
				require.Equal(t, 400+300, rules)
				require.Equal(t, []string{
					c.link,
					"Full data: Data - A (3 rows)",
					"Formatting omitted · Full data: Data - A (3 rows)",
					"Full data: Data - B (3 rows)",
				}, links)
			})
		}
	})

	t.Run("a later block keeps the link cell it shares with a preview left without its formats", func(t *testing.T) {
		// Sheet A's 600 color scales fill its first preview. Its repeat doesn't fit beside them,
		// and B's preview, on top of it, writes its own link in the same cell.
		req := testRequest(t)
		scales := func(n int) []*runtimev1.WorkbookConditionalFormat {
			var res []*runtimev1.WorkbookConditionalFormat
			for range n {
				res = append(res, &runtimev1.WorkbookConditionalFormat{
					Columns: []string{"value"},
					Format:  &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}},
				})
			}
			return res
		}
		sheet := func(id, title string, formats int) *runtimev1.WorkbookDataSheet {
			return &runtimev1.WorkbookDataSheet{
				Id:    id,
				Title: title,
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "name", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "value", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows:               []*structpb.ListValue{row(t, "p", 5), row(t, "q", 15), row(t, "r", 25)},
				ConditionalFormats: scales(formats),
			}
		}
		req.DataSheets = append(req.DataSheets, sheet("a", "A", 600), sheet("b", "B", 0))
		table := func(id string, y uint32) *runtimev1.WorkbookBlock {
			return &runtimev1.WorkbookBlock{
				Component: fmt.Sprintf("table %s %d", id, y),
				Geometry:  geo(0, y, 300, 180),
				Content:   &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{id}}},
			}
		}
		req.DashboardSheets[1].Blocks = []*runtimev1.WorkbookBlock{table("a", 0), table("a", 200), table("b", 200)}
		var buf bytes.Buffer
		require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
		overview := sheetXML(t, buf.Bytes(), "sheet2.xml")
		require.Equal(t, 600, strings.Count(overview, "<conditionalFormatting "))

		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		rows, err := f.GetRows("Overview")
		require.NoError(t, err)
		var links []int
		for i, r := range rows {
			if len(r) > 0 && strings.Contains(r[0], "Data - ") {
				links = append(links, i+1)
			}
		}
		require.Len(t, links, 2)
		first, err := excelize.CoordinatesToCellName(1, links[0])
		require.NoError(t, err)
		shared, err := excelize.CoordinatesToCellName(1, links[1])
		require.NoError(t, err)
		for _, c := range []struct{ cell, text, target string }{
			{first, "Full data: Data - A (3 rows)", "'Data - A'!A1"},
			{shared, "Full data: Data - B (3 rows)", "'Data - B'!A1"},
		} {
			v, err := f.GetCellValue("Overview", c.cell)
			require.NoError(t, err)
			require.Equal(t, c.text, v)
			ok, target, err := f.GetCellHyperLink("Overview", c.cell)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, c.target, target)
		}
		require.NotContains(t, overview, "tooltip=")
	})
}

func TestWriteTotalsAndRowFormats(t *testing.T) {
	req := testRequest(t)
	// The line items carry a totals row; a KPIs-like sheet holds a different measure on each row.
	req.DataSheets[1].Totals = row(t, "Total", 44837645, nil, nil)
	// A nested pivot sends the domain of its innermost rows, which the formats use instead of the column's numbers.
	req.DataSheets[1].ConditionalFormats[0].Domain = &runtimev1.WorkbookValueRange{Min: 1000, Max: 50000000}
	req.DataSheets = append(req.DataSheets, &runtimev1.WorkbookDataSheet{
		Id:    "kpis",
		Title: "KPIs",
		Columns: []*runtimev1.WorkbookColumn{
			{Name: "measure", DisplayName: "Measure", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
			{Name: "value", DisplayName: "Value", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
			{Name: "delta_percent", DisplayName: "% change", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: "0.0%"},
		},
		Rows: []*structpb.ListValue{
			row(t, "Spend", 1234.5, 0.25),
			row(t, "CTR", 0.0123, 0.5),
			row(t, "Bids", 98765, nil),
		},
		RowNumberFormats: []string{`"$"#,##0.00`, "0.00%"},
	})
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "table", Title: "Line items", Geometry: geo(0, 0, 1000, 200),
		Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"lines"}}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()
	cell := func(sheet, ref string) string {
		v, err := f.GetCellValue(sheet, ref)
		require.NoError(t, err)
		return v
	}
	bold := func(sheet, ref string) bool {
		id, err := f.GetCellStyle(sheet, ref)
		require.NoError(t, err)
		style, err := f.GetStyle(id)
		require.NoError(t, err)
		return style.Font != nil && style.Font.Bold
	}

	// The totals row sits directly below the table, outside its range, in bold.
	const lines = "Data - Line items"
	tables, err := f.GetTables(lines)
	require.NoError(t, err)
	require.Len(t, tables, 1)
	require.Equal(t, "A1:D3", tables[0].Range)
	require.Equal(t, "Total", cell(lines, "A4"))
	require.Equal(t, "44,837,645", cell(lines, "B4"))
	require.True(t, bold(lines, "A4"))
	require.True(t, bold(lines, "B4"))
	require.False(t, bold(lines, "B3"))

	// The preview shows the totals row first, in bold, and counts only the data rows.
	const dashboard = "Campaign report"
	require.Equal(t, "Line Item", cell(dashboard, "A10"))
	require.Equal(t, "Total", cell(dashboard, "A11"))
	require.Equal(t, "44.8M", cell(dashboard, "D11"))
	require.True(t, bold(dashboard, "A11"))
	require.Equal(t, "Display", cell(dashboard, "A12"))
	require.Equal(t, "Full data: Data - Line items (2 rows)", cell(dashboard, "A14"))

	// Conditional formats leave the totals row out, on the data sheet and in the preview, and use the given domain.
	formats, err := f.GetConditionalFormats(lines)
	require.NoError(t, err)
	require.Len(t, formats["B2:B3"], 1)
	require.Equal(t, "5E+07", formats["B2:B3"][0].MaxValue)
	formats, err = f.GetConditionalFormats(dashboard)
	require.NoError(t, err)
	require.Len(t, formats["D12:D13"], 1)
	require.Equal(t, "5E+07", formats["D12:D13"][0].MaxValue)

	// A row's format applies to number columns without a format of their own; the rest keep theirs.
	const kpis = "Data - KPIs"
	require.Equal(t, "$1,234.50", cell(kpis, "B2"))
	require.Equal(t, "25.0%", cell(kpis, "C2"))
	require.Equal(t, "1.23%", cell(kpis, "B3"))
	require.Equal(t, "50.0%", cell(kpis, "C3"))
	require.Equal(t, "98765", cell(kpis, "B4"))
}

func TestWritePreviewTotalsLastAndTextColumns(t *testing.T) {
	req := testRequest(t)
	// Totals shown after the rows, as a pivot with its totals at the bottom does.
	req.DataSheets[1].Totals = row(t, "Total", 44837645, nil, nil)
	// A nested pivot sends the domain of its innermost rows, which the formats use instead of the column's numbers.
	req.DataSheets[1].ConditionalFormats[0].Domain = &runtimev1.WorkbookValueRange{Min: 1000, Max: 50000000}
	req.DataSheets[1].TotalsLast = true
	// Two text columns before the first number: the label keeps its span rather than narrowing for a text column.
	req.DataSheets = append(req.DataSheets, &runtimev1.WorkbookDataSheet{
		Id:    "places",
		Title: "Places",
		Columns: []*runtimev1.WorkbookColumn{
			{Name: "country", DisplayName: "Country", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
			{Name: "city", DisplayName: "City", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
			{Name: "spend", DisplayName: "Spend", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
		},
		Rows: []*structpb.ListValue{row(t, "United States of America", "San Francisco", 10)},
	})
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{
		{
			Component: "lines", Title: "Line items", Geometry: geo(0, 0, 1000, 200),
			Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"lines"}}},
		},
		{
			// 120 px tall: one row for data after the title, blank row, header and link.
			Component: "short", Title: "Short", Geometry: geo(0, 220, 1000, 120),
			Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"lines"}}},
		},
		{
			Component: "places", Title: "Places", Geometry: geo(0, 360, 300, 120),
			Content: &runtimev1.WorkbookBlock_Table{Table: &runtimev1.WorkbookTableBlock{DataSheetIds: []string{"places"}}},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()
	const dashboard = "Campaign report"
	cell := func(ref string) string {
		v, err := f.GetCellValue(dashboard, ref)
		require.NoError(t, err)
		return v
	}

	// The data rows come first and the totals row after them; banding starts on the first data row.
	require.Equal(t, "Line Item", cell("A10"))
	require.Equal(t, "Display", cell("A11"))
	require.Equal(t, "Video", cell("A12"))
	require.Equal(t, "Total", cell("A13"))
	require.Equal(t, "Full data: Data - Line items (2 rows)", cell("A14"))
	first, err := f.GetCellStyle(dashboard, "A11")
	require.NoError(t, err)
	style, err := f.GetStyle(first)
	require.NoError(t, err)
	require.Equal(t, []string{"D9E1F2"}, style.Fill.Color)

	// A block with room for one row still shows the totals row.
	require.Equal(t, "Short", cell("A19"))
	require.Equal(t, "Total", cell("A22"))
	require.Equal(t, "Full data: Data - Line items (2 rows)", cell("A23"))

	// The 300 px block spans four columns: the country keeps three, so only it fits.
	require.Equal(t, "Country", cell("A28"))
	require.Equal(t, "United States of America", cell("A29"))
	require.Equal(t, "Full data: Data - Places (1 rows), 2 more columns", cell("A30"))
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	var ranges []string
	for _, m := range merged {
		ranges = append(ranges, m.GetStartAxis()+":"+m.GetEndAxis())
	}
	require.Contains(t, ranges, "A28:C28")
}

func TestWriteScatterMarkers(t *testing.T) {
	// Scatter points get an explicit fill: without one, LibreOffice draws no points.
	req := testRequest(t)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "scatter", Title: "Spend vs CPA", Geometry: geo(0, 0, 600, 300),
		Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
			DataSheetId:    "trend",
			Type:           runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_SCATTER,
			CategoryColumn: "spend",
			Series:         []*runtimev1.WorkbookChartSeries{{Column: "cpa"}},
		}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	charts := chartParts(t, buf.Bytes())
	require.Len(t, charts, 1)
	marker := charts[0][strings.Index(charts[0], "<marker>"):strings.Index(charts[0], "</marker>")]
	require.Contains(t, marker, `<a:srgbClr val="4472C4">`)
}

func TestWriteNarrowBlocks(t *testing.T) {
	req := testRequest(t)
	kpi := req.DashboardSheets[0].Blocks[3]
	// Two KPIs in a 300 px block get two columns each, too narrow for "Previous quarter" beside a number.
	kpi.Geometry = geo(0, 0, 300, 200)
	note := req.DashboardSheets[0].Blocks[6]
	note.Title = "Funnel of bids to clicks, by stage"
	note.Geometry = geo(0, 220, 600, 60)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{kpi, note}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	cell := func(ref string) string {
		v, err := f.GetCellValue(dashboard, ref)
		require.NoError(t, err)
		return v
	}
	require.Equal(t, "Impressions", cell("A9"))
	require.Equal(t, "Previous", cell("A11"))
	require.Equal(t, "41.2M", cell("B11"))
	// A note's heading spans the block, not just the first three columns.
	require.Equal(t, "Funnel of bids to clicks, by stage", cell("A19"))
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	var ranges []string
	for _, m := range merged {
		ranges = append(ranges, m.GetStartAxis()+":"+m.GetEndAxis())
	}
	require.Contains(t, ranges, "A19:I19")
}

// TestWriteBlocksOverEachOther checks that a block placed over another one shows what it writes into the other's merged ranges:
// the text and the link go to the range's first cell, as excelize's in-memory sheet put them.
func TestWriteBlocksOverEachOther(t *testing.T) {
	req := testRequest(t)
	note := req.DashboardSheets[0].Blocks[6]
	note.Title = "Funnel of bids to clicks, by stage"
	// The note's title is merged across A40:I40, which covers the table's link in D40.
	note.Geometry = geo(0, 630, 600, 60)
	table := req.DashboardSheets[0].Blocks[4]
	table.Geometry = geo(200, 540, 800, 160)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{note, table}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	var ranges []string
	for _, m := range merged {
		ranges = append(ranges, m.GetStartAxis()+":"+m.GetEndAxis())
	}
	require.Contains(t, ranges, "A40:I40")
	v, err := f.GetCellValue(dashboard, "A40")
	require.NoError(t, err)
	require.Equal(t, "Full data: Data - Line items (2 rows)", v)
	ok, target, err := f.GetCellHyperLink(dashboard, "A40")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "'Data - Line items'!A1", target)
	ok, _, err = f.GetCellHyperLink(dashboard, "D40")
	require.NoError(t, err)
	require.False(t, ok)
}

func TestWriteTextParts(t *testing.T) {
	// A markdown component's text and tables are laid out in reading order within its block,
	// and a table whose rows hold different measures takes each row's number format.
	textPart := func(text string) *runtimev1.WorkbookTextPart {
		return &runtimev1.WorkbookTextPart{Part: &runtimev1.WorkbookTextPart_Text{Text: text}}
	}
	tablePart := func(id string) *runtimev1.WorkbookTextPart {
		return &runtimev1.WorkbookTextPart{Part: &runtimev1.WorkbookTextPart_DataSheetId{DataSheetId: id}}
	}
	req := testRequest(t)
	req.DataSheets = append(req.DataSheets, &runtimev1.WorkbookDataSheet{
		Id:    "scorecard",
		Title: "Scorecard",
		Columns: []*runtimev1.WorkbookColumn{
			{Name: "col_1", DisplayName: "Metric", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
			{Name: "col_2", DisplayName: "Actual", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
			{Name: "col_3", DisplayName: "Progress", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, NumberFormat: "0.0%"},
		},
		Rows: []*structpb.ListValue{
			row(t, "Spend", 1234567.891, 0.833),
			row(t, "Deals", 12, 0.8),
			row(t, "Win rate", 0.25, "n/a"),
		},
		RowNumberFormats: []string{`"$"#,##0.00`, "#,##0", "0.0%"},
	})
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{
		{
			Component: "scorecard", Geometry: geo(0, 0, 600, 300),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Parts: []*runtimev1.WorkbookTextPart{
				textPart("Scorecard\nFiscal year 2026"),
				tablePart("scorecard"),
				textPart("Targets are set per quarter."),
			}}},
		},
		{
			// Shorter than its table's preview.
			Component: "short", Geometry: geo(620, 0, 300, 80),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Parts: []*runtimev1.WorkbookTextPart{tablePart("lines")}}},
		},
		{
			// Cards that sit side by side on the dashboard read as more lines than the component is tall.
			Component: "cards", Geometry: geo(0, 320, 400, 60),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: "Revenue\n$1.1M\nDeals\n140\nWin rate\n30%"}},
		},
		{
			// Beside it, more cards that need more rows still.
			Component: "more-cards", Geometry: geo(840, 320, 400, 60),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: "Spend\n$40K\nClicks\n9.1K\nCPC\n$4.40\nCTR\n1.2%"}},
		},
		{
			Component: "styles-only", Geometry: geo(420, 320, 400, 100),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{}},
		},
		{
			Component: "below", Title: "Below", Geometry: geo(0, 400, 400, 60),
			Content: &runtimev1.WorkbookBlock_Note{Note: &runtimev1.WorkbookNoteBlock{Text: "No data"}},
		},
		{
			// More lines than the 500 rows the cap on a block's side would give.
			Component: "long", Geometry: geo(0, 480, 400, 60),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: strings.Repeat("Line\n", 519) + "Last line"}},
		},
		{
			Component: "after", Title: "After", Geometry: geo(0, 560, 400, 60),
			Content: &runtimev1.WorkbookBlock_Note{Note: &runtimev1.WorkbookNoteBlock{Text: "No data"}},
		},
		{
			// More text than a cell holds.
			Component: "huge", Geometry: geo(0, 640, 400, 60),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: strings.Repeat("Line\n", 7000)}},
		},
		{
			Component: "end", Title: "End", Geometry: geo(0, 720, 400, 60),
			Content: &runtimev1.WorkbookBlock_Note{Note: &runtimev1.WorkbookNoteBlock{Text: "No data"}},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	cell := func(sheet, ref string) string {
		v, err := f.GetCellValue(sheet, ref)
		require.NoError(t, err)
		return v
	}
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	var ranges []string
	for _, m := range merged {
		ranges = append(ranges, m.GetStartAxis()+":"+m.GetEndAxis())
	}

	// The 600 by 300 px block spans nine columns and fourteen rows from row 8.
	// The text above the table takes a row per line.
	require.Equal(t, "Scorecard\nFiscal year 2026", cell(dashboard, "A8"))
	require.Contains(t, ranges, "A8:I9")
	// The table takes its header, its three rows and the link, with compact numbers in each row's format.
	require.Equal(t, "Metric", cell(dashboard, "A10"))
	require.Equal(t, "Actual", cell(dashboard, "D10"))
	require.Equal(t, "Progress", cell(dashboard, "F10"))
	require.Equal(t, "Spend", cell(dashboard, "A11"))
	require.Equal(t, "$1.2M", cell(dashboard, "D11"))
	require.Equal(t, "83.3%", cell(dashboard, "F11"))
	require.Equal(t, "25.0%", cell(dashboard, "D13"))
	// Text in a number column stays text.
	require.Equal(t, "n/a", cell(dashboard, "F13"))
	require.Equal(t, "Full data: Data - Scorecard (3 rows)", cell(dashboard, "A14"))
	ok, link, err := f.GetCellHyperLink(dashboard, "A14")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "'Data - Scorecard'!A1", link)
	// A blank row, then the text below the table fills the rest of the block.
	require.Equal(t, "", cell(dashboard, "A15"))
	require.Equal(t, "Targets are set per quarter.", cell(dashboard, "A16"))
	require.Contains(t, ranges, "A16:I21")

	// A text block grows to fit its content instead of cutting it off, and pushes the blocks below it down.
	// The 80 px block has three rows where its table's preview needs four, so the blocks below start a row later.
	require.Equal(t, "Line Item", cell(dashboard, "J8"))
	require.Equal(t, "Display", cell(dashboard, "J9"))
	require.Equal(t, "43.2M", cell(dashboard, "L9"))
	require.Equal(t, "Video", cell(dashboard, "J10"))
	require.Equal(t, "Full data: Data - Line items (2 rows), 2 more columns", cell(dashboard, "J11"))
	// The 60 px blocks have two rows each, for six and eight lines. They grow four and six rows,
	// and the block 80 px below their tops moves by the larger growth, so it starts six more rows later.
	require.Equal(t, "Revenue\n$1.1M\nDeals\n140\nWin rate\n30%", cell(dashboard, "A25"))
	require.Contains(t, ranges, "A25:E30")
	require.Equal(t, "Spend\n$40K\nClicks\n9.1K\nCPC\n$4.40\nCTR\n1.2%", cell(dashboard, "N25"))
	require.Contains(t, ranges, "N25:R32")
	require.Equal(t, "Below", cell(dashboard, "A35"))
	// A long text keeps every one of its 520 rows, and the block below it starts after the last of them.
	// It has more line feeds than a cell shows, so it fills cells of 254 lines, one below the other.
	require.Contains(t, ranges, "A39:E292")
	require.Contains(t, ranges, "A293:E546")
	require.Equal(t, strings.Repeat("Line\n", 11)+"Last line", cell(dashboard, "A547"))
	require.Contains(t, ranges, "A547:E558")
	require.Equal(t, "After", cell(dashboard, "A561"))
	// A text longer still fills more such cells and moves the blocks below it as far.
	require.Equal(t, strings.Repeat("Line\n", 253)+"Line", cell(dashboard, "A565"))
	require.Contains(t, ranges, "A565:E818")
	require.Equal(t, strings.Repeat("Line\n", 253)+"Line", cell(dashboard, "A819"))
	require.Equal(t, strings.Repeat("Line\n", 142), cell(dashboard, "A7423"))
	require.Contains(t, ranges, "A7423:E7565")
	require.Equal(t, "End", cell(dashboard, "A7568"))

	// A block without text or tables leaves its cells alone instead of merging them into one empty cell.
	require.Equal(t, "", cell(dashboard, "G25"))
	for _, r := range ranges {
		require.False(t, strings.HasPrefix(r, "G25:"), "unexpected merge %s", r)
	}

	const data = "Data - Scorecard"
	require.Equal(t, "$1,234,567.89", cell(data, "B2"))
	require.Equal(t, "12", cell(data, "B3"))
	require.Equal(t, "25.0%", cell(data, "B4"))
	require.Equal(t, "83.3%", cell(data, "C2"))
	require.Equal(t, "n/a", cell(data, "C4"))
}

func TestCellTexts(t *testing.T) {
	long := strings.Repeat("x", excelize.TotalCellChars)
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"fits", "a\nb", []string{"a\nb"}},
		{"line feeds", strings.Repeat("a\n", 300), []string{strings.Repeat("a\n", 253) + "a", strings.Repeat("a\n", 46)}},
		{"characters", long[:20_000] + "\n" + long[:20_000], []string{long[:20_000], long[:20_000]}},
		{"long line", "a\n" + long + "yz\nb", []string{"a", long, "yz\nb"}},
		// A character outside the Basic Multilingual Plane takes two UTF-16 units and is never split.
		{"surrogate pair", long[1:] + "😀", []string{long[1:], "😀"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, cellTexts(tt.text))
		})
	}
}

func TestWriteLongCanvas(t *testing.T) {
	// Blocks far down a long canvas keep their own position instead of piling up at a cap.
	req := testRequest(t)
	var blocks []*runtimev1.WorkbookBlock
	for i := range 30 {
		blocks = append(blocks, &runtimev1.WorkbookBlock{
			Component: fmt.Sprintf("markdown-%d", i),
			Geometry:  geo(0, uint32(i*450), 600, 440),
			Content:   &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: fmt.Sprintf("Row %d", i+1)}},
		})
	}
	req.DashboardSheets[0].Blocks = blocks
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	rows, err := f.GetRows("Campaign report")
	require.NoError(t, err)
	found := map[string]int{}
	for i, r := range rows {
		for _, v := range r {
			if strings.HasPrefix(v, "Row ") {
				found[v] = i
			}
		}
	}
	require.Len(t, found, 30)
	// 450 px between blocks is 22.5 grid rows of 20 px.
	require.InDelta(t, 29*450/20, found["Row 30"]-found["Row 1"], 1)
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(req *runtimev1.CanvasWorkbookExportRequest)
		want   string
	}{
		{
			name:   "no dashboard sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) { req.DashboardSheets = nil },
			want:   "at least one dashboard sheet",
		},
		{
			name: "block beyond the sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[0].Geometry.YPx = maxBlockYPx + 1
			},
			want: "beyond the edge of the sheet",
		},
		{
			name: "conditional format of an unknown column",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[1].ConditionalFormats[0].Columns = []string{"clicks"}
			},
			want: `references unknown column "clicks"`,
		},
		{
			name: "conditional format with a bad color",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[1].ConditionalFormats[0].Format.GetDataBar().Color = "blue"
			},
			want: `color "blue" is not a hex RGB color`,
		},
		{
			name: "conditional format with a domain out of order",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[1].ConditionalFormats[0].Domain = &runtimev1.WorkbookValueRange{Min: 2, Max: 1}
			},
			want: "has an invalid domain",
		},
		{
			name:   "duplicate data sheet id",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) { req.DataSheets[1].Id = "trend" },
			want:   `data sheet id "trend" is used more than once`,
		},
		{
			name: "too many columns",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				ds := req.DataSheets[2]
				for i := 0; i <= MaxColumnsPerSheet; i++ {
					ds.Columns = append(ds.Columns, &runtimev1.WorkbookColumn{Name: strings.Repeat("c", i+2)})
				}
			},
			want: "exceeds the limit of 200",
		},
		{
			name: "too many cells",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				ds := req.DataSheets[2]
				for i := 0; i < 10; i++ {
					ds.Columns = append(ds.Columns, &runtimev1.WorkbookColumn{Name: strings.Repeat("c", i+2)})
				}
				ds.Rows = make([]*structpb.ListValue, MaxCells/len(ds.Columns)+1)
			},
			want: "more than 1000000 cells",
		},
		{
			name: "row wider than the sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[2].Rows = []*structpb.ListValue{row(t, "a", "b")}
			},
			want: "has 2 values but the sheet has 1 columns",
		},
		{
			name: "totals row wider than the sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[2].Totals = row(t, "a", "b")
			},
			want: "the totals row of data sheet \"Empty\" has 2 values",
		},
		{
			name: "more row formats than rows",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DataSheets[2].RowNumberFormats = []string{"0.0%"}
			},
			want: "has 1 row number formats but 0 rows",
		},
		{
			name: "unknown category column",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[0].GetChart().CategoryColumn = "nope"
			},
			want: `unknown category column "nope"`,
		},
		{
			name: "combo series without mark",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[0].GetChart().Series[0].Mark = runtimev1.WorkbookSeriesMark_WORKBOOK_SERIES_MARK_UNSPECIFIED
			},
			want: "series without a mark",
		},
		{
			name: "image is not a png",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[2].GetImage().Png = []byte("GIF89a")
			},
			want: `image "snapshot" is not a PNG`,
		},
		{
			name: "table references unknown sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[4].GetTable().DataSheetIds = []string{"nope"}
			},
			want: `unknown data sheet "nope"`,
		},
		{
			name: "text references unknown sheet",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[5].GetText().Parts = []*runtimev1.WorkbookTextPart{
					{Part: &runtimev1.WorkbookTextPart_DataSheetId{DataSheetId: "nope"}},
				}
			},
			want: `text "md" references unknown data sheet "nope"`,
		},
		{
			name: "kpi trend column unknown",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[3].GetKpi().Values[0].TrendColumn = "nope"
			},
			want: `unknown trend column "nope"`,
		},
		{
			name: "block without size",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[5].Geometry = nil
			},
			want: `block "md" has no size`,
		},
		{
			name: "block without content",
			mutate: func(req *runtimev1.CanvasWorkbookExportRequest) {
				req.DashboardSheets[0].Blocks[5].Content = nil
			},
			want: `block "md" has no content`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := testRequest(t)
			tc.mutate(req)
			err := Write(t.Context(), io.Discard, newRequest(t, req))
			require.Error(t, err)
			require.True(t, IsValidationError(err), "expected a validation error, got %v", err)
			require.Contains(t, err.Error(), tc.want)
		})
	}

	t.Run("a request not decoded by Unmarshal", func(t *testing.T) {
		// Outside the package, the only other Request is an empty one: a programming error, not the client's.
		err := Write(t.Context(), io.Discard, &Request{})
		require.EqualError(t, err, "workbook: the request wasn't decoded by Unmarshal")
		require.False(t, IsValidationError(err))
	})
}

func TestCompactNumberFormat(t *testing.T) {
	require.Equal(t, `[>=1000000]#,##0.0,,"M";[>=1000]#,##0.0,"k";#,##0`, compactNumberFormat("#,##0"))
	require.Equal(t, `[>=1000000]"$"#,##0.0,,"M";[>=1000]"$"#,##0.0,"k";"$"#,##0.00`, compactNumberFormat(`"$"#,##0.00`))
	require.Equal(t, `[>=1000000]#,##0.0,,"M";[>=1000]#,##0.0,"k";General`, compactNumberFormat("General"))
	require.Equal(t, `[>=1000000]#,##0.0,,"M""€";[>=1000]#,##0.0,"k""€";#,##0.00"€"`, compactNumberFormat(`#,##0.00"€"`))
	require.Equal(t, "0.0%", compactNumberFormat("0.0%"))
	require.Equal(t, "yyyy-mm-dd", compactNumberFormat("yyyy-mm-dd"))
	require.Equal(t, "", compactNumberFormat(""))
}

// allocated returns the bytes fn allocates on the heap.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestWriteBudget checks that requests a few kilobytes long can't make a workbook take more memory than its budgets allow:
// a request past a budget is rejected, and what it allocates before it is stays bounded,
// and one within them renders in memory that follows the cells it writes, wherever they are on the sheet.
func TestWriteBudget(t *testing.T) {
	text := func(x, y, width, height uint32, s string) *runtimev1.WorkbookBlock {
		return &runtimev1.WorkbookBlock{
			Component: "text", Geometry: geo(x, y, width, height),
			Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Text: s}},
		}
	}
	chart := func(series int) *runtimev1.WorkbookBlock {
		var ss []*runtimev1.WorkbookChartSeries
		for range series {
			ss = append(ss, &runtimev1.WorkbookChartSeries{Column: "spend"})
		}
		return &runtimev1.WorkbookBlock{
			Component: "chart", Geometry: geo(0, 0, 400, 300),
			Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
				DataSheetId: "trend", Type: runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_LINE, CategoryColumn: "week", Series: ss,
			}},
		}
	}
	// What a request may allocate (TotalAlloc, which counts garbage collected along the way too),
	// about 1.5 times the most it was measured to (with -race, which allocates more, by about 10 MB for even a small sheet), so a regression fails:
	// little when it's rejected before the dashboard sheets are written,
	// and what the sheets take up to their budget when it's rejected once they reach it.
	// The requests that render were rejected while the dashboard sheets were kept in memory, which took about their last row times their last column.
	const (
		mb            = 1 << 20
		rejectedEarly = 3 * mb
	)
	cases := []struct {
		name   string
		blocks func() []*runtimev1.WorkbookBlock
		mutate func(req *runtimev1.CanvasWorkbookExportRequest)
		// The error, or nothing for a request that renders.
		want     string
		maxAlloc uint64
	}{
		{
			name: "a text block past the edge of the sheet",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(maxBlockXPx+1, 0, 100, 100, "a")}
			},
			want:     "beyond the edge of the sheet",
			maxAlloc: rejectedEarly,
		},
		{
			// Every line feed of a text block takes a row.
			name: "a text block taller than a sheet",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 100, 100, strings.Repeat("\n", excelize.TotalRows))}
			},
			want:     "past column 16384 or row 1048576, the edge of an Excel sheet",
			maxAlloc: rejectedEarly,
		},
		{
			name:     "many filter lines",
			mutate:   func(req *runtimev1.CanvasWorkbookExportRequest) { req.Meta.FilterLines = make([]string, 1_000_000) },
			want:     "would have more than 1000000 cells written",
			maxAlloc: 310 * mb, // Measured 206 MB.
		},
		{
			name: "too many blocks",
			blocks: func() []*runtimev1.WorkbookBlock {
				var blocks []*runtimev1.WorkbookBlock
				for range maxBlocks + 1 {
					blocks = append(blocks, text(0, 0, 100, 100, "a"))
				}
				return blocks
			},
			want:     "1001 blocks, which exceeds the limit of 1000",
			maxAlloc: rejectedEarly,
		},
		{
			name: "too many table previews",
			blocks: func() []*runtimev1.WorkbookBlock {
				parts := make([]*runtimev1.WorkbookTextPart, maxTablePreviews+1)
				for i := range parts {
					parts[i] = &runtimev1.WorkbookTextPart{Part: &runtimev1.WorkbookTextPart_DataSheetId{DataSheetId: "lines"}}
				}
				return []*runtimev1.WorkbookBlock{{
					Component: "md", Geometry: geo(0, 0, 400, 100),
					Content: &runtimev1.WorkbookBlock_Text{Text: &runtimev1.WorkbookTextBlock{Parts: parts}},
				}}
			},
			want:     "501 table previews, which exceeds the limit of 500",
			maxAlloc: rejectedEarly,
		},
		{
			name:     "too many series in a chart",
			blocks:   func() []*runtimev1.WorkbookBlock { return []*runtimev1.WorkbookBlock{chart(MaxColumnsPerSheet + 1)} },
			want:     "201 series, which exceeds the limit of 200",
			maxAlloc: rejectedEarly,
		},
		{
			name: "too many series in the charts",
			blocks: func() []*runtimev1.WorkbookBlock {
				var blocks []*runtimev1.WorkbookBlock
				for range maxChartSeries/MaxColumnsPerSheet + 1 {
					blocks = append(blocks, chart(MaxColumnsPerSheet))
				}
				return blocks
			},
			want:     "the charts have more than 10000 series",
			maxAlloc: rejectedEarly,
		},
		{
			// Every row of a wide block spanned about 160 cells.
			name: "line feeds in a wide text block",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 10_000, 100, strings.Repeat("\n", 9_000))}
			},
			maxAlloc: 18 * mb, // Measured 10 MB.
		},
		{
			// Every row spanned the columns to the block's left.
			name: "line feeds in a text block far to the right",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(maxBlockXPx, 0, 100, 100, strings.Repeat("\n", 2_000))}
			},
			maxAlloc: 18 * mb, // Measured 10 MB.
		},
		{
			// Every row above the block was filled up to its column.
			name: "a text block far down",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(maxBlockXPx, maxBlockYPx, 100, 100, "a")}
			},
			maxAlloc: 18 * mb, // Measured 12 MB.
		},
		{
			name: "more rows than a text block could take",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 100, 100, strings.Repeat("\n", 20_000))}
			},
			maxAlloc: 18 * mb, // Measured 11 MB.
		},
		{
			// A long line wraps to the block's width: 8 characters a row in a block one column wide.
			name: "a long line in a narrow text block",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 84, 100, strings.Repeat("a", 100_000))}
			},
			maxAlloc: 18 * mb, // Measured 10 MB.
		},
		{
			name: "more rows than the text blocks could take",
			blocks: func() []*runtimev1.WorkbookBlock {
				var blocks []*runtimev1.WorkbookBlock
				for i := range 3 {
					blocks = append(blocks, text(uint32(i)*200, 0, 100, 100, strings.Repeat("\n", 8_000)))
				}
				return blocks
			},
			maxAlloc: 18 * mb, // Measured 11 MB.
		},
		{
			name: "more text than the text blocks could hold",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 100, 100, strings.Repeat("a", 1<<20)), text(200, 0, 100, 100, "b")}
			},
			maxAlloc: 60 * mb, // Measured 39 MB.
		},
		{
			// KPI values wrap into bands below the block, as many as there are values.
			name: "many KPI values",
			blocks: func() []*runtimev1.WorkbookBlock {
				values := make([]*runtimev1.WorkbookKpiValue, 20_000)
				for i := range values {
					values[i] = &runtimev1.WorkbookKpiValue{}
				}
				return []*runtimev1.WorkbookBlock{{
					Component: "kpis", Geometry: geo(0, 0, 300, 100),
					Content: &runtimev1.WorkbookBlock_Kpi{Kpi: &runtimev1.WorkbookKpiBlock{Values: values}},
				}}
			},
			maxAlloc: 385 * mb, // Measured 254 MB.
		},
		{
			// Blocks placed over each other write the same cells again. Their merged ranges overlap, and only the first is merged.
			name: "text blocks over each other",
			blocks: func() []*runtimev1.WorkbookBlock {
				var blocks []*runtimev1.WorkbookBlock
				for range maxBlocks {
					blocks = append(blocks, text(0, 0, 10_000, 10_000, "a"))
				}
				return blocks
			},
			maxAlloc: 18 * mb, // Measured 12 MB.
		},
		{
			// A wide block's text takes a merged range of a row per line, which counts as a cell each:
			// with its cells and the header's, 990,000 line feeds come within 7,000 cells of the budget.
			name: "line feeds up to the budget",
			blocks: func() []*runtimev1.WorkbookBlock {
				return []*runtimev1.WorkbookBlock{text(0, 0, 10_000, 100, strings.Repeat("\n", 990_000))}
			},
			maxAlloc: 380 * mb, // Measured 252 MB.
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := testRequest(t)
			if tc.blocks != nil {
				req.DashboardSheets[0].Blocks = tc.blocks()
			}
			if tc.mutate != nil {
				tc.mutate(req)
			}
			wb := newRequest(t, req)
			var err error
			alloc := allocated(func() { err = Write(t.Context(), io.Discard, wb) })
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.True(t, IsValidationError(err), "expected a validation error, got %v", err)
				require.Contains(t, err.Error(), tc.want)
			}
			t.Logf("allocated %.1f MB", float64(alloc)/mb)
			require.Less(t, alloc, tc.maxAlloc, "allocated %d MB", alloc/mb)
		})
	}
}

// TestWriteDataSheetAllocation checks that a data sheet small enough for excelize to keep its stream in memory isn't read back:
// selecting the workbook's first sheet reads every sheet, which would decode the sheet from what the stream holds.
func TestWriteDataSheetAllocation(t *testing.T) {
	ds := &runtimev1.WorkbookDataSheet{Id: "numbers", Title: "Numbers"}
	for i := range 10 {
		ds.Columns = append(ds.Columns, &runtimev1.WorkbookColumn{Name: fmt.Sprintf("c%d", i), Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER})
	}
	for r := range 40_000 {
		values := make([]any, len(ds.Columns))
		for i := range values {
			values[i] = float64(r * i)
		}
		ds.Rows = append(ds.Rows, row(t, values...))
	}
	req := testRequest(t)
	req.DataSheets = append(req.DataSheets, ds)
	wb := newRequest(t, req)
	var err error
	alloc := allocated(func() { err = Write(t.Context(), io.Discard, wb) })
	require.NoError(t, err)
	t.Logf("allocated %.1f MB", float64(alloc)/(1<<20))
	// Measured 156 MB; selecting the first sheet once the data sheets were written allocated 770 MB.
	require.Less(t, alloc, uint64(235<<20), "allocated %d MB", alloc>>20)
}

// TestWriteManyMerges checks that every merged range is written, however many a sheet has:
// the stream adds a range to the sheet without comparing it to the others.
func TestWriteManyMerges(t *testing.T) {
	// Every KPI merges its label and its value across its columns: 6,000 KPIs merge 12,000 ranges.
	values := make([]*runtimev1.WorkbookKpiValue, 6_000)
	for i := range values {
		values[i] = &runtimev1.WorkbookKpiValue{Label: fmt.Sprintf("KPI %d", i+1), Value: num(float64(i))}
	}
	req := testRequest(t)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "kpis", Geometry: geo(0, 0, 10_000, 100),
		Content: &runtimev1.WorkbookBlock_Kpi{Kpi: &runtimev1.WorkbookKpiBlock{Values: values}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	const dashboard = "Campaign report"
	merged, err := f.GetMergeCells(dashboard)
	require.NoError(t, err)
	require.Len(t, merged, 12_000)
	// The block is 155 columns wide, which fits 77 KPIs a band of 5 rows: the last KPI is merged too.
	last, err := excelize.CoordinatesToCellName(1+(5_999%77)*2, 8+(5_999/77)*5)
	require.NoError(t, err)
	label, err := f.GetCellValue(dashboard, last)
	require.NoError(t, err)
	require.Equal(t, "KPI 6000", label)
}

// TestWriteManySparklines checks that every KPI with a trend gets a sparkline, however many there are:
// a sheet's sparklines are added in one call, since excelize adds sparklines by re-encoding the sheet's earlier ones.
func TestWriteManySparklines(t *testing.T) {
	values := make([]*runtimev1.WorkbookKpiValue, 250)
	for i := range values {
		values[i] = &runtimev1.WorkbookKpiValue{Label: "Impressions", Value: num(1), TrendColumn: "kpi_0"}
	}
	req := testRequest(t)
	req.DashboardSheets[0].Blocks = []*runtimev1.WorkbookBlock{{
		Component: "kpis", Geometry: geo(0, 0, 1_000, 100),
		Content: &runtimev1.WorkbookBlock_Kpi{Kpi: &runtimev1.WorkbookKpiBlock{TrendDataSheetId: "kpis-trend", Values: values}},
	}}
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	sheet := sheetXML(t, buf.Bytes(), "sheet1.xml")
	require.Equal(t, 250, strings.Count(sheet, "<x14:sparkline>"))
	require.Equal(t, 1, strings.Count(sheet, "<x14:sparklineGroup "))
}

// TestWriteNumberFormatBudget checks that values with number formats past the cap on distinct formats get none,
// rather than a style each: excelize registers a style by looking through the earlier ones.
func TestWriteNumberFormatBudget(t *testing.T) {
	const rows = 3 * maxNumberFormats
	ds := &runtimev1.WorkbookDataSheet{
		Id:      "formats",
		Title:   "Formats",
		Columns: []*runtimev1.WorkbookColumn{{Name: "value", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER}},
	}
	for i := range rows {
		ds.Rows = append(ds.Rows, row(t, float64(i)))
		ds.RowNumberFormats = append(ds.RowNumberFormats, fmt.Sprintf(`0.00" u%d"`, i))
	}
	req := testRequest(t)
	req.DataSheets = append(req.DataSheets, ds)
	var buf bytes.Buffer
	require.NoError(t, Write(t.Context(), &buf, newRequest(t, req)))
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer f.Close()

	styles := map[int]bool{}
	for i := range rows {
		style, err := f.GetCellStyle("Data - Formats", fmt.Sprintf("A%d", i+2))
		require.NoError(t, err)
		styles[style] = true
	}
	require.LessOrEqual(t, len(styles), maxNumberFormats)
	// The first rows keep their formats; the last are left without one.
	first, err := f.GetCellStyle("Data - Formats", "A2")
	require.NoError(t, err)
	style, err := f.GetStyle(first)
	require.NoError(t, err)
	require.NotNil(t, style.CustomNumFmt)
	require.Equal(t, `0.00" u0"`, *style.CustomNumFmt)
	last, err := f.GetCellStyle("Data - Formats", fmt.Sprintf("A%d", rows+1))
	require.NoError(t, err)
	require.Zero(t, last)
}

// TestWriteContext checks that Write stops once its context is done, wherever it is:
// writing the data sheets, the dashboard sheets, or saving the file.
func TestWriteContext(t *testing.T) {
	t.Run("done before Write starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := Write(ctx, io.Discard, newRequest(t, testRequest(t)))
		require.ErrorIs(t, err, context.Canceled)
	})

	// A first run records where Write checks its context; then the deadline passes at the first check of each place.
	counter := &checkContext{Context: t.Context()}
	require.NoError(t, Write(counter, io.Discard, newRequest(t, testRequest(t))))
	for _, place := range []string{"(*writer).writeDataSheet", "(*writer).writeDashboardSheet", "(*writer).reserve", "(*writer).streamDashboardSheet", "ctxWriter.Write"} {
		t.Run(place, func(t *testing.T) {
			n := slices.IndexFunc(counter.checks, func(fn string) bool { return strings.HasSuffix(fn, "workbook."+place) })
			require.GreaterOrEqual(t, n, 0, "Write doesn't check its context in %s", place)
			err := Write(&checkContext{Context: t.Context(), deadline: n + 1}, io.Discard, newRequest(t, testRequest(t)))
			require.ErrorIs(t, err, context.DeadlineExceeded)
		})
	}
}

// checkContext is a context whose deadline passes at a given check of Err (never if deadline is 0),
// and which records the function behind every check, so a test can end Write's context at a chosen place.
type checkContext struct {
	context.Context
	deadline int
	checks   []string
}

func (c *checkContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	c.checks = append(c.checks, runtime.FuncForPC(pc).Name())
	if c.deadline > 0 && len(c.checks) >= c.deadline {
		return context.DeadlineExceeded
	}
	return nil
}

// TestUnmarshal checks that Unmarshal decodes the data rows to about their size in the body,
// stops at the first row or cell past MaxCells, and counts what protojson decodes.
func TestUnmarshal(t *testing.T) {
	const mb = 1 << 20
	list := func(open, item string, n int, close string) []byte {
		var b bytes.Buffer
		b.Grow(len(open) + (len(item)+1)*n + len(close))
		b.WriteString(open)
		for i := range n {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(item)
		}
		b.WriteString(close)
		return b.Bytes()
	}

	rejected := []struct {
		name     string
		body     []byte
		want     string
		maxAlloc uint64
	}{
		{
			// Protojson decoded a body like this to about 80 MB, and one of 64 MB to about 1.4 GB.
			name:     "4 MB of empty rows",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d","rows":[`, "[]", 1_250_000, `]}]}`),
			want:     "the data sheets hold more than 1000000 cells",
			maxAlloc: 1 << 20,
		},
		{
			name:     "64 MB of empty rows",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d","rows":[`, "[]", 64<<20/3, `]}]}`),
			want:     "the data sheets hold more than 1000000 cells",
			maxAlloc: 1 << 20,
		},
		{
			name:     "64 MB of cells",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d","rows":[[`, "0", 32<<20, `]]}]}`),
			want:     "the data sheets hold more than 1000000 cells",
			maxAlloc: 1 << 20,
		},
		{
			name:     "row number formats",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d","rowNumberFormats":[`, `""`, MaxCells+1, `]}]}`),
			want:     "the data sheets have more than 1000000 row number formats",
			maxAlloc: 1 << 20,
		},
		{
			// Protojson holds each of these as a google.protobuf.Value.
			name:     "values outside the rows",
			body:     list(`{"canvas":"c","dashboardSheets":[{"blocks":[{"kpi":{"values":[{"value":[`, "0", maxJSONValues, `]}]}}]}]}`),
			want:     "the request holds more than 500000 values and keys besides its data rows",
			maxAlloc: 1 << 20,
		},
		{
			name:     "data sheets that aren't objects",
			body:     list(`{"canvas":"c","dataSheets":[`, "0", maxJSONValues+1, `]}`),
			want:     "the request holds more than 500000 values and keys besides its data rows",
			maxAlloc: 1 << 20,
		},
		{
			// The decoder keeps the span of every rows key, and a dataRow for every totals key,
			// so repeating them must stop at the cap rather than at the end of the body.
			name:     "64 MB of repeated empty rows",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d",`, `"rows":[]`, 64<<20/10, `}]}`),
			want:     "the request holds more than 500000 values and keys besides its data rows",
			maxAlloc: 32 * mb, // Measured 21.6 MB, against 630 MB before the decoder checked the caps at every key.
		},
		{
			name:     "64 MB of repeated empty totals",
			body:     list(`{"canvas":"c","dataSheets":[{"id":"d",`, `"totals":[]`, 64<<20/12, `}]}`),
			want:     "the request holds more than 500000 values and keys besides its data rows",
			maxAlloc: 32 * mb, // Measured 25.4 MB, against 590 MB.
		},
		{
			name:     "objects",
			body:     list(`{"canvas":"c","dataSheets":[`, "{}", maxJSONObjects+1, `]}`),
			want:     "the request holds more than 100000 objects",
			maxAlloc: 16 * mb, // Measured 10.4 MB.
		},
		{
			name:     "a malformed body",
			body:     []byte(`{"canvas": `),
			want:     "failed to parse request",
			maxAlloc: 1 << 20,
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			alloc := allocated(func() { _, err = Unmarshal(tc.body) })
			require.Error(t, err)
			require.True(t, IsValidationError(err), "expected a validation error, got %v", err)
			require.Contains(t, err.Error(), tc.want)
			t.Logf("allocated %.1f MB", float64(alloc)/mb)
			require.Less(t, alloc, tc.maxAlloc, "allocated %d bytes", alloc)
		})
	}

	t.Run("error positions", func(t *testing.T) {
		// Pretty-printed rows and totals keep their line breaks when they're taken out,
		// so an error after them is reported at the line and column protojson gives.
		body := []byte("{\n  \"dataSheets\": [{\n    \"rows\": [\n      [1, \"a\"],\n      [2, \"b\"]\n    ],\n    \"totals\": [\n      3\n    ]\n  }],\n  \"canvas\": 1\n}\n")
		want := protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &runtimev1.CanvasWorkbookExportRequest{})
		require.Error(t, want)
		require.Contains(t, want.Error(), "line 11:")
		_, err := Unmarshal(body)
		require.EqualError(t, err, "failed to parse request: "+want.Error())

		// An error in the rows, which the decoder finds itself, is reported at the line and column protojson gives too.
		body = []byte("{\n  \"dataSheets\": [{\n    \"rows\": [\n      [1, \"é\", x]\n    ]\n  }]\n}\n")
		want = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &runtimev1.CanvasWorkbookExportRequest{})
		require.ErrorContains(t, want, "syntax error (line 4:16)")
		_, err = Unmarshal(body)
		require.ErrorContains(t, err, "failed to parse request: syntax error (line 4:16)")

		// Each character taken out is blanked with one space, so an error after one on the same line
		// is reported at the column protojson gives, which counts characters.
		body = []byte(`{"dataSheets":[{"rows":[["東京"]],"totals":["é"]}],"canvas":x}`)
		want = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &runtimev1.CanvasWorkbookExportRequest{})
		require.ErrorContains(t, want, "(line 1:")
		_, err = Unmarshal(body)
		require.EqualError(t, err, "failed to parse request: "+want.Error())
	})

	t.Run("strings", func(t *testing.T) {
		// Brackets, commas and colons inside a string, with escaped quotes and backslashes, are text:
		// counted, this one would be past the cap on objects.
		title := strings.Repeat(`[{,:"\`, maxJSONObjects+1)
		body, err := protojson.Marshal(&runtimev1.CanvasWorkbookExportRequest{Canvas: "c", Meta: &runtimev1.WorkbookMeta{Title: title}})
		require.NoError(t, err)
		req, err := Unmarshal(body)
		require.NoError(t, err)
		require.Equal(t, title, req.Title())
	})

	// The largest data sheets validate accepts, in rows of one cell and of ten.
	// Protojson decoded them to about 150 MB and 100 MB.
	largest := []struct {
		name     string
		columns  int
		row      string
		maxAlloc uint64
	}{
		// Measured 12.5 MB for an 11.4 MB body.
		{name: "the largest request, in rows of one cell", columns: 1, row: "[12345.678]", maxAlloc: 19 * mb},
		// Measured 10.6 MB for an 8.8 MB body.
		{name: "the largest request, in rows of ten cells", columns: 10, row: `["Some dimension value",12345.678,0.123,987654,"2026-01-01T00:00:00Z",1.5,2.5,3.5,4.5,null]`, maxAlloc: 16 * mb},
	}
	for _, tc := range largest {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			b.WriteString(`{"canvas":"c","dataSheets":[`)
			sheets := 10
			for s := range sheets {
				if s > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"id":"s%d","title":"Sheet %d","columns":[`, s, s)
				for c := range tc.columns {
					if c > 0 {
						b.WriteString(",")
					}
					fmt.Fprintf(&b, `{"name":"c%d"}`, c)
				}
				b.WriteString(`],"rows":`)
				b.Write(list("[", tc.row, MaxCells/sheets/tc.columns, "]"))
				b.WriteString("}")
			}
			b.WriteString("]}")
			size := b.Len()
			var req *Request
			var err error
			alloc := allocated(func() { req, err = Unmarshal(b.Bytes()) })
			require.NoError(t, err)
			t.Logf("body %.1f MB, allocated %.1f MB", float64(size)/mb, float64(alloc)/mb)
			require.Less(t, alloc, tc.maxAlloc, "allocated %d MB", alloc/mb)
			require.Len(t, req.dataSheets, sheets)
			last := req.dataSheets[sheets-1]
			require.Len(t, last.Rows, MaxCells/sheets/tc.columns)
			require.Equal(t, 12345.678, last.row(len(last.Rows)-1).cells(nil, tc.columns/10+1)[tc.columns/10].number)
		})
	}
}
