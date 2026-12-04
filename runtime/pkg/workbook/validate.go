package workbook

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"math"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/conditionalformat"
)

// Caps on the size of a request.
// The browser builds a request from data it already holds under its own claims,
// so the caps protect the runtime from oversized workbooks rather than from untrusted content.
const (
	MaxSheets          = 200
	MaxRowsPerSheet    = 100_000
	MaxColumnsPerSheet = 200
	// Cells across all data sheets: the request is parsed into memory before the sheets are streamed out.
	MaxCells      = 1_000_000
	MaxImageBytes = 32 << 20
	// Values, object keys and objects in the JSON body of a request, which Unmarshal counts before decoding it:
	// protojson holds a value as a Go struct of about 80 bytes, and an object key as a map entry or a field of about as much,
	// so a body of tens of megabytes would otherwise decode to gigabytes.
	// A request at MaxCells holds at most two values per cell, the cell and its row when its sheet has one column,
	// and far fewer of everything else (columns, blocks, chart series, KPI values, conditional formats) than the headroom.
	// The browser sends cells as scalars, so objects come only from those other parts.
	// A body at these caps decodes to about 230 MB of heap at most, and peaks at about 320 MB while it's decoded.
	maxJSONValues  = 2*MaxCells + 500_000
	maxJSONObjects = 100_000
	// Blocks across all dashboard sheets.
	maxBlocks = 1_000
	// Blocks wider or taller than this are clamped so a bad geometry can't produce a huge drawing.
	maxBlockSidePx = 10_000
	// How far right and down a block may start: about 300 grid columns, several times the widest screen,
	// and 25,000 grid rows. Positions are rejected rather than clamped,
	// since clamping would stack the blocks of a long canvas on top of each other.
	maxBlockXPx = 20_000
	maxBlockYPx = 500_000
	// Text of the text blocks, which is split into lines and cells to lay a block out before any of it is written.
	maxTextBytes = 1 << 20
	// Rows a text block may take, and the text blocks of a request together, once their lines wrap to the blocks' widths.
	// A text block grows to the rows its text needs (see blockGeometries), so these bound how far text pushes a sheet down.
	maxTextBlockRows = 10_000
	maxTextRows      = 20_000
	// The area the dashboard sheets span: for each sheet, its last written row times its last written column,
	// plus one cell per row for the row itself, which costs about as much.
	// Excelize keeps these sheets in memory, fills every written row with cells up to its last written one,
	// and gives each row it adds room for as many cells as the row before it,
	// so a sheet's memory follows that area rather than the cells written (see writer.reserve).
	// A sheet at the cap takes about 60 MB of heap while it's written.
	maxDashboardCells = 200_000
	// Cells written to the dashboard sheets, counting every cell of a merged range:
	// blocks may overlap, so the area they span doesn't bound the work of writing them.
	maxDashboardCellWrites = 2 * maxDashboardCells
	// Merged ranges across the dashboard sheets: excelize compares every pair of a sheet's ranges when it saves the sheet.
	// Ranges past the cap are left unmerged, and the sheet says so.
	maxDashboardMerges = 10_000
	// Distinct number formats, the defaults included: excelize looks each new style up among the workbook's existing ones,
	// and every format gets a style for each place it's used (data cells, totals, KPIs, previews),
	// so a request's styles would otherwise cost quadratic time. Values with formats past the cap get no number format.
	maxNumberFormats = 1_000
	// KPI sparklines: excelize adds each one by re-encoding the sheet's earlier ones. KPIs past the cap get no sparkline.
	maxSparklines = 200
	// Previews of data sheets in table and text blocks: each links to its data sheet,
	// and excelize adds a link by looking through the sheet's earlier links.
	maxTablePreviews = 500
	// Series of the charts, each a few kilobytes in excelize's chart model; a chart has at most one per column of its data sheet.
	maxChartSeries = 10_000
)

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// ValidationError is returned when a request can't be rendered as a workbook. Handlers should map it to a client error.
type ValidationError struct {
	msg string
}

func (e *ValidationError) Error() string {
	return e.msg
}

