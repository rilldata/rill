package workbook

import (
	"math"
	"slices"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// unmarshalCases are bodies that Unmarshal must decode as protojson does, or reject as protojson does.
var unmarshalCases = []struct {
	name string
	body string
}{
	{"minimal", `{"canvas":"c"}`},
	{"camelCase names", `{"canvas":"c","dataSheets":[{"id":"d","columns":[{"name":"a"}],"rows":[[1],[2]],"rowNumberFormats":["0","0.0"],"totals":[3],"totalsLast":true}]}`},
	{"proto names", `{"canvas":"c","data_sheets":[{"id":"d","rows":[[1],[2]],"row_number_formats":["0"],"totals":[3],"totals_last":true}]}`},
	{"escaped keys", `{"dataSheets":[{"rows":[[1]],"totals":[2]}]}`},
	{"several data sheets", `{"dataSheets":[{"id":"a","totals":["t"],"rows":[[1,"x"]]},{"id":"b"},{"id":"c","rows":[[],[null],[true,false]]}]}`},
	{"whitespace", "{ \"dataSheets\" :\n[ {\t\"rows\" : [ [ 1 ,\r\n \"a\" ] , [ ] ] , \"totals\" : [ null ] } ] }\n"},
	{"form feed is not whitespace", "{\"dataSheets\":[{\"rows\":[[1,\f2]]}]}"},

	{"numbers", `{"dataSheets":[{"rows":[[0,-0,1,-1,1.5,-1.25e-7,1e3,1E+3,1e-3,0.000001,123456789,1.7976931348623157e308,5e-324]]}]}`},
	{"integers past 2^53", `{"dataSheets":[{"rows":[[9007199254740993,-9007199254740993,123456789012345678901234567890]]}]}`},
	{"a number that underflows", `{"dataSheets":[{"rows":[[1e-400]]}]}`},
	{"a number out of range", `{"dataSheets":[{"rows":[[1e400]]}]}`},
	{"a leading zero", `{"dataSheets":[{"rows":[[01]]}]}`},
	{"a trailing dot", `{"dataSheets":[{"rows":[[1.]]}]}`},
	{"a leading dot", `{"dataSheets":[{"rows":[[.5]]}]}`},
	{"a plus sign", `{"dataSheets":[{"rows":[[+1]]}]}`},
	{"an exponent without digits", `{"dataSheets":[{"rows":[[1e]]}]}`},
	{"an exponent with a sign and no digits", `{"dataSheets":[{"rows":[[1e+]]}]}`},
	{"a bare minus", `{"dataSheets":[{"rows":[[-]]}]}`},
	{"a hex number", `{"dataSheets":[{"rows":[[0x10]]}]}`},
	{"an underscore in a number", `{"dataSheets":[{"rows":[[1_000]]}]}`},
	{"Infinity", `{"dataSheets":[{"rows":[[Infinity]]}]}`},
	{"NaN", `{"dataSheets":[{"rows":[[NaN]]}]}`},
	{"a number followed by a letter", `{"dataSheets":[{"rows":[[1x]]}]}`},
	{"a number followed by a minus", `{"dataSheets":[{"rows":[[1-]]}]}`},
	{"a number at the end of the body", `{"dataSheets":[{"rows":[[1`},

	{"escapes", `{"dataSheets":[{"rows":[["a\"b\\c\/d\b\f\n\r\t","\u0000","é€","😀","é😀"]]}]}`},
	{"strings around the short length", `{"dataSheets":[{"rows":[["` + strings.Repeat("a", 62) + `","` + strings.Repeat("b", 63) + `","` + strings.Repeat("c", 64) + `","` + strings.Repeat("d", 70_000) + `"]]}]}`},
	{"long numbers", `{"dataSheets":[{"rows":[[0.` + strings.Repeat("1", 62) + `,1` + strings.Repeat("0", 70) + `]]}]}`},
	{"a lone high surrogate", `{"dataSheets":[{"rows":[["\ud83d"]]}]}`},
	{"a lone low surrogate", `{"dataSheets":[{"rows":[["\ude00"]]}]}`},
	{"a high surrogate before a letter", `{"dataSheets":[{"rows":[["\ud83dA"]]}]}`},
	{"a high surrogate at the end", `{"dataSheets":[{"rows":[["\ud83d`},
	{"an unknown escape", `{"dataSheets":[{"rows":[["\x"]]}]}`},
	{"a short unicode escape", `{"dataSheets":[{"rows":[["\u12"]]}]}`},
	{"a bad unicode escape", `{"dataSheets":[{"rows":[["\u12G4"]]}]}`},
	{"a control character", "{\"dataSheets\":[{\"rows\":[[\"a\x01b\"]]}]}"},
	{"a tab in a string", "{\"dataSheets\":[{\"rows\":[[\"a\tb\"]]}]}"},
	{"DEL in a string", "{\"dataSheets\":[{\"rows\":[[\"a\x7fb\"]]}]}"},
	{"invalid UTF-8", "{\"dataSheets\":[{\"rows\":[[\"a\xffb\"]]}]}"},
	{"a truncated UTF-8 sequence", "{\"dataSheets\":[{\"rows\":[[\"a\xe2\x82\"]]}]}"},
	{"an encoded surrogate", "{\"dataSheets\":[{\"rows\":[[\"\xed\xa0\x80\"]]}]}"},
	{"invalid UTF-8 outside the rows", "{\"canvas\":\"\xff\",\"dataSheets\":[{\"rows\":[[1]]}]}"},
	{"an unterminated string", `{"dataSheets":[{"rows":[["abc`},

	{"literals", `{"dataSheets":[{"rows":[[true,false,null]],"totals":[null,true]}]}`},
	{"a short literal", `{"dataSheets":[{"rows":[[nul]]}]}`},
	{"a long literal", `{"dataSheets":[{"rows":[[truex]]}]}`},
	{"a capitalized literal", `{"dataSheets":[{"rows":[[True]]}]}`},
	{"literals run together", `{"dataSheets":[{"rows":[[nullnull]]}]}`},
	{"a literal followed by a quote", `{"dataSheets":[{"rows":[[true"a"]]}]}`},

	{"unknown fields", `{"canvas":"c","unknown":{"a":[1,{"b":"]"}],"rows":[[{}]]},"dataSheets":[{"id":"d","foo":[[1]],"rows":[[1]],"bar":{"totals":[[{}]]}}]}`},
	{"unknown fields holding malformed JSON", `{"unknown":[1,,2],"dataSheets":[{"rows":[[1]]}]}`},
	{"an unknown field before an invalid literal", `{"unknown":tru,"dataSheets":[{"rows":[[1]]}]}`},
	{"brackets in strings", `{"meta":{"title":"]}\"[{\\"},"dataSheets":[{"id":"]\"","rows":[["]",":","\\"]]}]}`},
	{"nested values outside the rows", `{"dashboardSheets":[{"blocks":[{"kpi":{"values":[{"value":[1,{"a":[2,null]}]}]}}]}]}`},

	{"a duplicate field", `{"canvas":"a","canvas":"b"}`},
	{"data sheets under both names", `{"dataSheets":[],"data_sheets":[]}`},
	{"data sheets with rows under both names", `{"dataSheets":[{"rows":[[1]]}],"data_sheets":[{"rows":[[2]]}]}`},
	{"duplicate rows", `{"dataSheets":[{"rows":[[1]],"rows":[[2]]}]}`},
	{"duplicate totals", `{"dataSheets":[{"totals":[1],"totals":[2]}]}`},
	{"duplicate null rows", `{"dataSheets":[{"rows":null,"rows":[[2]]}]}`},

	{"null rows and totals", `{"dataSheets":[{"rows":null,"totals":null}]}`},
	{"empty rows and totals", `{"dataSheets":[{"rows":[],"totals":[]}]}`},
	{"a null row", `{"dataSheets":[{"rows":[null]}]}`},
	{"a row that's a number", `{"dataSheets":[{"rows":[1]}]}`},
	{"rows that are a number", `{"dataSheets":[{"rows":1}]}`},
	{"rows that are a string", `{"dataSheets":[{"rows":"[[1]]"}]}`},
	{"rows that are an object", `{"dataSheets":[{"rows":{}}]}`},
	{"totals that are a number", `{"dataSheets":[{"totals":1}]}`},
	{"null data sheets", `{"dataSheets":null}`},
	{"data sheets that are an object", `{"dataSheets":{}}`},
	{"a data sheet that's a number", `{"dataSheets":[1]}`},
	{"a null data sheet", `{"dataSheets":[null]}`},

	{"an array in a row", `{"dataSheets":[{"rows":[[1],[2,[3]]]}]}`},
	{"an object in a row", `{"dataSheets":[{"rows":[[{"a":1}]]}]}`},
	{"an array in the totals", `{"dataSheets":[{"totals":[[1]]}]}`},
	{"an object in the totals of a second sheet", `{"dataSheets":[{"id":"a"},{"totals":[1,{}]}]}`},

	{"a trailing comma in a row", `{"dataSheets":[{"rows":[[1,]]}]}`},
	{"a trailing comma after a row", `{"dataSheets":[{"rows":[[1],]}]}`},
	{"a leading comma in a row", `{"dataSheets":[{"rows":[[,1]]}]}`},
	{"a missing comma between rows", `{"dataSheets":[{"rows":[[1][2]]}]}`},
	{"a missing comma between cells", `{"dataSheets":[{"rows":[[1 2]]}]}`},
	{"a missing comma between cells after a string", `{"dataSheets":[{"rows":[["a""b"]]}]}`},
	{"a colon in a row", `{"dataSheets":[{"rows":[[1:2]]}]}`},
	{"an unterminated row", `{"dataSheets":[{"rows":[[1`},
	{"an unterminated array of rows", `{"dataSheets":[{"rows":[[1]`},
	{"an unterminated data sheet", `{"dataSheets":[{"rows":[[1]]`},
	{"a trailing comma in a data sheet", `{"dataSheets":[{"rows":[[1]],}]}`},
	{"a missing colon", `{"dataSheets":[{"rows" [[1]]}]}`},
	{"a key that isn't a string", `{"dataSheets":[{rows:[[1]]}]}`},
	{"trailing content", `{"dataSheets":[{"rows":[[1]]}]} x`},
	{"two objects", `{}{}`},
	{"an empty body", ``},
	{"a null body", `null`},
	{"an array body", `[]`},
	{"a byte order mark", "\xef\xbb\xbf{}"},
}

// TestUnmarshalParity checks that Unmarshal decodes each body as protojson does, or rejects it as protojson does.
func TestUnmarshalParity(t *testing.T) {
	for _, tc := range unmarshalCases {
		t.Run(tc.name, func(t *testing.T) {
			checkParity(t, []byte(tc.body))
		})
	}
}

// FuzzUnmarshal checks that Unmarshal decodes bodies as protojson does, or rejects them as protojson does.
func FuzzUnmarshal(f *testing.F) {
	for _, tc := range unmarshalCases {
		f.Add([]byte(tc.body))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		checkParity(t, body)
	})
}

