package workbook

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// Request is a workbook export request, decoded from the body the browser sends (see Unmarshal).
// It keeps the proto to itself, so its data sheets stay the ones Unmarshal decoded the rows of.
// Write rejects a Request that Unmarshal didn't make.
type Request struct {
	pb *runtimev1.CanvasWorkbookExportRequest
	// The request's data sheets, in order, with their rows and totals, which the proto's data sheets don't hold.
	dataSheets []*dataSheet
}

// Canvas returns the name of the canvas the request exports.
func (r *Request) Canvas() string {
	return r.pb.GetCanvas()
}

// Title returns the title of the workbook, which can be empty.
func (r *Request) Title() string {
	return r.pb.GetMeta().GetTitle()
}

// dataSheet is a data sheet of a request with its rows and totals.
// Rows and Totals take the place of the proto's, which are empty.
type dataSheet struct {
	*runtimev1.WorkbookDataSheet
	// The cells of the rows, back to back (see dataRow).
	rowData string
	// Rows holds the end of each row in rowData, so len(Rows) is the number of rows; row returns a row.
	// An end takes 4 bytes where a string for each row would take 16, more than most rows' cells.
	Rows   []uint32
	Totals *dataRow
}

// row returns the i-th row of the sheet.
func (ds *dataSheet) row(i int) dataRow {
	var start uint32
	if i > 0 {
		start = ds.Rows[i-1]
	}
	return dataRow(ds.rowData[start:ds.Rows[i]])
}

// Unmarshal decodes a request from its protojson encoding, the body the browser sends.
// Protojson holds every JSON value as a Go struct of tens of bytes, so the data rows, most of a large body,
// would decode to many times its size; Unmarshal decodes them itself, to about their size in the body (see dataRow),
// and protojson decodes the rest. It accepts what protojson accepts, except a data row holding an array or an object,
// which the browser never sends.
// Outside the rows it counts the body's values, object keys and objects, and rejects a body with more than a request
// at the caps holds (see maxJSONValues), since protojson decodes those parts.
// It overwrites body as it takes the rows out, and returns a ValidationError for a body it rejects or can't decode.
func Unmarshal(body []byte) (*Request, error) {
	d := &decoder{body: body}
	if err := d.scan(); err != nil {
		return nil, err
	}
	pb := &runtimev1.CanvasWorkbookExportRequest{}
	// Unknown fields are ignored like on the gRPC-gateway routes, so a UI shipped ahead of the runtime can still export.
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(d.remainder(), pb); err != nil {
		return nil, validationErrorf("failed to parse request: %s", err)
	}
	// Protojson rejects a data sheet that isn't an object and a second array of data sheets,
	// so its data sheets are the ones the decoder took the rows of.
	if len(pb.DataSheets) != len(d.sheets) {
		return nil, validationErrorf("failed to parse request: found %d data sheets, decoded the rows of %d", len(pb.DataSheets), len(d.sheets))
	}
	req := &Request{pb: pb, dataSheets: d.sheets}
	for i, ds := range pb.DataSheets {
		// The totals were left as an empty array.
		ds.Totals = nil
		d.sheets[i].WorkbookDataSheet = ds
	}
	return req, nil
}

// decoder takes the data rows out of a body before protojson decodes the rest of it.
// It walks the body's top-level object and its data sheets, decodes their rows and totals, and skips everything else,
// counting it. It decodes the rows as protojson's JSON decoder does, and checks the rest only as far as it needs
// to find the rows: protojson checks the rest, which the decoder leaves as it is.
type decoder struct {
	body []byte
	pos  int
	// The data sheets of the body's data sheet array, with their rows and totals.
	sheets []*dataSheet
	// The spans of the body that held the rows and totals, in order; protojson reads each as an empty array.
	spans []span
	// The values and object keys, and the objects, outside the rows, the totals and the row number formats,
	// counted as an upper bound: every value or key but the first follows a comma, a colon or an opening bracket.
	values, objects int
	// The rows and cells of the data sheets, and their row number formats.
	rows, cells, rowNumberFormats int
}

