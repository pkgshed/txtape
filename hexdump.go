package txtape

// This file implements the hexdump encoding: the canonical layout that
// "hexdump -C" prints, which encoding/hex.Dump reproduces without the final
// offset line. Each line holds an offset, up to 16 bytes as hexadecimal pairs
// and a printable column between bars. A line of a single "*" stands for
// repetitions of the line before it, up to the offset of the next line, and a
// line of a lone offset gives the total length.

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// hexdumpWidth is the number of bytes that one line of "hexdump -C" holds.
const hexdumpWidth = 16

// defaultHexdumpLimit bounds the content that a hexdump entry may describe.
// A squeezed dump expands without bound relative to its text, so the limit
// keeps a few bytes of archive from allocating gigabytes.
const defaultHexdumpLimit = 256 << 20

// encodeHexdump returns data in the layout of "hexdump -C", including the
// "*" lines that stand for repeated lines.
func encodeHexdump(data []byte) []byte {
	var out bytes.Buffer
	var previous []byte
	isSqueezing := false
	for offset := 0; offset < len(data); offset += hexdumpWidth {
		line := data[offset:min(offset+hexdumpWidth, len(data))]
		if bytes.Equal(line, previous) {
			if !isSqueezing {
				out.WriteString("*\n")
				isSqueezing = true
			}
			continue
		}
		isSqueezing = false
		writeHexdumpLine(&out, offset, line)
		previous = line
	}
	if len(data) > 0 {
		fmt.Fprintf(&out, "%08x\n", len(data))
	}
	return out.Bytes()
}

func writeHexdumpLine(out *bytes.Buffer, offset int, line []byte) {
	fmt.Fprintf(out, "%08x ", offset)
	for i := range hexdumpWidth {
		if i == hexdumpWidth/2 {
			out.WriteByte(' ')
		}
		if i < len(line) {
			fmt.Fprintf(out, " %02x", line[i])
		} else {
			out.WriteString("   ")
		}
	}

	out.WriteString("  |")
	for _, b := range line {
		isPrintable := ' ' <= b && b <= '~'
		if !isPrintable {
			b = '.'
		}
		out.WriteByte(b)
	}
	out.WriteString("|\n")
}

// decodeHexdump reads content in the layout of "hexdump -C". The printable
// column is ignored, so the hexadecimal bytes are the only source of truth.
// Offsets must match the bytes read so far, which catches lines that were
// lost or inserted by hand.
func decodeHexdump(body []byte, firstLine, limit int) ([]byte, error) {
	d := hexdumpDecoder{limit: limit}
	lineNumber := firstLine
	squeezeLine := 0
	for line := range bytes.Lines(body) {
		text := strings.TrimSpace(string(line))
		if err := d.readLine(text); err != nil {
			return nil, &lineError{lineNumber, err}
		}
		if text == "*" {
			squeezeLine = lineNumber
		}
		lineNumber++
	}
	if d.isSqueezed {
		return nil, &lineError{squeezeLine, errors.New(`"*" line needs a following offset line`)}
	}
	return d.data, nil
}

// hexdumpDecoder accumulates content from the lines of a hexdump.
type hexdumpDecoder struct {
	limit      int
	data       []byte
	previous   []byte // the last line of bytes, which a "*" line repeats
	isSqueezed bool   // a "*" line waits for the offset that ends it
	isEnded    bool   // the line with the total length was read
}

func (d *hexdumpDecoder) readLine(text string) error {
	if text == "" {
		return nil
	}
	if d.isEnded {
		return errors.New("content after the final offset line")
	}
	if text == "*" {
		return d.squeeze()
	}

	offset, data, err := parseHexdumpLine(text)
	if err != nil {
		return err
	}
	if err := d.seek(offset); err != nil {
		return err
	}
	if len(data) == 0 {
		d.isEnded = true
		return nil
	}
	return d.append(data)
}

func (d *hexdumpDecoder) squeeze() error {
	if d.previous == nil {
		return errors.New(`"*" line before any bytes`)
	}
	if d.isSqueezed {
		return errors.New(`consecutive "*" lines`)
	}
	d.isSqueezed = true
	return nil
}

// seek checks that offset continues the content, and expands a pending "*"
// line up to it.
func (d *hexdumpDecoder) seek(offset uint64) error {
	current := uint64(len(d.data))
	if !d.isSqueezed {
		if offset != current {
			return fmt.Errorf("offset %08x, want %08x", offset, current)
		}
		return nil
	}

	d.isSqueezed = false
	width := uint64(len(d.previous))
	isWholeRepetition := offset > current && (offset-current)%width == 0
	if !isWholeRepetition {
		return fmt.Errorf(`offset %08x does not follow "*" by whole lines of %d bytes`, offset, width)
	}
	if offset > uint64(d.limit) {
		return fmt.Errorf("content exceeds %d bytes", d.limit)
	}
	for range (offset - current) / width {
		d.data = append(d.data, d.previous...)
	}
	return nil
}

func (d *hexdumpDecoder) append(data []byte) error {
	if len(d.data)+len(data) > d.limit {
		return fmt.Errorf("content exceeds %d bytes", d.limit)
	}
	d.data = append(d.data, data...)
	d.previous = data
	return nil
}

// parseHexdumpLine splits a hexdump line into its offset and its bytes. A
// line with an offset alone yields no bytes.
func parseHexdumpLine(text string) (uint64, []byte, error) {
	hexColumn, _, hasPrintableColumn := strings.Cut(text, "|")
	fields := strings.Fields(hexColumn)
	if len(fields) == 0 {
		return 0, nil, fmt.Errorf("line %q has no offset", text)
	}

	offset, err := strconv.ParseUint(fields[0], 16, 64)
	if err != nil {
		return 0, nil, fmt.Errorf("invalid offset %q", fields[0])
	}
	if hasPrintableColumn && len(fields) == 1 {
		return 0, nil, fmt.Errorf("line at offset %s has no bytes", fields[0])
	}

	data := make([]byte, 0, len(fields)-1)
	for _, pair := range fields[1:] {
		b, err := strconv.ParseUint(pair, 16, 8)
		if len(pair) != 2 || err != nil {
			return 0, nil, fmt.Errorf("invalid byte %q", pair)
		}
		data = append(data, byte(b))
	}
	return offset, data, nil
}
