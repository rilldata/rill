package workbook

import (
	"bytes"
	"cmp"
	"fmt"
	"image/png"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/conditionalformat"
	"github.com/xuri/excelize/v2"
	"google.golang.org/protobuf/types/known/structpb"
)

// The dashboard sheets use a uniform grid of cells that the pixel geometry of the canvas maps onto.
// With the default font, a column of 8.43 characters is 64 px wide and a row of 15 points is 20 px tall.
const (
	cellWidthPx      = 64
	cellHeightPx     = 20
	gridColWidth     = 8.43
	gridRowHeightPt  = 15
	titleRowHeightPt = 24
	// Blocks are drawn inset from their canvas geometry so neighbours don't touch.
	blockInsetPx = 10
	// A KPI value occupies at least two grid columns (more when the block is wide enough)
	// and five rows: label, value, comparison, change and percent change.
	kpiMinCols = 2
	kpiRows    = 5
	// Rows a KPI's sparkline needs below its value; shorter blocks get no sparkline.
	sparklineMinRows = 3
	sparklineColor   = "#2563EB"
	// Characters of a muted label that fit in one grid column.
	labelCharsPerCol = 9
	// Grid columns a table preview gives a text column and a number column.
	previewTextCols   = 3
	previewNumberCols = 2
	// Characters of wrapping text that fit in one grid column.
	textCharsPerCol = 8
	// Rows a table preview takes besides the table's own: its header and the link to the data sheet.
	previewExtraRows = 2
	// Conditional format rules added to table previews across the workbook (see planPreviewFormats).
	// Every preview repeats its data sheet's formats, and excelize counts the rules already on a sheet to add one,
	// so the cost of the previews' rules grows with the square of their number.
	// The cap is the most formats a request's data sheets hold, so the first preview of every data sheet gets its rules.
	maxPreviewFormats = conditionalformat.MaxFormats
	// The start of the link below a table preview that leaves out its conditional formats.
	previewFormatsOmitted = "Formatting omitted · "
	// Rows of a table that a text block always previews, growing if it must.
	textTableMinRows = 5
	// Line feeds Excel shows in one cell.
	maxCellLineFeeds = 253
)

// writeDashboardSheet writes a dashboard sheet: the header lines, then every block at the cell its geometry maps to.
// The sheet is streamed, so its memory follows the cells written rather than the area they span:
// excelize's in-memory sheet fills every row it holds with cells up to the last one written.
// Its cells are collected as the blocks are written and streamed once they all are, since the stream takes rows in order.
// Charts, pictures, sparklines, conditional formats and links are added to the sheet the usual way before the stream ends,
// which writes them out with the cells.
func (w *writer) writeDashboardSheet(name string, sheet *runtimev1.WorkbookDashboardSheet) error {
	colWidth, rowHeight, customHeight, showGridLines := gridColWidth, float64(gridRowHeightPt), true, false
	if err := w.f.SetSheetProps(name, &excelize.SheetPropsOptions{DefaultColWidth: &colWidth, DefaultRowHeight: &rowHeight, CustomHeight: &customHeight}); err != nil {
		return err
	}
	if err := w.f.SetSheetView(name, 0, &excelize.ViewOptions{ShowGridLines: &showGridLines}); err != nil {
		return err
	}
	sw, err := w.f.NewStreamWriter(name)
	if err != nil {
		return err
	}
	w.sheet = dashboardSheet{sw: sw}

	bodyRow, err := w.writeHeader(name, sheet)
	if err != nil {
		return err
	}

	geometries, err := w.blockGeometries(sheet.Blocks)
	if err != nil {
		return err
	}
	for i, b := range sheet.Blocks {
		// Charts and images write no cells, so reserve doesn't check the context for them.
		if err := w.ctx.Err(); err != nil {
			return err
		}
		g := geometries[i]
		col := g.x/cellWidthPx + 1
		row := bodyRow + g.y/cellHeightPx
		offsetX := g.x % cellWidthPx
		offsetY := g.y % cellHeightPx
		// The block's last cell, so a drawing doesn't reach past the sheet either.
		if err := checkSheetEdge(col+g.width/cellWidthPx, row+g.height/cellHeightPx); err != nil {
			return err
		}
		cell, err := excelize.CoordinatesToCellName(col, row)
		if err != nil {
			return err
		}
		switch c := b.Content.(type) {
		case *runtimev1.WorkbookBlock_Chart:
			err = w.addChart(name, b.Title, c.Chart, cell, g, offsetX, offsetY)
		case *runtimev1.WorkbookBlock_Image:
			err = w.addImage(name, b.Title, c.Image, cell, g, offsetX, offsetY)
		case *runtimev1.WorkbookBlock_Kpi:
			err = w.writeKpi(b, c.Kpi, col, row, g)
		case *runtimev1.WorkbookBlock_Table:
			err = w.writeTablePreview(name, b, c.Table, col, row, g)
		case *runtimev1.WorkbookBlock_Text:
			err = w.writeText(name, b, c.Text, col, row, g)
		case *runtimev1.WorkbookBlock_Note:
			err = w.writeNote(b, c.Note.Text, col, row, g)
		}
		if err != nil {
			return fmt.Errorf("block %q: %w", b.Component, err)
		}
	}
	// One call for all of the sheet's sparklines: excelize adds sparklines by re-encoding the sheet's earlier ones.
	if len(w.sheet.sparklineCells) > 0 {
		if err := w.f.AddSparkline(name, &excelize.SparklineOptions{
			Location:    w.sheet.sparklineCells,
			Range:       w.sheet.sparklineRanges,
			Type:        "line",
			Style:       1,
			SeriesColor: sparklineColor,
			Weight:      1.5,
			EmptyCells:  "gap",
		}); err != nil {
			return err
		}
	}
	return w.streamDashboardSheet()
}

