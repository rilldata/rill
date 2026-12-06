package workbook

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/conditionalformat"
	"github.com/xuri/excelize/v2"
	"google.golang.org/protobuf/types/known/structpb"
)

// Column widths of data sheets, in characters.
const (
	minDataColWidth = 10
	maxDataColWidth = 60
)

// writeDataSheet fills a data sheet: a header row of display names, typed rows with their number formats,
// a frozen header and an Excel table over the data so structured references work.
// The totals row, if any, goes directly below the table, so sorting and formulas over the table leave it out.
// The rows are streamed to a temporary file rather than held in excelize's in-memory sheet model,
// so a large table doesn't multiply the runtime's memory use.
func (w *writer) writeDataSheet(name string, ds *runtimev1.WorkbookDataSheet) error {
	headers := uniqueHeaders(ds.Columns)
	rows := ds.Rows
	if ds.Totals != nil {
		rows = append(rows[:len(rows):len(rows)], ds.Totals)
	}
	// The stream writer needs the column widths before the first row,
	// so the values are converted twice: once to size the columns and once to write them.
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	for i, r := range rows {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		for j, col := range ds.Columns {
			cell, err := cellValue(col, rowValue(r, j))
			if err != nil {
				return validationErrorf("data sheet %q, row %d, column %q: %v", ds.Title, i+1, col.Name, err)
			}
			if l := cellWidth(cell); l > widths[j] {
				widths[j] = l
			}
		}
	}

	sw, err := w.f.NewStreamWriter(name)
	if err != nil {
		return err
	}
	for j := range ds.Columns {
		width := math.Min(math.Max(float64(widths[j])+2, minDataColWidth), maxDataColWidth)
		if err := sw.SetColWidth(j+1, j+1, width); err != nil {
			return err
		}
	}
	if err := sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}

	row := make([]any, len(ds.Columns))
	for j, h := range headers {
		row[j] = excelize.Cell{StyleID: w.styles.header, Value: h}
	}
	if err := sw.SetRow("A1", row); err != nil {
		return err
	}
	for i, r := range rows {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		isTotals := i == len(ds.Rows)
		for j, col := range ds.Columns {
			// Validated by the sizing pass above.
			cell, _ := cellValue(col, rowValue(r, j))
			format := cellFormat(ds, col, i)
			var style int
			if isTotals {
				style, err = w.styles.totalsStyle(format)
			} else {
				style, err = w.styles.numFmtStyle(format)
			}
			if err != nil {
				return err
			}
			switch {
			case cell == nil && !isTotals:
				row[j] = nil
			case style != 0:
				row[j] = excelize.Cell{StyleID: style, Value: cell}
			default:
				row[j] = cell
			}
		}
		ref, err := excelize.CoordinatesToCellName(1, i+2)
		if err != nil {
			return err
		}
		if err := sw.SetRow(ref, row); err != nil {
			return err
		}
	}

	// The stream writer writes the sheet's conditional formats when it is flushed.
	// They cover the data rows, below the header and above the totals row.
	for _, sf := range w.sheetFormats(ds).formats {
		if len(ds.Rows) == 0 {
			break
		}
		ranges := make([]string, len(sf.columns))
		for i, j := range sf.columns {
			r, err := cellRange(j+1, 2, len(ds.Rows), false)
			if err != nil {
				return err
			}
			ranges[i] = r
		}
		if err := conditionalformat.Apply(w.f, name, ranges, sf.domain, sf.format); err != nil {
			return err
		}
	}

	// An Excel table needs at least one data row.
	if n := len(ds.Rows); n > 0 {
		lastCell, err := excelize.CoordinatesToCellName(len(ds.Columns), n+1)
		if err != nil {
			return err
		}
		showRowStripes := true
		if err := sw.AddTable(&excelize.Table{
			Range:          "A1:" + lastCell,
			Name:           w.names.tableName(ds.Title),
			StyleName:      "TableStyleMedium2",
			ShowRowStripes: &showRowStripes,
		}); err != nil {
			return err
		}
	}
	return sw.Flush()
}