type span struct {
	start, end int
}

// scan walks the body's top-level object, decoding the rows and totals of its data sheets.
func (d *decoder) scan() error {
	d.values = 1
	d.space()
	err := d.object(func(key []byte) error {
		if (string(key) == "dataSheets" || string(key) == "data_sheets") && d.peek() == '[' {
			return d.dataSheets()
		}
		return d.skip()
	})
	if err != nil {
		return err
	}
	return d.checkCounts()
}

// dataSheets walks the array of data sheets at d.pos, decoding their rows and totals.
func (d *decoder) dataSheets() error {
	// A second array of data sheets is a duplicate field, which protojson rejects.
	d.sheets = d.sheets[:0]
	return d.array(&d.values, func(index int) error {
		if err := d.checkCounts(); err != nil {
			return err
		}
		if d.peek() != '{' {
			// Protojson rejects a data sheet that isn't an object.
			return d.skip()
		}
		ds := &dataSheet{}
		d.sheets = append(d.sheets, ds)
		return d.object(func(key []byte) error {
			var err error
			switch {
			case string(key) == "rows" && d.peek() == '[':
				ds.rowData, ds.Rows, err = d.dataRows(index)
			case string(key) == "totals" && d.peek() == '[':
				ds.Totals, err = d.totals(index)
			case (string(key) == "rowNumberFormats" || string(key) == "row_number_formats") && d.peek() == '[':
				// Every row may have a number format, so the formats are counted with the rows rather than the other values.
				err = d.array(&d.rowNumberFormats, func(int) error {
					if d.rowNumberFormats > MaxCells {
						return validationErrorf("the data sheets have more than %d row number formats", MaxCells)
					}
					return d.skip()
				})
			default:
				// Protojson rejects rows or totals that aren't arrays or null.
				err = d.skip()
			}
			return err
		})
	})
}

// dataRows decodes the array of rows at d.pos for the data sheet at index sheet,
// and returns their cells and the end of each row in them (see dataSheet).
// It checks the rows and measures their encoding first, so it encodes them into one string of exactly their size.
func (d *decoder) dataRows(sheet int) (string, []uint32, error) {
	start := d.pos
	n, cells, size, err := d.scanRows(sheet, nil, nil)
	if err != nil {
		return "", nil, err
	}
	end := d.pos
	d.pos = start
	var b strings.Builder
	b.Grow(size)
	ends := make([]uint32, 0, n)
	if _, _, _, err := d.scanRows(sheet, &b, &ends); err != nil {
		return "", nil, err
	}
	d.rows += n
	d.cells += cells
	d.spans = append(d.spans, span{start, end})
	return b.String(), ends, nil
}

// totals decodes the totals row at d.pos for the data sheet at index sheet, like dataRows.
func (d *decoder) totals(sheet int) (*dataRow, error) {
	start := d.pos
	cells, size, err := d.row(sheet, -1, nil, MaxCells-d.cells)
	if err != nil {
		return nil, err
	}
	end := d.pos
	d.pos = start
	var b strings.Builder
	b.Grow(size)
	if _, _, err := d.row(sheet, -1, &b, MaxCells); err != nil {
		return nil, err
	}
	d.cells += cells
	d.spans = append(d.spans, span{start, end})
	r := dataRow(b.String())
	return &r, nil
}

