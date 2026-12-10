package driverutil

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/apache/arrow-go/v18/parquet/pqarrow"
	"github.com/c2h5oh/datasize"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/conditionalformat"
	"github.com/rilldata/rill/runtime/pkg/jsonval"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
)

const maxParquetRowGroupSize = 512 * int64(datasize.MB)

// MaxXLSXFormatRanges caps the cell ranges of an XLSX file's conditional formats, across all of them.
// A format on a measure of a pivot of several measures has a range per pivoted value,
// and excelize rebuilds a rule's list of ranges at each range it adds, so a rule costs the square of its ranges:
// about 0.2 seconds for a rule over 7,500 pivoted values, which a pivot of two measures reaches at the default column limit.
// The cap holds the rules of a file to the cost of about 13 such rules.
// Normal exports are far below it: two formats on each of two measures across 7,500 pivoted values take 30,000 ranges.
const MaxXLSXFormatRanges = 100_000

// XLSXConditionalFormat is a conditional format that an XLSX file applies to the data cells of some of its columns.
type XLSXConditionalFormat struct {
	// Column is the 0-based index of the first column the format applies to.
	Column int
	// Stride, if positive, also applies the format to every Stride-th column after Column,
	// like the columns of a measure in a pivot, which repeat once per pivoted value.
	Stride int
	Format *runtimev1.ExportConditionalFormat
}

// ResultToFile writes a result to fw in the given format.
// headers are lines written above the result in CSV and XLSX files; conditionalFormats only apply to XLSX files.
// An XLSX file leaves out the formats past MaxXLSXFormatRanges, says so in a line above the result, and logs it.
func ResultToFile(res *drivers.Result, fw io.Writer, format drivers.FileFormat, headers []string, conditionalFormats []XLSXConditionalFormat, logger *zap.Logger) error {
	switch format {
	case drivers.FileFormatParquet:
		return writeParquet(res, fw)
	case drivers.FileFormatCSV:
		return writeCSV(res, fw, headers)
	case drivers.FileFormatJSON:
		return errors.New("json file output not currently supported")
	case drivers.FileFormatXLSX:
		return writeXLSX(res, fw, headers, conditionalFormats, logger)
	default:
		return fmt.Errorf("unsupported output format %q", format)
	}
}

func writeCSV(res *drivers.Result, fw io.Writer, headers []string) error {
	w := csv.NewWriter(fw)

	// Write headers first if they're provided
	for _, line := range headers {
		err := w.Write([]string{line})
		if err != nil {
			return err
		}
	}

	strs := make([]string, len(res.Schema.Fields))
	for i, f := range res.Schema.Fields {
		strs[i] = f.Name
	}
	err := w.Write(strs)
	if err != nil {
		return err
	}

	vals := make([]any, len(res.Schema.Fields))
	for i := range vals {
		vals[i] = new(any)
	}

	for res.Next() {
		err := res.Scan(vals...)
		if err != nil {
			return err
		}

		for i, v := range vals {
			v := *(v.(*any))

			val, err := jsonval.ToValue(v, res.Schema.Fields[i].Type)
			if err != nil {
				return fmt.Errorf("failed to convert to JSON value: %w", err)
			}

			var s string
			if val != nil {
				switch tval := val.(type) {
				case string:
					s = tval
				case time.Time:
					t := res.Schema.Fields[i].Type
					if t != nil && t.Code == runtimev1.Type_CODE_DATE {
						s = tval.In(time.UTC).Format(time.DateOnly)
					} else if t != nil && t.Code == runtimev1.Type_CODE_TIME {
						s = tval.In(time.UTC).Format(time.TimeOnly)
					} else {
						s = tval.In(time.UTC).Format(time.DateTime) // this format is auto converted to datetime in excel
					}
				default:
					mres, err := json.Marshal(tval)
					if err != nil {
						return fmt.Errorf("failed to marshal JSON value: %w", err)
					}
					s = jsonval.TrimQuotes(string(mres))
				}
			}
			strs[i] = s
		}

		err = w.Write(strs)
		if err != nil {
			return err
		}
	}
	if res.Err() != nil {
		return res.Err()
	}

	w.Flush()
	return nil
}