// sheetFormat is a conditional format of a data sheet, resolved for the sheet and every preview of it.
type sheetFormat struct {
	format *runtimev1.ExportConditionalFormat
	// The 0-based indexes of the columns the format applies to, left to right.
	columns []int
	// The values at the ends of a color scale or data bar:
	// the format's domain if it has one, or else the lowest and highest numbers in its columns.
	domain conditionalformat.Domain
}

// dataSheetFormats are the conditional formats of a data sheet, resolved once for the sheet and every preview of it.
type dataSheetFormats struct {
	// The formats that add a rule, in order: a color scale or data bar without numbers to color has nothing to add,
	// so it's left out here rather than skipped by every sheet and preview that repeats it.
	formats []sheetFormat
	// previewRules[k] is the number of rules the formats add to a preview that shows the sheet's first k columns:
	// a format adds one when it applies to one of those columns.
	previewRules []int
}

// sheetFormats returns the conditional formats of a data sheet that add a rule, resolved once per sheet.
// A color scale or data bar without a domain takes its ends from the numbers in its columns;
// each column is scanned once, however many formats and previews use it,
// so resolving the formats costs the sheet's cells once rather than once per format and preview.
func (w *writer) sheetFormats(ds *runtimev1.WorkbookDataSheet) *dataSheetFormats {
	if res, ok := w.formats[ds.Id]; ok {
		return res
	}
	index := make(map[string]int, len(ds.Columns))
	for j, c := range ds.Columns {
		index[c.Name] = j
	}
	// The lowest and highest numbers of the columns scanned so far.
	domains := make([]conditionalformat.Domain, len(ds.Columns))
	scanned := make([]bool, len(ds.Columns))
	applies := make([]bool, len(ds.Columns))
	res := &dataSheetFormats{
		previewRules: make([]int, len(ds.Columns)+1),
	}
	for _, cf := range ds.ConditionalFormats {
		// A format may name a column more than once; it applies to it once.
		clear(applies)
		for _, name := range cf.Columns {
			if j, ok := index[name]; ok {
				applies[j] = true
			}
		}
		sf := sheetFormat{format: cf.Format}
		for j, ok := range applies {
			if ok {
				sf.columns = append(sf.columns, j)
			}
		}
		switch {
		case cf.Format.GetCellRule() != nil:
			// Apply doesn't read a cell rule's domain.
		case cf.Domain != nil:
			sf.domain.Add(cf.Domain.Min)
			sf.domain.Add(cf.Domain.Max)
		default:
			for _, j := range sf.columns {
				if !scanned[j] {
					for _, r := range ds.Rows {
						// The value as the sheet stores it, so values that aren't written as numbers don't count.
						if v, err := cellValue(ds.Columns[j], rowValue(r, j)); err == nil {
							if n, ok := v.(float64); ok {
								domains[j].Add(n)
							}
						}
					}
					scanned[j] = true
				}
				sf.domain.AddDomain(domains[j])
			}
		}
		if len(sf.columns) == 0 || (cf.Format.GetCellRule() == nil && sf.domain.Empty()) {
			// conditionalformat.Apply would add no rule for it.
			continue
		}
		res.formats = append(res.formats, sf)
		// Counted at the format's first column for now, and summed over the columns before each prefix's end below.
		res.previewRules[sf.columns[0]+1]++
	}
	for k := 1; k < len(res.previewRules); k++ {
		res.previewRules[k] += res.previewRules[k-1]
	}
	w.formats[ds.Id] = res
	return res
}