// checkParity checks that Unmarshal decodes body as protojson does: the same request with the same rows and totals,
// cell by cell. Where protojson rejects body, Unmarshal must too; where protojson accepts it, Unmarshal must too,
// unless a row or the totals hold an array or an object.
func checkParity(t *testing.T, body []byte) {
	want := &runtimev1.CanvasWorkbookExportRequest{}
	wantErr := protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, want)
	got, err := Unmarshal(slices.Clone(body))
	if wantErr != nil {
		require.Error(t, err, "protojson rejects the body: %v", wantErr)
		require.True(t, IsValidationError(err), "expected a validation error, got %v", err)
		require.True(t, strings.HasPrefix(err.Error(), "failed to parse request"), err.Error())
		return
	}
	if hasNestedCell(want) {
		require.Error(t, err)
		require.True(t, IsValidationError(err), "expected a validation error, got %v", err)
		require.Contains(t, err.Error(), "holds an array or an object")
		return
	}
	require.NoError(t, err)

	require.Len(t, got.dataSheets, len(want.DataSheets))
	for i, ds := range want.DataSheets {
		g := got.dataSheets[i]
		require.Same(t, got.DataSheets[i], g.WorkbookDataSheet)
		require.Len(t, g.Rows, len(ds.Rows), "rows of data sheet %d", i)
		for j, r := range ds.Rows {
			requireRow(t, r, g.row(j))
		}
		require.Equal(t, ds.Totals != nil, g.Totals != nil, "totals of data sheet %d", i)
		if ds.Totals != nil {
			requireRow(t, ds.Totals, *g.Totals)
		}
	}

	// The rest of the request, without the rows and totals, which the proto of a decoded request doesn't hold.
	rest := proto.Clone(want).(*runtimev1.CanvasWorkbookExportRequest)
	for _, ds := range rest.DataSheets {
		ds.Rows = nil
		ds.Totals = nil
	}
	require.True(t, proto.Equal(rest, got.CanvasWorkbookExportRequest), "want %v\ngot %v", rest, got.CanvasWorkbookExportRequest)
}