func writeXLSX(res *drivers.Result, fw io.Writer, headers []string, conditionalFormats []XLSXConditionalFormat, logger *zap.Logger) error {
	xf := excelize.NewFile()
	defer func() { _ = xf.Close() }()

	const sheet = "Sheet1"
	sw, err := xf.NewStreamWriter(sheet)
	if err != nil {
		return err
	}
	idx := 1

	// The column runs of each conditional format that fits MaxXLSXFormatRanges,
	// and the range of the numbers in each column that sets the ends of a color scale or data bar.
	formatRuns, domainColumns := xlsxFormatRuns(len(res.Schema.Fields), conditionalFormats)
	if len(formatRuns) < len(conditionalFormats) {
		logger.Warn("xlsx export: left out conditional formats past the range limit",
			zap.Int("formats", len(conditionalFormats)),
			zap.Int("formats_retained", len(formatRuns)),
			zap.Int("formats_omitted", len(conditionalFormats)-len(formatRuns)),
			zap.Int("max_ranges", MaxXLSXFormatRanges))
		// A cell left without its format would look like one that met no rule, so a line above the table says formats were left out.
		notice := fmt.Sprintf("Formatting omitted: this file has the first %d of %d conditional formats. An Excel export holds at most %d formatted cell ranges.", len(formatRuns), len(conditionalFormats), MaxXLSXFormatRanges)
		headers = slices.Concat(headers, []string{notice})
	}

	// Write headers first if they're provided
	for _, line := range headers {
		row := []any{line} // Each line is a separate row
		cell, err := excelize.CoordinatesToCellName(1, idx)
		if err != nil {
			return err
		}
		if err := sw.SetRow(cell, row, excelize.RowOpts{Hidden: false}); err != nil {
			return err
		}
		idx++ // Move to the next row
	}

	row := make([]any, len(res.Schema.Fields))
	for i, f := range res.Schema.Fields {
		row[i] = f.Name
	}
	cell, err := excelize.CoordinatesToCellName(1, idx)
	if err != nil {
		return err
	}
	if err := sw.SetRow(cell, row, excelize.RowOpts{Height: 25, Hidden: false}); err != nil {
		return err
	}
	idx++
	firstDataRow := idx

	domains := make([]conditionalformat.Domain, len(res.Schema.Fields))

	vals := make([]any, len(res.Schema.Fields))
	for i := range vals {
		vals[i] = new(any)
	}

	for res.Next() {
		err := res.Scan(vals...)
		if err != nil {
			return err
		}

		for i, v := range vals {
			v := *(v.(*any))
			jval, err := jsonval.ToValue(v, res.Schema.Fields[i].Type)
			if err != nil {
				return fmt.Errorf("failed to convert to JSON value: %w", err)
			}

			var s any
			if jval != nil {
				switch tval := jval.(type) {
				case time.Time:
					t := res.Schema.Fields[i].Type
					if t != nil && t.Code == runtimev1.Type_CODE_DATE {
						s = tval.In(time.UTC).Format(time.DateOnly)
					} else if t != nil && t.Code == runtimev1.Type_CODE_TIME {
						s = tval.In(time.UTC).Format(time.TimeOnly)
					} else {
						s = tval
					}
				case []any, map[string]any:
					mres, err := json.Marshal(tval)
					if err != nil {
						return fmt.Errorf("failed to marshal JSON value: %w", err)
					}
					s = jsonval.TrimQuotes(string(mres))
				default:
					s = tval
				}
			}
			row[i] = s
		}
		for _, col := range domainColumns {
			switch v := row[col].(type) {
			case int64:
				domains[col].Add(float64(v))
			case uint64:
				domains[col].Add(float64(v))
			case float64:
				domains[col].Add(v)
			}
		}

		cell, err := excelize.CoordinatesToCellName(1, idx)
		if err != nil {
			return err
		}
		if err := sw.SetRow(cell, row); err != nil {
			return err
		}

		idx++
	}
	if res.Err() != nil {
		return res.Err()
	}

	// The stream writer writes the sheet's conditional formats when it is flushed.
	if lastDataRow := idx - 1; lastDataRow >= firstDataRow {
		for i, runs := range formatRuns {
			cf := conditionalFormats[i]
			ranges := make([]string, len(runs))
			for j, r := range runs {
				from, err := excelize.ColumnNumberToName(r.from + 1)
				if err != nil {
					return err
				}
				to, err := excelize.ColumnNumberToName(r.to + 1)
				if err != nil {
					return err
				}
				ranges[j] = fmt.Sprintf("%s%d:%s%d", from, firstDataRow, to, lastDataRow)
			}
			// The ends of a color scale or data bar span the numbers in all of its columns.
			var domain conditionalformat.Domain
			if cf.Format.GetCellRule() == nil {
				for _, r := range runs {
					for col := r.from; col <= r.to; col++ {
						domain.AddDomain(domains[col])
					}
				}
			}
			if err := conditionalformat.Apply(xf, sheet, ranges, domain, cf.Format); err != nil {
				return err
			}
		}
	}

	if err := sw.Flush(); err != nil {
		return err
	}

	err = xf.Write(fw)
	if err != nil {
		return err
	}
	return nil
}