// dashboardSheet is what writing a dashboard sheet collects before the sheet is streamed (see streamDashboardSheet).
type dashboardSheet struct {
	sw    *excelize.StreamWriter
	cells []dashboardCell
	// The ranges merged so far, as spans of columns by row, each row's sorted by column (see mergeCells).
	merged [][]mergedSpan
	// The cells of the KPI sparklines, and the columns of trend data they draw.
	sparklineCells, sparklineRanges []string
}

// dashboardCell is a write to a cell of a dashboard sheet.
// A style of 0 leaves the cell's style as an earlier write set it.
type dashboardCell struct {
	row, col int
	value    any
	style    int
}

// mergedSpan is the part of a merged range in one row: its columns, and the range's first row.
type mergedSpan struct {
	col, toCol, top int
}

// streamDashboardSheet streams the cells collected for the dashboard sheet being written, row by row, and ends the stream.
// A cell written more than once takes its last value, and its last style other than 0.
// A cell that a merged range covers, other than the range's first, keeps only its style,
// as excelize's in-memory sheet left it once the range was merged:
// a value written there before the range was merged is dropped, and one written after it went to the range's first cell (see setCell).
func (w *writer) streamDashboardSheet() error {
	s := &w.sheet
	slices.SortStableFunc(s.cells, func(a, b dashboardCell) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.col, b.col))
	})
	// The values of a row from its first cell to its last: the stream takes a row's cells in one call.
	var values []any
	for i := 0; i < len(s.cells); {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		row, first := s.cells[i].row, s.cells[i].col
		end := i
		for end < len(s.cells) && s.cells[end].row == row {
			end++
		}
		values = slices.Grow(values[:0], s.cells[end-1].col-first+1)[:s.cells[end-1].col-first+1]
		for _, c := range s.cells[i:end] {
			style := c.style
			if prev, ok := values[c.col-first].(excelize.Cell); ok && style == 0 {
				style = prev.StyleID
			}
			value := c.value
			if _, ok := s.mergedOver(c.col, c.row); ok {
				value = nil
			}
			values[c.col-first] = nil
			if value != nil || style != 0 {
				values[c.col-first] = excelize.Cell{StyleID: style, Value: value}
			}
		}
		// Every row gets the grid's height, as the in-memory sheet gave every row it held:
		// Excel fits a row without one to its largest font, which would push the blocks below it down.
		height := float64(gridRowHeightPt)
		if row == 1 {
			height = titleRowHeightPt
		}
		cell, err := excelize.CoordinatesToCellName(first, row)
		if err != nil {
			return err
		}
		if err := s.sw.SetRow(cell, values, excelize.RowOpts{Height: height}); err != nil {
			return err
		}
		// Clear the values written, so the next row starts from nothing without clearing all of its width.
		for _, c := range s.cells[i:end] {
			values[c.col-first] = nil
		}
		i = end
	}
	return s.sw.Flush()
}

// mergedOver returns the span of the merged range that covers the cell at col and row other than as its first cell, if one does.
func (s *dashboardSheet) mergedOver(col, row int) (mergedSpan, bool) {
	if row > len(s.merged) {
		return mergedSpan{}, false
	}
	spans := s.merged[row-1]
	i, _ := slices.BinarySearchFunc(spans, col, func(sp mergedSpan, col int) int { return cmp.Compare(sp.toCol, col) })
	if i < len(spans) && spans[i].col <= col && (spans[i].col != col || spans[i].top != row) {
		return spans[i], true
	}
	return mergedSpan{}, false
}

type geometry struct {
	x, y, width, height int
}

// clampGeometry caps a block's size and insets it, so adjacent blocks keep a visible gap.
// The position is kept as sent (validate bounds it): moving a block would put it on top of another one.
func clampGeometry(g *runtimev1.WorkbookGeometry) geometry {
	return geometry{
		x:      int(g.XPx) + blockInsetPx,
		y:      int(g.YPx) + blockInsetPx,
		width:  max(1, min(int(g.WidthPx), maxBlockSidePx)-2*blockInsetPx),
		height: max(1, min(int(g.HeightPx), maxBlockSidePx)-2*blockInsetPx),
	}
}