// scanRows decodes the array of rows at d.pos, and returns the number of rows and cells and the size of their encoding.
// With b nil, it only checks and measures the rows; otherwise it writes them to b and appends the end of each to ends.
// The rows and cells of the request are capped at MaxCells: validate rejects a request with more,
// since every row takes at least one cell, and stopping here bounds what the decoder holds.
func (d *decoder) scanRows(sheet int, b *strings.Builder, ends *[]uint32) (n, cells, size int, err error) {
	d.pos++ // [
	d.space()
	if d.peek() == ']' {
		d.pos++
		return 0, 0, 0, nil
	}
	for {
		if d.peek() != '[' {
			return 0, 0, 0, d.syntaxError("a data row must be an array")
		}
		c, s, err := d.row(sheet, n, b, MaxCells-d.cells-cells)
		if err != nil {
			return 0, 0, 0, err
		}
		n++
		cells += c
		size += s
		if b != nil {
			// The body is under 4 GB, so the rows' encoding is too.
			*ends = append(*ends, uint32(size))
		}
		if d.rows+n > MaxCells || d.cells+cells > MaxCells {
			return 0, 0, 0, errTooManyCells()
		}
		d.space()
		switch d.peek() {
		case ',':
			d.pos++
			d.space()
		case ']':
			d.pos++
			return n, cells, size, nil
		default:
			return 0, 0, 0, d.syntaxError("expected , or ] after a data row")
		}
	}
}

// row decodes the row at d.pos, the index-th of the data sheet at index sheet (-1 for its totals),
// and returns its number of cells and the size of their encoding. With b non-nil, it writes the cells to b.
// It stops at the first cell past maxCells.
func (d *decoder) row(sheet, index int, b *strings.Builder, maxCells int) (cells, size int, err error) {
	d.pos++ // [
	d.space()
	if d.peek() == ']' {
		d.pos++
		return 0, 0, nil
	}
	for {
		s, err := d.cell(sheet, index, b)
		if err != nil {
			return 0, 0, err
		}
		cells++
		size += s
		if cells > maxCells {
			return 0, 0, errTooManyCells()
		}
		d.space()
		switch d.peek() {
		case ',':
			d.pos++
			d.space()
		case ']':
			d.pos++
			return cells, size, nil
		default:
			return 0, 0, d.syntaxError("expected , or ] after a cell")
		}
	}
}

// cell decodes the cell at d.pos as protojson decodes a google.protobuf.Value, and returns the size of its encoding.
// With b non-nil, it writes the cell to b. A cell holding an array or an object is rejected:
// the browser sends cells as scalars, and protojson would hold every value in them as a struct.
func (d *decoder) cell(sheet, index int, b *strings.Builder) (int, error) {
	in := d.body[d.pos:]
	if len(in) == 0 {
		return 0, d.syntaxError("unexpected end of the body")
	}
	switch c := in[0]; {
	case c == '"':
		n, size, err := decodeString(in, nil)
		if err != nil {
			return 0, d.syntaxError(err.Error())
		}
		t := writeStringTag(b, n)
		if b != nil {
			_, _, _ = decodeString(in, b)
		}
		d.pos += size
		return t + n, nil
	case c == '-' || '0' <= c && c <= '9':
		n, ok := parseNumber(in)
		if !ok {
			return 0, d.syntaxError("invalid number")
		}
		if b != nil {
			// Protojson rejects a number that doesn't parse as a float64, like 1e400.
			f, err := strconv.ParseFloat(string(in[:n]), 64)
			if err != nil {
				return 0, d.syntaxError("invalid number " + string(in[:n]))
			}
			writeNumber(b, f)
		}
		d.pos += n
		return numberSize, nil
	case c == 'n' && matchLiteral(in, "null"):
		return d.literal(b, tagNull, len("null")), nil
	case c == 't' && matchLiteral(in, "true"):
		return d.literal(b, tagTrue, len("true")), nil
	case c == 'f' && matchLiteral(in, "false"):
		return d.literal(b, tagFalse, len("false")), nil
	case c == '[' || c == '{':
		if index < 0 {
			return 0, validationErrorf("failed to parse request: a cell of the totals of data sheet %d holds an array or an object, which a workbook cell can't hold", sheet+1)
		}
		return 0, validationErrorf("failed to parse request: a cell of row %d of data sheet %d holds an array or an object, which a workbook cell can't hold", index+1, sheet+1)
	default:
		return 0, d.syntaxError("invalid value")
	}
}