// A columnRun is a run of adjacent 0-based columns, from the first to the last, that a conditional format applies to as one range.
// The columns of the measure of a pivot of one measure are one run;
// excelize rebuilds the list of a rule's ranges at each range it adds, so many ranges cost it their square.
type columnRun struct {
	from, to int
}

// xlsxFormatRuns returns the column runs of the conditional formats of an XLSX file with the given number of columns,
// and the 0-based columns whose numbers set the ends of a color scale or data bar.
// The formats keep their order, and stop before the first one that would take their runs past MaxXLSXFormatRanges:
// formats that take priority over the ones left out are kept.
// A column whose numbers set the ends of a color scale or data bar is listed once however many formats share it,
// like overlapping formats on one measure, whose columns a pivot repeats once per pivoted value,
// so tracking their numbers costs a row one update per column rather than one per format and column.
func xlsxFormatRuns(columns int, formats []XLSXConditionalFormat) (formatRuns [][]columnRun, domainColumns []int) {
	listed := make([]bool, columns)
	ranges := 0
	for _, cf := range formats {
		var runs []columnRun
		// A negative column applies to no column of the file.
		for col := cf.Column; col >= 0 && col < columns; col += cf.Stride {
			if n := len(runs); n > 0 && runs[n-1].to == col-1 {
				runs[n-1].to = col
			} else {
				runs = append(runs, columnRun{from: col, to: col})
			}
			// Without a stride, the format applies to its first column only.
			// Stopping before the next column passes the last one also keeps col + cf.Stride from overflowing.
			if cf.Stride <= 0 || cf.Stride >= columns-col {
				break
			}
		}
		ranges += len(runs)
		if ranges > MaxXLSXFormatRanges {
			break
		}
		formatRuns = append(formatRuns, runs)
		// Apply doesn't read a cell rule's domain.
		if cf.Format.GetCellRule() != nil {
			continue
		}
		for _, r := range runs {
			for col := r.from; col <= r.to; col++ {
				if !listed[col] {
					listed[col] = true
					domainColumns = append(domainColumns, col)
				}
			}
		}
	}
	return formatRuns, domainColumns
}

