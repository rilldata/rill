package driverutil

import (
	"slices"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestXLSXFormatColumns(t *testing.T) {
	scale := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#000000"}}}
	bar := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_DataBar{DataBar: &runtimev1.ExportDataBar{Color: "#638ec6"}}}
	rule := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_CellRule{CellRule: &runtimev1.ExportCellRule{
		Operator:  runtimev1.ExportCellRuleOperator_EXPORT_CELL_RULE_OPERATOR_GREATER_THAN,
		FillColor: "#c6efce",
	}}}

	// A pivot with a dimension column, then 200 pivoted values with two measures each: 401 columns.
	// 1,000 overlapping formats: 800 color scales and data bars on the first measure and 200 cell rules on the second.
	var formats []XLSXConditionalFormat
	for i := range 1000 {
		switch {
		case i < 400:
			formats = append(formats, XLSXConditionalFormat{Column: 1, Stride: 2, Format: scale})
		case i < 800:
			formats = append(formats, XLSXConditionalFormat{Column: 1, Stride: 2, Format: bar})
		default:
			formats = append(formats, XLSXConditionalFormat{Column: 2, Stride: 2, Format: rule})
		}
	}
	// Without a stride, a format applies to its column only; a column outside the file applies to none.
	formats = append(formats,
		XLSXConditionalFormat{Column: 0, Format: scale},
		XLSXConditionalFormat{Column: 401, Stride: 2, Format: scale},
		XLSXConditionalFormat{Column: -1, Stride: 2, Format: scale},
	)

	formatColumns, domainColumns := xlsxFormatColumns(401, formats)

	var first, second []int
	for col := 1; col < 401; col += 2 {
		first = append(first, col)
		second = append(second, col+1)
	}
	require.Len(t, formatColumns, len(formats))
	require.Equal(t, first, formatColumns[0])
	require.Equal(t, first, formatColumns[799])
	require.Equal(t, second, formatColumns[800])
	require.Equal(t, []int{0}, formatColumns[1000])
	require.Empty(t, formatColumns[1001])
	require.Empty(t, formatColumns[1002])
	// A row updates the numbers of each column under a color scale or data bar once:
	// the first measure's 200 columns and the dimension column, rather than 800 × 200 + 1 updates.
	require.Equal(t, append(slices.Clone(first), 0), domainColumns)
}