func (d *decoder) literal(b *strings.Builder, tag byte, n int) int {
	if b != nil {
		b.WriteByte(tag)
	}
	d.pos += n
	return 1
}

// object walks the object at d.pos, calling member with each key once d.pos is at its value.
// member must leave d.pos after the value.
// It checks the counts before each member, so a key repeated over the body, like an empty "rows" or "totals",
// can't grow what the decoder holds past what the caps allow.
func (d *decoder) object(member func(key []byte) error) error {
	if d.peek() != '{' {
		return d.syntaxError("expected an object")
	}
	d.pos++
	d.values++
	d.objects++
	d.space()
	if d.peek() == '}' {
		d.pos++
		return nil
	}
	for {
		key, err := d.key()
		if err != nil {
			return err
		}
		d.space()
		if d.peek() != ':' {
			return d.syntaxError("expected : after a key")
		}
		d.pos++
		d.values++
		d.space()
		if err := d.checkCounts(); err != nil {
			return err
		}
		if err := member(key); err != nil {
			return err
		}
		d.space()
		switch d.peek() {
		case ',':
			d.pos++
			d.values++
			d.space()
		case '}':
			d.pos++
			return nil
		default:
			return d.syntaxError("expected , or } after a value")
		}
	}
}

// array walks the array at d.pos, calling element with the index of each element once d.pos is at it,
// and counting the elements in count. element must leave d.pos after the element.
func (d *decoder) array(count *int, element func(index int) error) error {
	d.pos++ // [
	d.space()
	if d.peek() == ']' {
		d.pos++
		return nil
	}
	*count++
	for i := 0; ; i++ {
		if err := element(i); err != nil {
			return err
		}
		d.space()
		switch d.peek() {
		case ',':
			d.pos++
			*count++
			d.space()
		case ']':
			d.pos++
			return nil
		default:
			return d.syntaxError("expected , or ] after a value")
		}
	}
}

// key decodes the key at d.pos. Without escapes, a key is its bytes in the body.
func (d *decoder) key() ([]byte, error) {
	in := d.body[d.pos:]
	if len(in) == 0 || in[0] != '"' {
		return nil, d.syntaxError("expected a key")
	}
	_, size, err := decodeString(in, nil)
	if err != nil {
		return nil, d.syntaxError(err.Error())
	}
	d.pos += size
	if raw := in[1 : size-1]; bytes.IndexByte(raw, '\\') < 0 {
		return raw, nil
	}
	var b strings.Builder
	_, _, _ = decodeString(in, &b)
	return []byte(b.String()), nil
}

// skip skips the value at d.pos, counting the values, keys and objects in it.
// It follows strings and brackets, which is all it takes to find the end of a valid value; protojson checks the rest.
func (d *decoder) skip() error {
	switch c := d.peek(); c {
	case '"':
		end := skipString(d.body, d.pos)
		if end < 0 {
			return d.syntaxError("unterminated string")
		}
		d.pos = end
		return nil
	case '[', '{':
	default:
		// A number or a literal, which ends at a structural character or whitespace.
		for ; d.pos < len(d.body); d.pos++ {
			switch d.body[d.pos] {
			case ',', ':', '[', ']', '{', '}', '"', ' ', '\t', '\n', '\r':
				return nil
			}
		}
		return nil
	}
	depth := 0
	for d.pos < len(d.body) {
		switch c := d.body[d.pos]; c {
		case '"':
			end := skipString(d.body, d.pos)
			if end < 0 {
				return d.syntaxError("unterminated string")
			}
			d.pos = end
			continue
		case '[', '{':
			depth++
			d.values++
			if c == '{' {
				d.objects++
			}
		case ']', '}':
			depth--
			if depth == 0 {
				d.pos++
				return nil
			}
		case ',', ':':
			d.values++
		}
		if d.values > maxJSONValues || d.objects > maxJSONObjects {
			return d.checkCounts()
		}
		d.pos++
	}
	return d.syntaxError("unexpected end of the body")
}