// requireRow checks that a decoded row holds the values protojson decodes, cell by cell.
func requireRow(t *testing.T, want *structpb.ListValue, got dataRow) {
	t.Helper()
	require.Equal(t, len(want.Values), got.cellCount())
	cells := got.cells(nil, len(want.Values))
	for k, v := range want.Values {
		c := cells[k]
		switch v := v.Kind.(type) {
		case *structpb.Value_NullValue:
			require.Equal(t, cellNull, c.kind, "cell %d", k)
		case *structpb.Value_BoolValue:
			require.Equal(t, cell{kind: cellBool, boolean: v.BoolValue}, c, "cell %d", k)
		case *structpb.Value_NumberValue:
			require.Equal(t, cellNumber, c.kind, "cell %d", k)
			// Bit for bit, so -0 and 0 differ.
			require.Equal(t, math.Float64bits(v.NumberValue), math.Float64bits(c.number), "cell %d: want %v, got %v", k, v.NumberValue, c.number)
		case *structpb.Value_StringValue:
			require.Equal(t, cell{kind: cellString, str: v.StringValue}, c, "cell %d", k)
		default:
			require.Failf(t, "unexpected value", "cell %d: %v", k, v)
		}
	}
}

// hasNestedCell reports whether a row or the totals of a data sheet of req hold an array or an object.
func hasNestedCell(req *runtimev1.CanvasWorkbookExportRequest) bool {
	nested := func(r *structpb.ListValue) bool {
		for _, v := range r.GetValues() {
			if v.GetListValue() != nil || v.GetStructValue() != nil {
				return true
			}
		}
		return false
	}
	for _, ds := range req.DataSheets {
		if slices.ContainsFunc(ds.Rows, nested) || nested(ds.Totals) {
			return true
		}
	}
	return false
}