// blockGeometries returns the geometry of each block on a dashboard sheet.
// A text block whose content needs more rows than its height gives is made taller, and the blocks below it move down by
// as much: unlike the dashboard's component, a cell can't scroll, so text that doesn't fit would be cut off.
// Content that sits side by side in the component (cards, say) is stacked here, so this is common.
// The block gets every row writeText fills, however many: the cap on a block's side bounds drawings, not rows of text,
// and a block that stopped short of its text would have the blocks below it written over that text.
// A block moves down as far as the bottom of a block above it moved, so text blocks side by side that both grow
// move the blocks below them by the larger growth, not by the sum.
func (w *writer) blockGeometries(blocks []*runtimev1.WorkbookBlock) ([]geometry, error) {
	geometries := make([]geometry, len(blocks))
	grows := make([]int, len(blocks))
	for i, b := range blocks {
		geometries[i] = clampGeometry(b.Geometry)
		if b.GetText() == nil {
			continue
		}
		need := 0
		if b.Title != "" {
			need++
		}
		if b.Subtitle != "" {
			need++
		}
		for _, p := range w.textParts(b.GetText(), max(1, geometries[i].width/cellWidthPx)) {
			need += p.minRows
		}
		// A text past the last row of a sheet would only fail once it's written, so it fails here, before the rest is.
		if need > excelize.TotalRows {
			return nil, sheetEdgeError()
		}
		grows[i] = max(0, need*cellHeightPx-geometries[i].height)
	}
	// Going down the tops, carry the furthest any bottom above has moved.
	// A block whose bottom is above another's top also starts higher, so its own shift is known by then.
	byTop := make([]int, len(blocks))
	for i := range byTop {
		byTop[i] = i
	}
	byBottom := slices.Clone(byTop)
	slices.SortFunc(byTop, func(a, b int) int { return cmp.Compare(geometries[a].y, geometries[b].y) })
	slices.SortFunc(byBottom, func(a, b int) int {
		return cmp.Compare(geometries[a].y+geometries[a].height, geometries[b].y+geometries[b].height)
	})
	shifts := make([]int, len(blocks))
	moved, k := 0, 0
	for _, j := range byTop {
		for ; k < len(byBottom) && geometries[byBottom[k]].y+geometries[byBottom[k]].height <= geometries[j].y; k++ {
			moved = max(moved, shifts[byBottom[k]]+grows[byBottom[k]])
		}
		shifts[j] = moved
	}
	for i := range geometries {
		geometries[i].y += shifts[i]
		geometries[i].height += grows[i]
	}
	return geometries, nil
}

// writeHeader writes the title, period, filters, generation time, link and notes at the top of a dashboard sheet.
// It returns the first row of the body, which follows a blank row.
func (w *writer) writeHeader(name string, sheet *runtimev1.WorkbookDashboardSheet) (int, error) {
	meta := w.req.Meta
	if meta == nil {
		meta = &runtimev1.WorkbookMeta{}
	}
	title := sheet.Title
	if title == "" {
		title = meta.Title
	}
	// The title row is taller (see streamDashboardSheet).
	if err := w.setCell(1, 1, title, w.styles.title); err != nil {
		return 0, err
	}
	row := 2
	if meta.TimeRangeText != "" {
		period := meta.TimeRangeText
		if meta.ComparisonText != "" {
			period += " vs " + meta.ComparisonText
		}
		if meta.TimeZone != "" {
			period += " · " + meta.TimeZone
		}
		if err := w.setCell(1, row, period, w.styles.subtitle); err != nil {
			return 0, err
		}
		row++
	}
	for _, line := range meta.FilterLines {
		if err := w.setCell(1, row, line, w.styles.muted); err != nil {
			return 0, err
		}
		row++
	}
	if meta.GeneratedAt != "" {
		if err := w.setCell(1, row, "Generated "+meta.GeneratedAt, w.styles.muted); err != nil {
			return 0, err
		}
		row++
	}
	if meta.DashboardUrl != "" {
		if err := w.setLink(name, 1, row, "Open in Rill", meta.DashboardUrl, "External"); err != nil {
			return 0, err
		}
		row++
	}
	for _, note := range sheet.Notes {
		if err := w.setCell(1, row, note, w.styles.note); err != nil {
			return 0, err
		}
		row++
	}
	return row + 1, nil
}

func (w *writer) addImage(sheet, title string, img *runtimev1.WorkbookImageBlock, cell string, g geometry, offsetX, offsetY int) error {
	cfg, err := png.DecodeConfig(bytes.NewReader(img.Png))
	if err != nil {
		return err
	}
	// Snapshots are captured at a higher pixel ratio than their CSS size; scale them back to the block's size.
	scaleX, scaleY := 1.0, 1.0
	if cfg.Width > 0 {
		scaleX = float64(g.width) / float64(cfg.Width)
	}
	if cfg.Height > 0 {
		scaleY = float64(g.height) / float64(cfg.Height)
	}
	return w.f.AddPictureFromBytes(sheet, cell, &excelize.Picture{
		Extension: ".png",
		File:      img.Png,
		Format: &excelize.GraphicOptions{
			AltText: title,
			OffsetX: offsetX,
			OffsetY: offsetY,
			ScaleX:  scaleX,
			ScaleY:  scaleY,
		},
	})
}