// checkCounts rejects a body with more values, keys or objects outside its rows than a request at the caps holds.
func (d *decoder) checkCounts() error {
	if d.values > maxJSONValues {
		return validationErrorf("the request holds more than %d values and keys besides its data rows", maxJSONValues)
	}
	if d.objects > maxJSONObjects {
		return validationErrorf("the request holds more than %d objects", maxJSONObjects)
	}
	return nil
}

// remainder returns the body with the rows and totals the decoder took out each left as an empty array.
// It blanks what is between their brackets in place with a space for each character, keeping the line breaks,
// so protojson's errors give the lines and columns of the body, which count characters.
func (d *decoder) remainder() []byte {
	// The body only shrinks, so it is written in place behind where it is read.
	w, r := 0, 0
	for _, s := range d.spans {
		w += copy(d.body[w:], d.body[r:s.start+1])
		for _, c := range d.body[s.start+1 : s.end-1] {
			switch {
			case c == '\n':
				d.body[w] = '\n'
			case c&0xC0 == 0x80:
				// A UTF-8 continuation byte, of a character already blanked: the decoder checked the rows are UTF-8.
				continue
			default:
				d.body[w] = ' '
			}
			w++
		}
		r = s.end - 1
	}
	w += copy(d.body[w:], d.body[r:])
	return d.body[:w]
}

func (d *decoder) peek() byte {
	if d.pos < len(d.body) {
		return d.body[d.pos]
	}
	return 0
}

