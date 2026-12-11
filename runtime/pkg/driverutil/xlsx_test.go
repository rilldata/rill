package driverutil_test

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	_ "github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/driverutil"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
)

func TestWriteXLSXConditionalFormats(t *testing.T) {
	h, err := drivers.Open(t.Context(), "duckdb", "", "default", map[string]any{"allow_host_access": true}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, h.Close()) })
	olap, ok := h.AsOLAP("")
	require.True(t, ok)

	// export writes the result of a query to an XLSX file, and returns the file and how long writing it took.
	export := func(t *testing.T, query string, formats []driverutil.XLSXConditionalFormat) ([]byte, time.Duration) {
		res, err := olap.Query(t.Context(), &drivers.Statement{Query: query})
		require.NoError(t, err)
		defer res.Close()
		var buf bytes.Buffer
		start := time.Now()
		require.NoError(t, driverutil.ResultToFile(res, &buf, drivers.FileFormatXLSX, nil, formats, zap.NewNop()))
		return buf.Bytes(), time.Since(start)
	}
	scale := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_ColorScale{ColorScale: &runtimev1.ExportColorScale{MinColor: "#ffffff", MaxColor: "#638ec6"}}}

	t.Run("overlapping formats track each column's numbers once", func(t *testing.T) {
		// A pivot 2,000 rows deep of 50 pivoted values with two measures each.
		// 1,000 overlapping color scales on the first measure take their ends from the same 50 columns;
		// tracking the numbers once per format and column would cost each row 50,000 updates,
		// about ten times what writing the row costs, rather than 50.
		cols := []string{"'d' || (range % 97) AS dim"}
		for k := range 100 {
			cols = append(cols, fmt.Sprintf("(range * %d) %% 10007 + 1 AS m%d", k+1, k))
		}
		query := fmt.Sprintf("SELECT %s FROM range(2000)", strings.Join(cols, ", "))
		var formats []driverutil.XLSXConditionalFormat
		for range 1000 {
			formats = append(formats, driverutil.XLSXConditionalFormat{Column: 1, Stride: 2, Format: scale})
		}
		// The faster of two runs, so a pause in one of them doesn't decide the outcome.
		best := func(formats []driverutil.XLSXConditionalFormat) ([]byte, time.Duration) {
			file, first := export(t, query, formats)
			_, second := export(t, query, formats)
			return file, min(first, second)
		}
		_, one := best(formats[:1])
		file, many := best(formats)
		require.Less(t, many, 4*one, "one format: %s; 1,000 formats: %s", one, many)

		f, err := excelize.OpenReader(bytes.NewReader(file))
		require.NoError(t, err)
		defer f.Close()
		cfs, err := f.GetConditionalFormats("Sheet1")
		require.NoError(t, err)
		require.Len(t, cfs, 1)
		for sqref, rules := range cfs {
			require.True(t, strings.HasPrefix(sqref, "B2:B2001 D2:D2001 "), sqref)
			require.Len(t, rules, 1000)
			require.Equal(t, "1", rules[999].MinValue)
			require.Equal(t, "10007", rules[999].MaxValue)
		}
	})

	t.Run("adjacent columns are one range", func(t *testing.T) {
		// A pivot of one measure over three values: the measure's columns are adjacent, and a format over them is one range.
		// With two measures, the first measure's columns aren't, and a format over them has a range per column.
		rule := &runtimev1.ExportConditionalFormat{Format: &runtimev1.ExportConditionalFormat_CellRule{CellRule: &runtimev1.ExportCellRule{
			Operator:  runtimev1.ExportCellRuleOperator_EXPORT_CELL_RULE_OPERATOR_GREATER_THAN,
			Value:     3,
			FillColor: "#c6efce",
		}}}
		formats := []driverutil.XLSXConditionalFormat{
			{Column: 1, Stride: 1, Format: scale},
			{Column: 1, Stride: 1, Format: rule},
			{Column: 1, Stride: 2, Format: scale},
		}
		file, _ := export(t, "SELECT 'a' AS dim, 1 AS m0, 2 AS m1, 5 AS m2 UNION ALL SELECT 'b', 4, 8, 6", formats)
		f, err := excelize.OpenReader(bytes.NewReader(file))
		require.NoError(t, err)
		defer f.Close()
		cfs, err := f.GetConditionalFormats("Sheet1")
		require.NoError(t, err)
		require.Len(t, cfs, 2)
		// The rules keep their order, and their ends span all of their columns.
		require.Len(t, cfs["B2:D3"], 2)
		require.Equal(t, "2_color_scale", cfs["B2:D3"][0].Type)
		require.Equal(t, "1", cfs["B2:D3"][0].MinValue)
		require.Equal(t, "8", cfs["B2:D3"][0].MaxValue)
		require.Equal(t, "formula", cfs["B2:D3"][1].Type)
		require.Equal(t, "AND(ISNUMBER(B2),B2>3)", cfs["B2:D3"][1].Criteria)
		require.Len(t, cfs["B2:B3 D2:D3"], 1)
		require.Equal(t, "1", cfs["B2:B3 D2:D3"][0].MinValue)
		require.Equal(t, "6", cfs["B2:B3 D2:D3"][0].MaxValue)
	})

	t.Run("a stride past the last column applies to the first column only", func(t *testing.T) {
		formats := []driverutil.XLSXConditionalFormat{{Column: 1, Stride: math.MaxInt, Format: scale}}
		for _, c := range []struct {
			query  string
			ranges []string
		}{
			// An empty result has the header row and no data cells to format.
			{"SELECT 'a' AS dim, 5 AS m WHERE false", nil},
			{"SELECT 'a' AS dim, 5 AS m", []string{"B2:B2"}},
		} {
			file, _ := export(t, c.query, formats)
			f, err := excelize.OpenReader(bytes.NewReader(file))
			require.NoError(t, err)
			rows, err := f.GetRows("Sheet1")
			require.NoError(t, err)
			require.Equal(t, []string{"dim", "m"}, rows[0])
			cfs, err := f.GetConditionalFormats("Sheet1")
			require.NoError(t, err)
			require.Equal(t, c.ranges, slices.Collect(maps.Keys(cfs)))
			require.NoError(t, f.Close())
		}
	})
}