// IsValidationError reports whether err is a ValidationError.
func IsValidationError(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

func validationErrorf(format string, args ...any) error {
	return &ValidationError{msg: fmt.Sprintf(format, args...)}
}

// checkJSON counts the values, object keys and objects of a JSON body without decoding it,
// and fails if there are more values and keys than maxJSONValues or more objects than maxJSONObjects.
// Every value or key but the first follows a comma, a colon or an opening bracket, so those characters bound their number.
// It skips strings the way a JSON decoder does, so wherever protojson would stop at a malformed body,
// the count up to there is of the same values protojson decoded.
func checkJSON(body []byte) error {
	values, objects := 1, 0
	inString := false
	for i := 0; i < len(body); i++ {
		if inString {
			switch body[i] {
			case '\\':
				i++
			case '"':
				inString = false
			}
			continue
		}
		switch body[i] {
		case '"':
			inString = true
		case ',', ':', '[':
			values++
		case '{':
			values++
			objects++
		}
	}
	if values > maxJSONValues {
		return validationErrorf("the request holds more than %d values and keys", maxJSONValues)
	}
	if objects > maxJSONObjects {
		return validationErrorf("the request holds more than %d objects", maxJSONObjects)
	}
	return nil
}

// validate checks the caps and the internal references of a request.
func validate(req *runtimev1.CanvasWorkbookExportRequest) error {
	if req == nil {
		return validationErrorf("request is empty")
	}
	if len(req.DashboardSheets) == 0 {
		return validationErrorf("the workbook needs at least one dashboard sheet")
	}
	if n := len(req.DashboardSheets) + len(req.DataSheets); n > MaxSheets {
		return validationErrorf("the workbook has %d sheets, which exceeds the limit of %d", n, MaxSheets)
	}

	dataSheets := make(map[string]*runtimev1.WorkbookDataSheet, len(req.DataSheets))
	cells := 0
	conditionalFormats := 0
	for _, ds := range req.DataSheets {
		if ds.Id == "" {
			return validationErrorf("data sheet %q has no id", ds.Title)
		}
		if _, ok := dataSheets[ds.Id]; ok {
			return validationErrorf("data sheet id %q is used more than once", ds.Id)
		}
		dataSheets[ds.Id] = ds
		if len(ds.Columns) == 0 {
			return validationErrorf("data sheet %q has no columns", ds.Title)
		}
		if len(ds.Columns) > MaxColumnsPerSheet {
			return validationErrorf("data sheet %q has %d columns, which exceeds the limit of %d", ds.Title, len(ds.Columns), MaxColumnsPerSheet)
		}
		names := make(map[string]bool, len(ds.Columns))
		for _, c := range ds.Columns {
			if c.Name == "" {
				return validationErrorf("data sheet %q has a column without a name", ds.Title)
			}
			if names[c.Name] {
				return validationErrorf("data sheet %q has more than one column named %q", ds.Title, c.Name)
			}
			names[c.Name] = true
		}
		if len(ds.Rows) > MaxRowsPerSheet {
			return validationErrorf("data sheet %q has %d rows, which exceeds the limit of %d", ds.Title, len(ds.Rows), MaxRowsPerSheet)
		}
		for i, r := range ds.Rows {
			if r != nil && len(r.Values) > len(ds.Columns) {
				return validationErrorf("row %d of data sheet %q has %d values but the sheet has %d columns", i+1, ds.Title, len(r.Values), len(ds.Columns))
			}
		}
		if ds.Totals != nil && len(ds.Totals.Values) > len(ds.Columns) {
			return validationErrorf("the totals row of data sheet %q has %d values but the sheet has %d columns", ds.Title, len(ds.Totals.Values), len(ds.Columns))
		}
		if len(ds.RowNumberFormats) > len(ds.Rows) {
			return validationErrorf("data sheet %q has %d row number formats but %d rows", ds.Title, len(ds.RowNumberFormats), len(ds.Rows))
		}
		conditionalFormats += len(ds.ConditionalFormats)
		if conditionalFormats > conditionalformat.MaxFormats {
			return validationErrorf("the data sheets have more than %d conditional formats", conditionalformat.MaxFormats)
		}
		for _, cf := range ds.ConditionalFormats {
			if len(cf.Columns) == 0 {
				return validationErrorf("a conditional format of data sheet %q has no columns", ds.Title)
			}
			for _, c := range cf.Columns {
				if !names[c] {
					return validationErrorf("a conditional format of data sheet %q references unknown column %q", ds.Title, c)
				}
			}
			if err := conditionalformat.Validate(cf.Format); err != nil {
				return validationErrorf("data sheet %q: %v", ds.Title, err)
			}
			if d := cf.Domain; d != nil && !(d.Min <= d.Max && !math.IsInf(d.Min, 0) && !math.IsInf(d.Max, 0)) {
				return validationErrorf("a conditional format of data sheet %q has an invalid domain: its ends must be finite and in order", ds.Title)
			}
		}
		cells += len(ds.Rows) * len(ds.Columns)
		if ds.Totals != nil {
			cells += len(ds.Columns)
		}
		if cells > MaxCells {
			return validationErrorf("the data sheets hold more than %d cells", MaxCells)
		}
	}

	blocks := 0
	for _, sheet := range req.DashboardSheets {
		blocks += len(sheet.Blocks)
	}
	if blocks > maxBlocks {
		return validationErrorf("the dashboard has %d blocks, which exceeds the limit of %d", blocks, maxBlocks)
	}

	var imageBytes, textBytes, previews, series int
	for _, sheet := range req.DashboardSheets {
		for _, b := range sheet.Blocks {
			if b.Geometry == nil || b.Geometry.WidthPx == 0 || b.Geometry.HeightPx == 0 {
				return validationErrorf("block %q has no size", b.Component)
			}
			if b.Geometry.XPx > maxBlockXPx || b.Geometry.YPx > maxBlockYPx {
				return validationErrorf("block %q is placed beyond the edge of the sheet", b.Component)
			}
			switch c := b.Content.(type) {
			case *runtimev1.WorkbookBlock_Chart:
				ds, ok := dataSheets[c.Chart.DataSheetId]
				if !ok {
					return validationErrorf("chart %q references unknown data sheet %q", b.Component, c.Chart.DataSheetId)
				}
				if c.Chart.Type == runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_UNSPECIFIED {
					return validationErrorf("chart %q has no chart type", b.Component)
				}
				if columnIndex(ds, c.Chart.CategoryColumn) == 0 {
					return validationErrorf("chart %q references unknown category column %q", b.Component, c.Chart.CategoryColumn)
				}
				if len(c.Chart.Series) == 0 {
					return validationErrorf("chart %q has no series", b.Component)
				}
				if len(c.Chart.Series) > MaxColumnsPerSheet {
					return validationErrorf("chart %q has %d series, which exceeds the limit of %d", b.Component, len(c.Chart.Series), MaxColumnsPerSheet)
				}
				series += len(c.Chart.Series)
				for _, s := range c.Chart.Series {
					if columnIndex(ds, s.Column) == 0 {
						return validationErrorf("chart %q references unknown series column %q", b.Component, s.Column)
					}
					if c.Chart.Type == runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_COMBO && s.Mark == runtimev1.WorkbookSeriesMark_WORKBOOK_SERIES_MARK_UNSPECIFIED {
						return validationErrorf("combo chart %q has a series without a mark", b.Component)
					}
				}
			case *runtimev1.WorkbookBlock_Image:
				if !bytes.HasPrefix(c.Image.Png, pngMagic) {
					return validationErrorf("image %q is not a PNG", b.Component)
				}
				if _, err := png.DecodeConfig(bytes.NewReader(c.Image.Png)); err != nil {
					return validationErrorf("image %q is not a valid PNG: %v", b.Component, err)
				}
				imageBytes += len(c.Image.Png)
				if imageBytes > MaxImageBytes {
					return validationErrorf("the images exceed the limit of %d bytes", MaxImageBytes)
				}
			case *runtimev1.WorkbookBlock_Table:
				if len(c.Table.DataSheetIds) == 0 {
					return validationErrorf("table %q references no data sheet", b.Component)
				}
				for _, id := range c.Table.DataSheetIds {
					if _, ok := dataSheets[id]; !ok {
						return validationErrorf("table %q references unknown data sheet %q", b.Component, id)
					}
				}
				previews += len(c.Table.DataSheetIds)
			case *runtimev1.WorkbookBlock_Kpi:
				if c.Kpi.TrendDataSheetId == "" {
					break
				}
				ds, ok := dataSheets[c.Kpi.TrendDataSheetId]
				if !ok {
					return validationErrorf("KPI block %q references unknown trend data sheet %q", b.Component, c.Kpi.TrendDataSheetId)
				}
				for _, v := range c.Kpi.Values {
					if v.TrendColumn != "" && columnIndex(ds, v.TrendColumn) == 0 {
						return validationErrorf("KPI %q of block %q references unknown trend column %q", v.Label, b.Component, v.TrendColumn)
					}
				}
			case *runtimev1.WorkbookBlock_Text:
				textBytes += len(c.Text.Text)
				for _, p := range c.Text.Parts {
					switch part := p.Part.(type) {
					case *runtimev1.WorkbookTextPart_DataSheetId:
						if _, ok := dataSheets[part.DataSheetId]; !ok {
							return validationErrorf("text %q references unknown data sheet %q", b.Component, part.DataSheetId)
						}
						previews++
					case *runtimev1.WorkbookTextPart_Text:
						textBytes += len(part.Text)
					}
				}
			case *runtimev1.WorkbookBlock_Note:
			default:
				return validationErrorf("block %q has no content", b.Component)
			}
		}
	}
	if series > maxChartSeries {
		return validationErrorf("the charts have more than %d series", maxChartSeries)
	}
	if previews > maxTablePreviews {
		return validationErrorf("the dashboard has %d table previews, which exceeds the limit of %d", previews, maxTablePreviews)
	}
	if textBytes > maxTextBytes {
		return validationErrorf("the text blocks hold more than %d bytes of text", maxTextBytes)
	}
	return nil
}

// columnIndex returns the 1-based index of the named column, or 0 if the sheet has no such column.
func columnIndex(ds *runtimev1.WorkbookDataSheet, name string) int {
	for i, c := range ds.Columns {
		if c.Name == name {
			return i + 1
		}
	}
	return 0
}
