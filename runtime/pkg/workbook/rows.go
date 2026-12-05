package workbook

import (
	"strconv"
	"strings"
)

// dataRow holds the cells of a row of a data sheet, encoded back to back.
// A cell is a tag byte, which holds its kind and, if it fits, its length, followed by its bytes:
// a string's bytes, or a number's JSON text, which is parsed when the cell is read.
// So a row takes no more memory than its JSON in the body, give or take a few bytes for long values,
// where protojson's structpb values take tens of bytes per cell.
// The rows of a data sheet are substrings of one string (see decoder.dataRows).
type dataRow string

// Tags of the cells of a row. The two high bits hold the kind.
// The six low bits hold a null's or a bool's literal, or the length of a number or a string below tagLongLength;
// for longer ones, four bytes after the tag hold the length, little-endian.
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
		start, end := r.value(i)
		// The decoder checked that the number parses.
		f, _ := strconv.ParseFloat(string(r[start:end]), 64)
		return cell{kind: cellNumber, number: f}, end
	case tagString:
		start, end := r.value(i)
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
	if r[i]&tagKindMask == 0 {
		return i + 1
	}
	_, end := r.value(i)
	return end
}

// value returns the bytes of the number or string whose tag is at byte i of the row.
func (r dataRow) value(i int) (start, end int) {
	n := int(r[i] &^ tagKindMask)
	if n < tagLongLength {
		return i + 1, i + 1 + n
	}
	n = int(r[i+1]) | int(r[i+2])<<8 | int(r[i+3])<<16 | int(r[i+4])<<24
	return i + 5, i + 5 + n
}

// writeTag writes the tag of a number or string of n bytes to b, and returns the bytes it wrote.
func writeTag(b *strings.Builder, kind byte, n int) int {
	if b == nil {
		return tagSize(n)
	}
	if n < tagLongLength {
		b.WriteByte(kind | byte(n))
		return 1
	}
	b.WriteByte(kind | tagLongLength)
	b.WriteByte(byte(n))
	b.WriteByte(byte(n >> 8))
	b.WriteByte(byte(n >> 16))
	b.WriteByte(byte(n >> 24))
	return 5
}

// tagSize returns the size of the tag of a number or string of n bytes.
func tagSize(n int) int {
	if n < tagLongLength {
		return 1
	}
	return 5
}