// writeKpi lays the KPI values out left to right, each over a share of the block's width,
// wrapping to a new band when they don't all fit. Labels and values are merged across the
// KPI's columns so long names and large numbers show in full.
func (w *writer) writeKpi(b *runtimev1.WorkbookBlock, kpi *runtimev1.WorkbookKpiBlock, col, row int, g geometry) error {
	bottom := row + max(1, g.height/cellHeightPx) - 1
	widthCols := max(kpiMinCols, g.width/cellWidthPx)
	used, err := w.writeHeading(b, col, row, widthCols)
	if err != nil {
		return err
	}
	row += used
	perRow := max(1, min(len(kpi.Values), widthCols/kpiMinCols))
	cols := max(kpiMinCols, widthCols/perRow)
	bands := (len(kpi.Values) + perRow - 1) / perRow
	// Rows each band of KPIs gets: the block's remaining height shared between the bands.
	bandRows := max(kpiRows, (bottom-row+1)/max(1, bands))
	for i, v := range kpi.Values {
		c := col + (i%perRow)*cols
		r := row + (i/perRow)*bandRows
		if err := w.setMergedCell(c, r, cols, v.Label, w.styles.muted); err != nil {
			return err
		}
		valueStyle, err := w.styles.kpiValueStyle(compactNumberFormat(v.NumberFormat))
		if err != nil {
			return err
		}
		if err := w.setMergedNumber(c, r+1, cols, v.Value, valueStyle, "No data"); err != nil {
			return err
		}
		next := r + 2
		if isNumber(v.ComparisonValue) || isNumber(v.Delta) || isNumber(v.DeltaPercent) {
			if err := w.writeKpiComparison(v, c, next, cols); err != nil {
				return err
			}
			next += 3
		}
		// The sparkline fills the rest of the band.
		sparkRows := r + bandRows - next
		if kpi.TrendDataSheetId != "" && v.TrendColumn != "" && sparkRows >= sparklineMinRows {
			if err := w.addSparkline(kpi.TrendDataSheetId, v.TrendColumn, c, next, cols, sparkRows); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeKpiComparison writes the comparison value, change and percent change rows of a KPI.
func (w *writer) writeKpiComparison(v *runtimev1.WorkbookKpiValue, col, row, cols int) error {
	numStyle, err := w.styles.kpiNumberStyle(compactNumberFormat(v.NumberFormat))
	if err != nil {
		return err
	}
	pctStyle, err := w.styles.kpiNumberStyle(percentFormat)
	if err != nil {
		return err
	}
	// The labels share the KPI's width with the numbers, which take its last column.
	// A comparison period named at length ("Previous quarter") becomes "Previous" when it wouldn't fit.
	comparisonLabel := v.ComparisonLabel
	if comparisonLabel == "" || utf8.RuneCountInString(comparisonLabel) > (cols-1)*labelCharsPerCol {
		comparisonLabel = "Previous"
	}
	rows := []struct {
		label string
		value *structpb.Value
		style int
	}{
		{comparisonLabel, v.ComparisonValue, numStyle},
		{"Change", v.Delta, numStyle},
		{"% change", v.DeltaPercent, pctStyle},
	}
	for j, line := range rows {
		if err := w.setMergedCell(col, row+j, cols-1, line.label, w.styles.muted); err != nil {
			return err
		}
		if err := w.setNumber(col+cols-1, row+j, line.value, line.style, ""); err != nil {
			return err
		}
	}
	return nil
}

// addSparkline draws a KPI's trend as an Excel sparkline over a merged area of cols by rows cells,
// bound to the column of the trend data sheet that holds its time series.
// The sheet's sparklines are added together once its blocks are written (see writeDashboardSheet).
func (w *writer) addSparkline(trendSheetID, column string, col, row, cols, rows int) error {
	ds := w.dataSheets[trendSheetID]
	index := columnIndex(ds, column)
	if index == 0 || len(ds.Rows) == 0 {
		return nil
	}
	if err := w.mergeCells(gridRange{col: col, row: row, toCol: col + cols - 1, toRow: row + rows - 1}); err != nil {
		return err
	}
	from, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return err
	}
	values, err := columnRange(w.dataSheetNames[trendSheetID], index, len(ds.Rows))
	if err != nil {
		return err
	}
	w.sheet.sparklineCells = append(w.sheet.sparklineCells, from)
	w.sheet.sparklineRanges = append(w.sheet.sparklineRanges, values)
	return nil
}

// writeTablePreview writes the first rows of each of the block's data sheets (one per leaderboard dimension)
// side by side within the block: as many rows as fit its height and, per sheet, as many columns as fit its
// share of the width, each followed by a link to the sheet. Text columns span three grid columns and number
// columns two, numbers are shown compactly, and the header and banded rows match the data sheets' table style.
func (w *writer) writeTablePreview(sheet string, b *runtimev1.WorkbookBlock, t *runtimev1.WorkbookTableBlock, col, row int, g geometry) error {
	l := tablePreviewLayout(b, t, g)
	if _, err := w.writeHeading(b, col, row, l.widthCols); err != nil {
		return err
	}
	for i, id := range t.DataSheetIds {
		if err := w.writePreviewTable(sheet, id, col+i*(l.share+1), row+l.headingRows, l.share, l.rows); err != nil {
			return err
		}
	}
	return nil
}

// tableLayout is the layout of a table block: its width in grid columns, the rows its heading takes,
// and the width and rows given to the preview of each of its data sheets.
type tableLayout struct {
	widthCols, headingRows int
	share, rows            int
}

// tablePreviewLayout lays out a table block of the given geometry.
// writeTablePreview writes the block this way, and planPreviewFormats plans its previews this way.
func tablePreviewLayout(b *runtimev1.WorkbookBlock, t *runtimev1.WorkbookTableBlock, g geometry) tableLayout {
	l := tableLayout{widthCols: max(previewTextCols, g.width/cellWidthPx)}
	// The title and subtitle take a row each (see writeHeading), and a blank row separates them from the table.
	if b.Title != "" {
		l.headingRows++
	}
	if b.Subtitle != "" {
		l.headingRows++
	}
	if l.headingRows > 0 {
		l.headingRows++
	}
	// Rows available for data: the block's height minus the heading, the header row and the link row.
	l.rows = max(1, g.height/cellHeightPx-l.headingRows-previewExtraRows)
	// Every data sheet gets an equal share of the block's width, with a gap column between them.
	n := len(t.DataSheetIds)
	l.share = max(1, (l.widthCols-(n-1))/n)
	return l
}

// writePreviewTable writes the preview of one data sheet at col and row: at most rows rows within width grid columns.
func (w *writer) writePreviewTable(sheet, id string, col, row, width, rows int) error {
	ds := w.dataSheets[id]
	dsName := w.dataSheetNames[id]
	headers := uniqueHeaders(ds.Columns)

	spans := previewColumns(ds, width)
	c := col
	for j, span := range spans {
		if err := w.setMergedCell(c, row, span, headers[j], w.styles.previewHeader); err != nil {
			return err
		}
		c += span
	}
	// The totals row keeps one of the preview's rows, before or after the data rows as the dashboard shows it.
	type line struct {
		values *structpb.ListValue
		// The row's place on the data sheet, which its number format may depend on.
		index    int
		isTotals bool
	}
	var lines []line
	dataRows := ds.Rows[:previewDataRows(ds, rows)]
	if ds.Totals != nil && !ds.TotalsLast {
		lines = append(lines, line{values: ds.Totals, index: len(ds.Rows), isTotals: true})
	}
	for i, r := range dataRows {
		lines = append(lines, line{values: r, index: i})
	}
	if ds.Totals != nil && ds.TotalsLast {
		lines = append(lines, line{values: ds.Totals, index: len(ds.Rows), isTotals: true})
	}
	banded := true
	for i, l := range lines {
		c := col
		for j, span := range spans {
			column := ds.Columns[j]
			value, err := cellValue(column, rowValue(l.values, j))
			if err != nil {
				return err
			}
			format := cellFormat(ds, column, l.index)
			var style int
			if l.isTotals {
				style, err = w.styles.previewTotalsStyle(format)
			} else {
				style, err = w.styles.previewStyle(format, banded)
			}
			if err != nil {
				return err
			}
			if err := w.setMergedCell(c, row+1+i, span, value, style); err != nil {
				return err
			}
			c += span
		}
		if !l.isTotals {
			banded = !banded
		}
	}
	firstDataRow := row + 1
	if ds.Totals != nil && !ds.TotalsLast {
		firstDataRow++
	}
	// Whether the preview gets the rules of the formats on the columns it shows was planned from the same layout
	// before the dashboard sheets were written (see planPreviewFormats).
	// A preview that doesn't match its plan leaves its rules out, which keeps the cap.
	var plan previewPlan
	if w.previewsWritten < len(w.previewPlans) {
		plan = w.previewPlans[w.previewsWritten]
	}
	w.previewsWritten++
	sf := w.sheetFormats(ds)
	rules := previewRules(sf, len(spans), len(dataRows))
	formatted := rules == 0 || (plan.formatted && plan.dataSheetID == id && plan.rules == rules)
	if formatted && rules > 0 {
		if err := w.applyPreviewFormats(sheet, sf, spans, col, firstDataRow, len(dataRows)); err != nil {
			return err
		}
	}

	link := fmt.Sprintf("Full data: %s (%d rows)", dsName, len(ds.Rows))
	if ds.MoreRows {
		link = fmt.Sprintf("Data: %s (first %d rows)", dsName, len(ds.Rows))
	}
	switch hidden := len(ds.Columns) - len(spans); {
	case hidden == 1:
		link += ", 1 more column"
	case hidden > 1:
		link += fmt.Sprintf(", %d more columns", hidden)
	}
	linkRow, target := row+1+len(lines), quoteSheet(dsName)+"!A1"
	if !formatted {
		// The notice starts the link, where a narrow cell doesn't cut it off, and the ScreenTip explains it.
		tip := fmt.Sprintf("This preview leaves out its conditional formatting: the table previews of a workbook hold at most %d conditional formats. The data sheet has all of them.", maxPreviewFormats)
		return w.setLink(sheet, col, linkRow, previewFormatsOmitted+link, target, "Location", excelize.HyperlinkOpts{Tooltip: &tip})
	}
	return w.setLink(sheet, col, linkRow, link, target, "Location")
}

// previewColumns returns the spans of the columns of a data sheet that a preview width grid columns wide shows:
// always the sheet's first ones, so spans[j] is column j's. A column never spans more than the width,
// so the first one always fits and a preview never overlaps its neighbour.
// When a number column follows the first one (the label) and wouldn't fit beside it at full span,
// the label narrows, so a narrow preview still shows a number next to each label.
func previewColumns(ds *runtimev1.WorkbookDataSheet, width int) (spans []int) {
	used := 0
	for j, column := range ds.Columns {
		span := min(previewColumnSpan(column), width)
		if j == 0 && len(ds.Columns) > 1 && previewColumnSpan(ds.Columns[1]) == previewNumberCols {
			if rest := width - previewNumberCols; rest >= 1 && rest < span {
				span = rest
			}
		}
		if used+span > width {
			break
		}
		spans = append(spans, span)
		used += span
	}
	return spans
}

// previewDataRows returns the number of the data sheet's rows that a preview of the given rows shows:
// the totals row, if there is one, keeps one of them.
func previewDataRows(ds *runtimev1.WorkbookDataSheet, rows int) int {
	n := min(len(ds.Rows), rows)
	if ds.Totals != nil {
		n = min(n, max(0, rows-1))
	}
	return n
}

// previewRules returns the rules a preview that shows a data sheet's first columns columns and dataRows of its rows needs.
func previewRules(sf *dataSheetFormats, columns, dataRows int) int {
	if dataRows == 0 {
		return 0
	}
	return sf.previewRules[columns]
}

// previewPlan is whether a table preview gets the rules of its data sheet's formats (see planPreviewFormats).
type previewPlan struct {
	dataSheetID string
	rules       int
	formatted   bool
}

// planPreviewFormats decides, before the dashboard sheets are written, which table previews get their data sheets' formats.
// Every preview repeats its data sheet's formats, so the previews get at most maxPreviewFormats rules between them.
// It lays out every preview in workbook order as the writers do, to find the rules each one needs:
// those of the formats on the columns it shows, if it shows any data rows.
// The first preview of each data sheet that needs rules gets them;
// the data sheets hold at most maxPreviewFormats formats between them, so those always fit.
// Then the other previews get what is left, in workbook order,
// so repeated previews of one sheet can't take the rules of another sheet's first preview.
// A preview gets all of its rules or none, rather than some rules without the ones that take priority over them.
// It fails as writing the sheets would when a block can't be laid out.
func (w *writer) planPreviewFormats() error {
	plan := func(id string, width, rows int) {
		ds := w.dataSheets[id]
		w.previewPlans = append(w.previewPlans, previewPlan{
			dataSheetID: id,
			rules:       previewRules(w.sheetFormats(ds), len(previewColumns(ds, width)), previewDataRows(ds, rows)),
		})
	}
	for _, sheet := range w.req.DashboardSheets {
		geometries, err := w.blockGeometries(sheet.Blocks)
		if err != nil {
			return err
		}
		for i, b := range sheet.Blocks {
			switch c := b.Content.(type) {
			case *runtimev1.WorkbookBlock_Table:
				l := tablePreviewLayout(b, c.Table, geometries[i])
				for _, id := range c.Table.DataSheetIds {
					plan(id, l.share, l.rows)
				}
			case *runtimev1.WorkbookBlock_Text:
				// writeText gives a table part the block's width and at least its minimum rows,
				// which show a data row whenever the sheet has one; more rows add none of the rules.
				cols := max(1, geometries[i].width/cellWidthPx)
				for _, p := range w.textParts(c.Text, cols) {
					if p.dataSheetID != "" {
						plan(p.dataSheetID, cols, p.minRows-p.extraRows)
					}
				}
			}
		}
	}

	// The first preview of each data sheet that needs rules.
	first := make([]bool, len(w.previewPlans))
	seen := make(map[string]bool, len(w.dataSheets))
	for i, p := range w.previewPlans {
		if p.rules > 0 && !seen[p.dataSheetID] {
			seen[p.dataSheetID] = true
			first[i] = true
		}
	}
	used := 0
	for _, firsts := range []bool{true, false} {
		for i, p := range w.previewPlans {
			if p.rules > 0 && first[i] == firsts && used+p.rules <= maxPreviewFormats {
				w.previewPlans[i].formatted = true
				used += p.rules
			}
		}
	}
	return nil
}

// applyPreviewFormats applies a data sheet's conditional formats to its preview, whose data rows start at firstRow.
// The preview shows the sheet's first len(spans) columns, laid out from grid column col with the given spans.
// A merged cell takes the format of its first cell. The ends of the color scales and data bars are those of the full
// data sheet, so the preview's colors match the sheet's.
func (w *writer) applyPreviewFormats(sheet string, sf *dataSheetFormats, spans []int, col, firstRow, rows int) error {
	// The grid column of each data sheet column the preview shows.
	gridCols := make([]int, len(spans))
	for k, span := range spans {
		gridCols[k] = col
		col += span
	}
	for _, f := range sf.formats {
		var ranges []string
		// The format's columns are in order, and the preview shows the first ones of the sheet.
		for _, j := range f.columns {
			if j >= len(gridCols) {
				break
			}
			r, err := cellRange(gridCols[j], firstRow, rows, false)
			if err != nil {
				return err
			}
			ranges = append(ranges, r)
		}
		if err := conditionalformat.Apply(w.f, sheet, ranges, f.domain, f.format); err != nil {
			return err
		}
	}
	return nil
}

func previewColumnSpan(column *runtimev1.WorkbookColumn) int {
	switch column.Type {
	case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER, runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_BOOL:
		return previewNumberCols
	default:
		return previewTextCols
	}
}

// textPart is a part of a text block with the grid rows it takes: a run of text or the preview of a table.
type textPart struct {
	text string
	// The data sheet of a table.
	dataSheetID string
	// Rows of a table's part that don't show the table's rows:
	// the preview's header and link, and a blank row that sets the part below it apart.
	extraRows int
	// A text needs a row per wrapped line. A table needs to show its first rows and can show all of them.
	minRows, maxRows int
}

// textParts returns the parts of a text block that hold content, for a block that is cols grid columns wide.
func (w *writer) textParts(t *runtimev1.WorkbookTextBlock, cols int) []textPart {
	parts := t.Parts
	if len(parts) == 0 {
		parts = []*runtimev1.WorkbookTextPart{{Part: &runtimev1.WorkbookTextPart_Text{Text: t.Text}}}
	}
	var res []textPart
	for _, p := range parts {
		switch {
		case p.GetDataSheetId() != "":
			ds := w.dataSheets[p.GetDataSheetId()]
			rows := max(1, len(ds.Rows))
			if ds.Totals != nil {
				rows++
			}
			extra := previewExtraRows + 1
			res = append(res, textPart{
				dataSheetID: p.GetDataSheetId(),
				extraRows:   extra,
				minRows:     extra + min(rows, textTableMinRows),
				maxRows:     extra + rows,
			})
		case p.GetText() != "":
			// A text longer than a cell holds goes into successive cells, one below the other.
			for _, text := range cellTexts(p.GetText()) {
				lines := 0
				for line := range strings.SplitSeq(text, "\n") {
					lines += max(1, (utf8.RuneCountInString(line)+cols*textCharsPerCol-1)/(cols*textCharsPerCol))
				}
				res = append(res, textPart{text: text, minRows: lines, maxRows: lines})
			}
		}
	}
	// Nothing follows the last part, so a table there needs no blank row below it.
	if n := len(res); n > 0 && res[n-1].dataSheetID != "" {
		res[n-1].extraRows--
		res[n-1].minRows--
		res[n-1].maxRows--
	}
	return res
}

// writeText writes a text block over its area, top to bottom in reading order:
// each run of text as a merged, wrapping cell (several, one below the other, for more than a cell holds)
// and each table as a preview that links to its data sheet.
// A part takes the rows it can use, as long as the parts below it keep the rows they need (see blockGeometries),
// and a text that comes last takes what is left, so a block of only text fills its whole area.
// A block without text or tables writes nothing: an empty merged cell would only hide the grid.
func (w *writer) writeText(sheet string, b *runtimev1.WorkbookBlock, t *runtimev1.WorkbookTextBlock, col, row int, g geometry) error {
	cols := max(1, g.width/cellWidthPx)
	used, err := w.writeHeading(b, col, row, cols)
	if err != nil {
		return err
	}
	row += used
	rows := max(1, g.height/cellHeightPx-used)

	parts := w.textParts(t, cols)
	// Rows the parts further down need at least.
	reserved := 0
	for _, p := range parts {
		reserved += p.minRows
	}
	for i, p := range parts {
		reserved -= p.minRows
		n := max(p.minRows, min(p.maxRows, rows-reserved))
		if p.dataSheetID != "" {
			if err := w.writePreviewTable(sheet, p.dataSheetID, col, row, cols, n-p.extraRows); err != nil {
				return err
			}
		} else {
			if i == len(parts)-1 {
				n = max(n, rows)
			}
			if cols > 1 || n > 1 {
				if err := w.mergeCells(gridRange{col: col, row: row, toCol: col + cols - 1, toRow: row + n - 1}); err != nil {
					return err
				}
			}
			if err := w.setCell(col, row, p.text, w.styles.wrap); err != nil {
				return err
			}
		}
		row += n
		rows -= n
	}
	return nil
}

// writeNote writes the block's heading across its width and the note below it.
func (w *writer) writeNote(b *runtimev1.WorkbookBlock, text string, col, row int, g geometry) error {
	used, err := w.writeHeading(b, col, row, max(previewTextCols, g.width/cellWidthPx))
	if err != nil {
		return err
	}
	return w.setCell(col, row+used, text, w.styles.note)
}

// writeHeading writes a block's title and subtitle (its description), each merged across the block's
// width so they show in full, and returns the number of rows used.
func (w *writer) writeHeading(b *runtimev1.WorkbookBlock, col, row, cols int) (int, error) {
	used := 0
	if b.Title != "" {
		if err := w.setMergedCell(col, row, cols, b.Title, w.styles.label); err != nil {
			return 0, err
		}
		used++
	}
	if b.Subtitle != "" {
		if err := w.setMergedCell(col, row+used, cols, b.Subtitle, w.styles.muted); err != nil {
			return 0, err
		}
		used++
	}
	return used, nil
}

// setCell writes a value and, when styleID is not 0, its style to the dashboard sheet being written.
// The cell is streamed with the sheet's others once its blocks are written (see streamDashboardSheet).
// A value written into a cell that a merged range covers goes to the range's first cell, as excelize's in-memory sheet put it,
// and the style stays on the cell: only a block placed over another one writes there, and its values show in place of the other's.
func (w *writer) setCell(col, row int, value any, styleID int) error {
	if err := w.reserve(col, row, 1); err != nil {
		return err
	}
	if span, ok := w.sheet.mergedOver(col, row); ok {
		if err := w.reserve(span.col, span.top, 1); err != nil {
			return err
		}
		w.sheet.cells = append(w.sheet.cells, dashboardCell{row: span.top, col: span.col, value: value})
		value = nil
	}
	w.sheet.cells = append(w.sheet.cells, dashboardCell{row: row, col: col, value: value, style: styleID})
	return nil
}

// setMergedCell writes a value into a cell merged across `cols` columns, so text and numbers wider
// than one grid column show in full.
func (w *writer) setMergedCell(col, row, cols int, value any, styleID int) error {
	if cols > 1 {
		if err := w.mergeCells(gridRange{col: col, row: row, toCol: col + cols - 1, toRow: row}); err != nil {
			return err
		}
	}
	return w.setCell(col, row, value, styleID)
}

// mergeCells merges a range of the dashboard sheet being written.
// A range that overlaps one merged before it, which only blocks placed over each other produce, is left unmerged:
// Excel repairs a file whose merged ranges overlap.
// To find overlaps, the sheet keeps the merged ranges' spans by row, so a range counts against the budget as one cell per row.
func (w *writer) mergeCells(r gridRange) error {
	if err := w.reserve(r.toCol, r.toRow, r.toRow-r.row+1); err != nil {
		return err
	}
	s := &w.sheet
	if n := r.toRow - len(s.merged); n > 0 {
		s.merged = append(s.merged, make([][]mergedSpan, n)...)
	}
	// Where the range's span goes in each of its rows: before the first span that ends at or after its first column.
	at := func(row int) int {
		i, _ := slices.BinarySearchFunc(s.merged[row-1], r.col, func(sp mergedSpan, col int) int { return cmp.Compare(sp.toCol, col) })
		return i
	}
	for row := r.row; row <= r.toRow; row++ {
		spans := s.merged[row-1]
		if i := at(row); i < len(spans) && spans[i].col <= r.toCol {
			return nil
		}
	}
	for row := r.row; row <= r.toRow; row++ {
		s.merged[row-1] = slices.Insert(s.merged[row-1], at(row), mergedSpan{col: r.col, toCol: r.toCol, top: r.row})
	}
	from, err := excelize.CoordinatesToCellName(r.col, r.row)
	if err != nil {
		return err
	}
	to, err := excelize.CoordinatesToCellName(r.toCol, r.toRow)
	if err != nil {
		return err
	}
	return s.sw.MergeCell(from, to)
}

// reserve records that a write to the dashboard sheet being written is about to take cells cells of the budget, reaching col and row.
// It fails once the request's context is done, past the edge of an Excel sheet,
// or if the dashboard sheets would have more than maxDashboardCells cells written.
// The sheets are streamed, so their memory follows the cells written:
// every write to a dashboard sheet goes through reserve, so the cap bounds that memory whatever the request holds.
func (w *writer) reserve(col, row, cells int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if err := checkSheetEdge(col, row); err != nil {
		return err
	}
	w.cells += cells
	if w.cells > maxDashboardCells {
		return validationErrorf("the dashboard sheets would have more than %d cells written", maxDashboardCells)
	}
	return nil
}

// checkSheetEdge fails if col or row is past the last column or row of an Excel sheet.
func checkSheetEdge(col, row int) error {
	if col > excelize.MaxColumns || row > excelize.TotalRows {
		return sheetEdgeError()
	}
	return nil
}

func sheetEdgeError() error {
	return validationErrorf("the dashboard would reach past column %d or row %d, the edge of an Excel sheet", excelize.MaxColumns, excelize.TotalRows)
}

// setNumber writes a numeric JSON value, or the placeholder text when there is none.
func (w *writer) setNumber(col, row int, v *structpb.Value, styleID int, placeholder string) error {
	return w.setMergedNumber(col, row, 1, v, styleID, placeholder)
}

func (w *writer) setMergedNumber(col, row, cols int, v *structpb.Value, styleID int, placeholder string) error {
	if n, ok := v.GetKind().(*structpb.Value_NumberValue); ok {
		return w.setMergedCell(col, row, cols, n.NumberValue, styleID)
	}
	if placeholder == "" {
		return nil
	}
	return w.setMergedCell(col, row, cols, placeholder, w.styles.muted)
}

func isNumber(v *structpb.Value) bool {
	_, ok := v.GetKind().(*structpb.Value_NumberValue)
	return ok
}

// setLink writes a link. Excelize keeps a sheet's links apart from its cells, so the link is added to the sheet as usual.
// It goes where setCell put the text, as excelize's in-memory sheet put both.
func (w *writer) setLink(sheet string, col, row int, text, target, linkType string, opts ...excelize.HyperlinkOpts) error {
	if err := w.setCell(col, row, text, w.styles.link); err != nil {
		return err
	}
	if span, ok := w.sheet.mergedOver(col, row); ok {
		col, row = span.col, span.top
	}
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return err
	}
	return w.f.SetCellHyperLink(sheet, cell, target, linkType, opts...)
}

// cellTexts splits a text into the texts of successive cells, each within what Excel shows in a cell:
// excelize.TotalCellChars UTF-16 units (excelize cuts off the rest) and maxCellLineFeeds line feeds.
// It splits at line feeds, which then fall between two cells, and within a line only when the line alone is too long.
// The texts are parts of text rather than copies, since a request's text may run to tens of megabytes.
func cellTexts(text string) []string {
	var cells []string
	// The lines of the cell being filled, text[from:to]: how many there are, and their UTF-16 units with the line feeds between them.
	from, to, lines, units := 0, 0, 0, 0
	flush := func() {
		if lines > 0 {
			cells = append(cells, text[from:to])
		}
		lines, units = 0, 0
	}
	// Where the line starts in text.
	offset := 0
	for line := range strings.SplitSeq(text, "\n") {
		start, n := 0, 0
		for i, r := range line {
			if n += utf16.RuneLen(r); n > excelize.TotalCellChars {
				flush()
				cells = append(cells, line[start:i])
				start, n = i, utf16.RuneLen(r)
			}
		}
		if lines > maxCellLineFeeds || lines > 0 && units+1+n > excelize.TotalCellChars {
			flush()
		}
		if lines == 0 {
			from = offset + start
		} else {
			units++
		}
		lines++
		to = offset + len(line)
		units += n
		offset += len(line) + 1
	}
	flush()
	return cells
}