// space skips the whitespace protojson skips.
func (d *decoder) space() {
	for d.pos < len(d.body) {
		switch d.body[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

// syntaxError reports an error at d.pos by line and column, as protojson reports its own, counting columns in runes.
func (d *decoder) syntaxError(msg string) error {
	b := d.body[:min(d.pos, len(d.body))]
	line := bytes.Count(b, []byte{'\n'}) + 1
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[i+1:]
	}
	return validationErrorf("failed to parse request: syntax error (line %d:%d): %s", line, utf8.RuneCount(b)+1, msg)
}

func errTooManyCells() error {
	return validationErrorf("the data sheets hold more than %d cells", MaxCells)
}

// decodeString decodes the JSON string at the start of in, as protojson's JSON decoder does:
// it rejects invalid UTF-8, control characters, unknown escapes and unpaired surrogates.
// It returns the length of the decoded string and of the JSON string, and writes the decoded string to b unless b is nil.
func decodeString(in []byte, b *strings.Builder) (n, size int, err error) {
	i := 1
	for i < len(in) {
		switch c := in[i]; {
		case c == '"':
			return n, i + 1, nil
		case c == '\\':
			if i+1 >= len(in) {
				return 0, 0, jsonError("unexpected end of the body")
			}
			var r rune
			switch e := in[i+1]; e {
			case '"', '\\', '/':
				r = rune(e)
			case 'b':
				r = '\b'
			case 'f':
				r = '\f'
			case 'n':
				r = '\n'
			case 'r':
				r = '\r'
			case 't':
				r = '\t'
			case 'u':
				if i+6 > len(in) {
					return 0, 0, jsonError("unexpected end of the body")
				}
				v, ok := hex4(in[i+2 : i+6])
				if !ok {
					return 0, 0, jsonError("invalid escape " + string(in[i:i+6]))
				}
				r = rune(v)
				if utf16.IsSurrogate(r) {
					if i+12 > len(in) {
						return 0, 0, jsonError("unexpected end of the body")
					}
					v, ok := hex4(in[i+8 : i+12])
					r = utf16.DecodeRune(r, rune(v))
					if in[i+6] != '\\' || in[i+7] != 'u' || r == unicode.ReplacementChar || !ok {
						return 0, 0, jsonError("invalid escape " + string(in[i+6:i+12]))
					}
					i += 6
				}
				i += 4
			default:
				return 0, 0, jsonError("invalid escape " + string(in[i:i+2]))
			}
			i += 2
			if b != nil {
				b.WriteRune(r)
			}
			n += utf8.RuneLen(r)
		case c < ' ':
			return 0, 0, jsonError("invalid character " + strconv.Quote(string(c)) + " in a string")
		default:
			// A run of characters that need no escape.
			j := i
			for j < len(in) {
				c := in[j]
				if c >= utf8.RuneSelf {
					r, w := utf8.DecodeRune(in[j:])
					if r == utf8.RuneError && w == 1 {
						return 0, 0, jsonError("invalid UTF-8 in a string")
					}
					j += w
					continue
				}
				if c < ' ' || c == '"' || c == '\\' {
					break
				}
				j++
			}
			if b != nil {
				b.Write(in[i:j])
			}
			n += j - i
			i = j
		}
	}
	return 0, 0, jsonError("unexpected end of the body")
}

type jsonError string

func (e jsonError) Error() string {
	return string(e)
}

// hex4 parses four hex digits, as strconv.ParseUint(s, 16, 16) does.
func hex4(s []byte) (uint16, bool) {
	var v uint16
	for _, c := range s {
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c = c - 'a' + 10
		case 'A' <= c && c <= 'F':
			c = c - 'A' + 10
		default:
			return 0, false
		}
		v = v<<4 | uint16(c)
	}
	return v, true
}

// parseNumber returns the length of the JSON number at the start of in, as protojson's JSON decoder reads it:
// an optional minus, an integer without leading zeros, an optional fraction and an optional exponent,
// followed by a delimiter. Like protojson, it takes an exponent without digits, which strconv.ParseFloat then rejects.
func parseNumber(in []byte) (int, bool) {
	s := in
	n := 0
	if len(s) > 0 && s[0] == '-' {
		s, n = s[1:], n+1
	}
	switch {
	case len(s) == 0:
		return 0, false
	case s[0] == '0':
		s, n = s[1:], n+1
	case '1' <= s[0] && s[0] <= '9':
		for len(s) > 0 && '0' <= s[0] && s[0] <= '9' {
			s, n = s[1:], n+1
		}
	default:
		return 0, false
	}
	if len(s) >= 2 && s[0] == '.' && '0' <= s[1] && s[1] <= '9' {
		s, n = s[2:], n+2
		for len(s) > 0 && '0' <= s[0] && s[0] <= '9' {
			s, n = s[1:], n+1
		}
	}
	if len(s) >= 2 && (s[0] == 'e' || s[0] == 'E') {
		s, n = s[1:], n+1
		if s[0] == '+' || s[0] == '-' {
			s, n = s[1:], n+1
			if len(s) == 0 {
				return 0, false
			}
		}
		for len(s) > 0 && '0' <= s[0] && s[0] <= '9' {
			s, n = s[1:], n+1
		}
	}
	if n < len(in) && isNotDelim(in[n]) {
		return 0, false
	}
	return n, true
}

// matchLiteral reports whether in starts with the literal lit followed by a delimiter, as protojson's JSON decoder reads it.
func matchLiteral(in []byte, lit string) bool {
	return bytes.HasPrefix(in, []byte(lit)) && (len(in) == len(lit) || !isNotDelim(in[len(lit)]))
}

// isNotDelim reports whether c may continue a number or a literal, as protojson's JSON decoder has it.
func isNotDelim(c byte) bool {
	return c == '-' || c == '+' || c == '.' || c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// skipString returns the offset after the JSON string that starts at in[i], or -1 if it doesn't end.
func skipString(in []byte, i int) int {
	for j := i + 1; ; {
		k := bytes.IndexByte(in[j:], '"')
		if k < 0 {
			return -1
		}
		j += k
		// An odd number of backslashes before the quote escapes it.
		backslashes := 0
		for m := j - 1; m > i && in[m] == '\\'; m-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return j + 1
		}
		j++
	}
}
