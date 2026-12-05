package workbook

import (
	"encoding/binary"
	"math"
	"strings"
)

// dataRow holds the cells of a row of a data sheet, encoded back to back.
// A cell is a tag byte, which holds its kind, followed by its value:
// nothing for a null or a bool, the 8 bytes of a number's float64, or a string's length, if it doesn't fit the tag, and bytes.
// So a row takes about as much memory as its JSON in the body, where protojson's structpb values take tens of bytes per cell,
// and its numbers are parsed once, when the body is decoded.
// The rows of a data sheet are substrings of one string (see dataSheet).
type dataRow string

// Tags of the cells of a row. The two high bits hold the kind.
// The six low bits hold a null's or a bool's literal, or the length of a string below tagLongLength;
// for a longer one, four bytes after the tag hold the length, little-endian.
// A number's tag is followed by its float64 bits, little-endian.
const (
	tagNull       = 0x00
	tagFalse      = 0x01
	tagTrue       = 0x02
	tagNumber     = 0x40
	tagString     = 0x80
	tagKindMask   = 0xC0
	tagLongLength = 0x3F
)

// cellKind is the kind of value a cell of a data row holds.
type cellKind uint8

const (
	// cellMissing is a cell past the end of a row that's shorter than its sheet.
	cellMissing cellKind = iota
	cellNull
	cellBool
	cellNumber
	cellString
)

// cell is a cell of a data row, decoded from its dataRow. A row holds no arrays or objects (see decoder.cell).
type cell struct {
	kind    cellKind
	boolean bool
	number  float64
	str     string
}

// rowValue returns the cell of a row in the given column, or a missing cell when the row is shorter.
// It walks the row's earlier cells; to read every cell of a row, use dataRow.cells.
func rowValue(r dataRow, j int) cell {
	i := 0
	for ; j > 0 && i < len(r); j-- {
		i = r.next(i)
	}
	if i >= len(r) {
		return cell{}
	}
	c, _ := r.at(i)
	return c
}

// cells appends the row's first n cells to dst, with missing cells past the end of the row.
func (r dataRow) cells(dst []cell, n int) []cell {
	for i := 0; i < len(r) && n > 0; n-- {
		var c cell
		c, i = r.at(i)
		dst = append(dst, c)
	}
	for ; n > 0; n-- {
		dst = append(dst, cell{})
	}
	return dst
}

// cellCount returns the number of cells of the row.
func (r dataRow) cellCount() int {
	n := 0
	for i := 0; i < len(r); i = r.next(i) {
		n++
	}
	return n
}

// at decodes the cell that starts at byte i of the row, and returns it with the offset of the next one.
func (r dataRow) at(i int) (cell, int) {
	tag := r[i]
	switch tag & tagKindMask {
	case tagNumber:
		bits := binary.LittleEndian.Uint64([]byte(r[i+1 : i+numberSize]))
		return cell{kind: cellNumber, number: math.Float64frombits(bits)}, i + numberSize
	case tagString:
		start, end := r.str(i)
		return cell{kind: cellString, str: string(r[start:end])}, end
	}
	switch tag {
	case tagFalse:
		return cell{kind: cellBool}, i + 1
	case tagTrue:
		return cell{kind: cellBool, boolean: true}, i + 1
	default:
		return cell{kind: cellNull}, i + 1
	}
}

// next returns the offset of the cell after the one that starts at byte i of the row.
func (r dataRow) next(i int) int {
	switch r[i] & tagKindMask {
	case tagNumber:
		return i + numberSize
	case tagString:
		_, end := r.str(i)
		return end
	default:
		return i + 1
	}
}

// str returns the bytes of the string whose tag is at byte i of the row.
func (r dataRow) str(i int) (start, end int) {
	n := int(r[i] &^ tagKindMask)
	if n < tagLongLength {
		return i + 1, i + 1 + n
	}
	n = int(binary.LittleEndian.Uint32([]byte(r[i+1 : i+5])))
	return i + 5, i + 5 + n
}

// numberSize is the size of a number cell: its tag and its float64 bits.
const numberSize = 9

// writeNumber writes a number cell to b.
func writeNumber(b *strings.Builder, f float64) {
	var buf [numberSize]byte
	buf[0] = tagNumber
	binary.LittleEndian.PutUint64(buf[1:], math.Float64bits(f))
	b.Write(buf[:])
}

// writeStringTag writes the tag of a string cell of n bytes to b, unless b is nil, and returns the tag's size.
func writeStringTag(b *strings.Builder, n int) int {
	if n < tagLongLength {
		if b != nil {
			b.WriteByte(tagString | byte(n))
		}
		return 1
	}
	if b != nil {
		var buf [5]byte
		buf[0] = tagString | tagLongLength
		// The body is under 4 GB, so the string is too.
		binary.LittleEndian.PutUint32(buf[1:], uint32(n))
		b.Write(buf[:])
	}
	return 5
}