func writeParquet(res *drivers.Result, fw io.Writer) error {
	fields := make([]arrow.Field, 0, len(res.Schema.Fields))
	for _, f := range res.Schema.Fields {
		arrowField := arrow.Field{}
		arrowField.Name = f.Name
		switch f.Type.Code {
		case runtimev1.Type_CODE_BOOL:
			arrowField.Type = arrow.FixedWidthTypes.Boolean
		case runtimev1.Type_CODE_INT8, runtimev1.Type_CODE_INT16, runtimev1.Type_CODE_INT32, runtimev1.Type_CODE_INT64:
			arrowField.Type = arrow.PrimitiveTypes.Int64
		case runtimev1.Type_CODE_INT128, runtimev1.Type_CODE_INT256:
			arrowField.Type = arrow.PrimitiveTypes.Float64
		case runtimev1.Type_CODE_UINT8, runtimev1.Type_CODE_UINT16, runtimev1.Type_CODE_UINT32, runtimev1.Type_CODE_UINT64:
			arrowField.Type = arrow.PrimitiveTypes.Uint64
		case runtimev1.Type_CODE_UINT128, runtimev1.Type_CODE_UINT256:
			arrowField.Type = arrow.PrimitiveTypes.Float64
		case runtimev1.Type_CODE_FLOAT32, runtimev1.Type_CODE_FLOAT64:
			arrowField.Type = arrow.PrimitiveTypes.Float64
		case runtimev1.Type_CODE_DECIMAL:
			arrowField.Type = arrow.PrimitiveTypes.Float64
		case runtimev1.Type_CODE_TIMESTAMP, runtimev1.Type_CODE_TIME:
			arrowField.Type = arrow.FixedWidthTypes.Timestamp_us
		case runtimev1.Type_CODE_STRING, runtimev1.Type_CODE_INTERVAL, runtimev1.Type_CODE_DATE, runtimev1.Type_CODE_ARRAY, runtimev1.Type_CODE_STRUCT, runtimev1.Type_CODE_MAP, runtimev1.Type_CODE_JSON, runtimev1.Type_CODE_UUID:
			arrowField.Type = arrow.BinaryTypes.String
		case runtimev1.Type_CODE_BYTES:
			arrowField.Type = arrow.BinaryTypes.Binary
		}
		fields = append(fields, arrowField)
	}
	schema := arrow.NewSchema(fields, nil)
	mem := memory.DefaultAllocator
	recordBuilder := array.NewRecordBuilder(mem, schema)
	defer recordBuilder.Release()

	vals := make([]any, len(res.Schema.Fields))
	for i := range vals {
		vals[i] = new(any)
	}

	parquetwriter, err := pqarrow.NewFileWriter(schema, fw, nil, pqarrow.ArrowWriterProperties{})
	if err != nil {
		return err
	}
	defer parquetwriter.Close()
	var rows int64
	for res.Next() {
		err := res.Scan(vals...)
		if err != nil {
			return err
		}

		for i, v := range vals {
			t := res.Schema.Fields[i].Type
			v := *(v.(*any))
			v, err := jsonval.ToValue(v, res.Schema.Fields[i].Type)
			if err != nil {
				return fmt.Errorf("failed to convert to JSON value: %w", err)
			}

			switch t.Code {
			case runtimev1.Type_CODE_BOOL:
				v, _ := v.(bool)
				recordBuilder.Field(i).(*array.BooleanBuilder).Append(v)
			case runtimev1.Type_CODE_INT8, runtimev1.Type_CODE_INT16, runtimev1.Type_CODE_INT32, runtimev1.Type_CODE_INT64:
				v, _ := v.(int64)
				recordBuilder.Field(i).(*array.Int64Builder).Append(v)
			case runtimev1.Type_CODE_INT128, runtimev1.Type_CODE_INT256:
				v, _ := v.(float64)
				recordBuilder.Field(i).(*array.Float64Builder).Append(v)
			case runtimev1.Type_CODE_UINT8, runtimev1.Type_CODE_UINT16, runtimev1.Type_CODE_UINT32, runtimev1.Type_CODE_UINT64:
				v, _ := v.(uint64)
				recordBuilder.Field(i).(*array.Uint64Builder).Append(v)
			case runtimev1.Type_CODE_UINT128, runtimev1.Type_CODE_UINT256:
				v, _ := v.(float64)
				recordBuilder.Field(i).(*array.Float64Builder).Append(v)
			case runtimev1.Type_CODE_FLOAT32, runtimev1.Type_CODE_FLOAT64:
				v, _ := v.(float64)
				recordBuilder.Field(i).(*array.Float64Builder).Append(v)
			case runtimev1.Type_CODE_DECIMAL:
				v, _ := v.(float64)
				recordBuilder.Field(i).(*array.Float64Builder).Append(v)
			case runtimev1.Type_CODE_TIMESTAMP, runtimev1.Type_CODE_TIME:
				v, _ := v.(time.Time)
				tmp, err := arrow.TimestampFromTime(v, arrow.Microsecond)
				if err != nil {
					return err
				}
				recordBuilder.Field(i).(*array.TimestampBuilder).Append(tmp)
			case runtimev1.Type_CODE_STRING, runtimev1.Type_CODE_DATE:
				v, _ := v.(string)
				recordBuilder.Field(i).(*array.StringBuilder).Append(v)
			case runtimev1.Type_CODE_INTERVAL, runtimev1.Type_CODE_ARRAY, runtimev1.Type_CODE_STRUCT, runtimev1.Type_CODE_MAP, runtimev1.Type_CODE_JSON, runtimev1.Type_CODE_UUID:
				res, err := json.Marshal(v)
				if err != nil {
					return fmt.Errorf("failed to convert to JSON value: %w", err)
				}
				recordBuilder.Field(i).(*array.StringBuilder).Append(jsonval.TrimQuotes(string(res)))
			case runtimev1.Type_CODE_BYTES:
				v, _ := v.([]byte)
				recordBuilder.Field(i).(*array.BinaryBuilder).Append(v)
			}
		}
		rows++
		if rows == 1000 {
			rec := recordBuilder.NewRecordBatch()
			if err := parquetwriter.WriteBuffered(rec); err != nil {
				rec.Release()
				return err
			}
			rec.Release()
			if parquetwriter.RowGroupTotalBytesWritten() >= maxParquetRowGroupSize {
				// Also flushes the data to the disk freeing memory
				parquetwriter.NewBufferedRowGroup()
			}
			rows = 0
		}
	}
	if res.Err() != nil {
		return res.Err()
	}
	if rows == 0 {
		return nil
	}
	rec := recordBuilder.NewRecordBatch()
	err = parquetwriter.Write(rec)
	// release the record before returning the error
	rec.Release()
	return err
}
