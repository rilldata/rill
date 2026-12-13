package driverutil

import (
	"slices"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestXLSXFormatRuns(t *testing.T) {
	scale := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#000000"}}}
	bar := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_DataBar{DataBar: &runtimev1.ExportDataBar{Color: "#638ec6"}}}
	rule := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_CellRule{CellRule: &runtimev1.ExportCellRule{
		Operator:  runtimev1.ExportCellRuleOperator_EXPORT_CELL_RULE_OPERATOR_GREATER_THAN,
		FillColor: "#c6efce",
	}}}
	// pivot returns n formats on a measure of a pivot of the given measures, after a dimension column.
	pivot := func(n, measure, measures int, format *runtimev1.ExportConditionalFormat) []XLSXConditionalFormat {
		var res []XLSXConditionalFormat
		for range n {
			res = append(res, XLSXConditionalFormat{Column: 1 + measure, Stride: measures, Format: format})
		}
		return res
	}
	// measureColumns returns the columns of a measure of a pivot of the given values and measures.
	measureColumns := func(measure, measures, values int) []int {
		var res []int
		for v := range values {
			res = append(res, 1+v*measures+measure)
		}
		return res
	}
	// columns returns a run per column.
	columns := func(cols []int) []columnRun {
		var res []columnRun
		for _, col := range cols {
			res = append(res, columnRun{from: col, to: col})
		}
		return res
	}

	t.Run("overlapping formats", func(t *testing.T) {
		// A pivot with a dimension column, then 50 pivoted values with two measures each: 101 columns.
		// 1,000 overlapping formats: 800 color scales and data bars on the first measure and 200 cell rules on the second.
		formats := slices.Concat(pivot(400, 0, 2, scale), pivot(400, 0, 2, bar), pivot(200, 1, 2, rule))
		// Without a stride, a format applies to its column only; a column outside the file applies to none.
		formats = append(formats,
			XLSXConditionalFormat{Column: 0, Format: scale},
			XLSXConditionalFormat{Column: 101, Stride: 2, Format: scale},
			XLSXConditionalFormat{Column: -1, Stride: 2, Format: scale},
		)

		formatRuns, domainColumns := xlsxFormatRuns(101, formats)

		require.Len(t, formatRuns, len(formats))
		require.Equal(t, columns(measureColumns(0, 2, 50)), formatRuns[0])
		require.Equal(t, columns(measureColumns(0, 2, 50)), formatRuns[799])
		require.Equal(t, columns(measureColumns(1, 2, 50)), formatRuns[800])
		require.Equal(t, []columnRun{{from: 0, to: 0}}, formatRuns[1000])
		require.Empty(t, formatRuns[1001])
		require.Empty(t, formatRuns[1002])
		// A row updates the numbers of each column under a color scale or data bar once:
		// the first measure's 50 columns and the dimension column, rather than 800 × 50 + 1 updates.
		require.Equal(t, append(measureColumns(0, 2, 50), 0), domainColumns)
	})

	t.Run("range limit", func(t *testing.T) {
		// Over 200 pivoted values of two measures, a format on a measure has 200 ranges,
		// so 500 formats fit MaxXLSXFormatRanges and the formats from the next one on are left out.
		formats := slices.Concat(pivot(500, 0, 2, scale), pivot(1, 1, 2, rule), pivot(499, 0, 2, bar))
		formatRuns, domainColumns := xlsxFormatRuns(401, formats)
		require.Len(t, formatRuns, MaxXLSXFormatRanges/200)
		require.Equal(t, columns(measureColumns(0, 2, 200)), formatRuns[499])
		require.Equal(t, measureColumns(0, 2, 200), domainColumns)

		// Over 15,000 pivoted values of one measure, a format's columns are adjacent and make one range, so all fit.
		formatRuns, domainColumns = xlsxFormatRuns(15_001, pivot(1000, 0, 1, scale))
		require.Len(t, formatRuns, 1000)
		require.Equal(t, []columnRun{{from: 1, to: 15_000}}, formatRuns[999])
		require.Len(t, domainColumns, 15_000)
	})
}