// cellRange returns the range of rows cells down a grid column (1-based) from firstRow, like "B2:B10",
// or like "$B$2:$B$10" when abs is set.
func cellRange(col, firstRow, rows int, abs bool) (string, error) {
	from, err := excelize.CoordinatesToCellName(col, firstRow, abs)
	if err != nil {
		return "", err
	}
	to, err := excelize.CoordinatesToCellName(col, firstRow+rows-1, abs)
	if err != nil {
		return "", err
	}
	return from + ":" + to, nil
}

// rowValue returns the value of a row in the given column, or nil when the row is shorter.
func rowValue(r *structpb.ListValue, j int) *structpb.Value {
	if r == nil || j >= len(r.Values) {
		return nil
	}
	return r.Values[j]
}

// uniqueHeaders returns the display names of the columns, made unique and non-empty: Excel table headers must be both.
func uniqueHeaders(columns []*runtimev1.WorkbookColumn) []string {
	headers := make([]string, len(columns))
	used := make(map[string]bool, len(columns))
	for i, c := range columns {
		h := c.DisplayName
		if h == "" {
			h = c.Name
		}
		if h == "" {
			h = fmt.Sprintf("Column %d", i+1)
		}
		candidate := h
		for n := 2; used[candidate]; n++ {
			candidate = fmt.Sprintf("%s (%d)", h, n)
		}
		used[candidate] = true
		headers[i] = candidate
	}
	return headers
}

// cellValue converts a JSON value to the Go value excelize writes for a column of the given type.
// Null and missing values become empty cells. Values that don't fit the column type are written as text rather than rejected,
// since the data comes from the browser's own rendering of the dashboard.
func cellValue(col *runtimev1.WorkbookColumn, v *structpb.Value) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch k := v.Kind.(type) {
	case *structpb.Value_NullValue:
		return nil, nil
	case *structpb.Value_NumberValue:
		if math.IsNaN(k.NumberValue) || math.IsInf(k.NumberValue, 0) {
			return nil, nil
		}
		switch col.Type {
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING:
			return strconv.FormatFloat(k.NumberValue, 'f', -1, 64), nil
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_BOOL:
			return k.NumberValue != 0, nil
		default:
			return k.NumberValue, nil
		}
	case *structpb.Value_BoolValue:
		switch col.Type {
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER:
			if k.BoolValue {
				return 1.0, nil
			}
			return 0.0, nil
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING:
			return strconv.FormatBool(k.BoolValue), nil
		default:
			return k.BoolValue, nil
		}
	case *structpb.Value_StringValue:
		switch col.Type {
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER:
			if f, err := strconv.ParseFloat(k.StringValue, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f, nil
			}
			return k.StringValue, nil
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_BOOL:
			if b, err := strconv.ParseBool(k.StringValue); err == nil {
				return b, nil
			}
			return k.StringValue, nil
		case runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_DATE, runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_TIMESTAMP:
			if t, ok := parseTime(k.StringValue); ok {
				return t, nil
			}
			return k.StringValue, nil
		default:
			return k.StringValue, nil
		}
	case *structpb.Value_ListValue, *structpb.Value_StructValue:
		data, err := json.Marshal(v.AsInterface())
		if err != nil {
			return nil, err
		}
		return string(data), nil
	default:
		return nil, fmt.Errorf("unsupported value %T", v.Kind)
	}
}

// parseTime parses the time formats the browser sends: RFC 3339, a local date-time without a zone, or a plain date.
// The wall-clock time is kept as-is, since Excel has no notion of time zones.
func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC), true
		}
	}
	return time.Time{}, false
}

// cellWidth estimates the width of a value in characters, for sizing columns.
func cellWidth(v any) int {
	switch t := v.(type) {
	case nil:
		return 0
	case string:
		return utf8.RuneCountInString(t)
	case float64:
		// Digits, two decimals, thousands separators and a currency symbol.
		digits := len(strconv.FormatFloat(t, 'f', 2, 64))
		return digits + digits/3 + 1
	case bool:
		return 5
	case time.Time:
		return 19
	default:
		return 10
	}
}
