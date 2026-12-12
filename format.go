package txtape

import (
	"bytes"
	"cmp"
	"fmt"
	"strings"
)

// Format returns the serialized form of a.
//
// Format writes only archives that Parse reads back into an equal Archive, so
// it reports an error instead of writing an entry that Parse would reject or
// read differently. The common cause is content with a line that starts with
// the delimiter; choose another Delimiter or a binary Encoding for it.
//
// Attributes appear in a fixed order and only where they differ from their
// default. A description without a final newline receives one.
func Format(a *Archive) ([]byte, error) {
	if a.Delimiter != "" {
		if err := checkDelimiter(a.Delimiter); err != nil {
			return nil, err
		}
	}
	delimiter := cmp.Or(a.Delimiter, DefaultDelimiter)

	var out bytes.Buffer
	writeHeader(&out, a.Delimiter)
	if err := writeDescription(&out, a.Description, delimiter); err != nil {
		return nil, err
	}
	for _, f := range a.Files {
		if err := writeEntry(&out, f, delimiter); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

func writeHeader(out *bytes.Buffer, delimiter string) {
	out.WriteString(headerMagic + formatVersion)
	if delimiter != "" {
		out.WriteString(" " + attrDelimiter + "=" + formatValue(delimiter))
	}
	out.WriteByte('\n')
}

func writeDescription(out *bytes.Buffer, description, delimiter string) error {
	if description != "" && !strings.HasSuffix(description, "\n") {
		description += "\n"
	}
	if line, found := findMarker([]byte(description), delimiter); found {
		return fmt.Errorf("description line %d would read as a marker for delimiter %q", line, delimiter)
	}
	out.WriteString(description)
	return nil
}

func writeEntry(out *bytes.Buffer, f File, delimiter string) error {
	if err := checkFile(f); err != nil {
		return err
	}
	body := encodeBody(f)
	if line, found := findMarker(body, delimiter); found {
		return fmt.Errorf("entry %q: content line %d would read as a marker for delimiter %q",
			f.Name, line, delimiter)
	}

	out.WriteString(delimiter + " " + formatValue(f.Name))
	for _, attribute := range markerAttributes(f) {
		out.WriteString(", " + attribute)
	}
	out.WriteByte('\n')
	out.Write(body)
	return nil
}

// markerAttributes returns the key=value attributes that describe f, leaving
// out those that hold their default.
func markerAttributes(f File) []string {
	var attributes []string
	if f.Type != TypeFile {
		attributes = append(attributes, attrType+"="+f.Type.String())
	}
	if f.Mode != 0 {
		attributes = append(attributes, fmt.Sprintf("%s=%04o", attrMode, uint32(f.Mode)))
	}
	if f.Encoding != EncodingPlaintext {
		attributes = append(attributes, attrEncoding+"="+f.Encoding.String())
	}
	if lacksFinalNewline(f) {
		attributes = append(attributes, attrFinalNewline+"=false")
	}
	return attributes
}

// findMarker returns the 1-based number of the first line in text that Parse
// would read as a marker.
func findMarker(text []byte, delimiter string) (int, bool) {
	lineNumber := 0
	for line := range bytes.Lines(text) {
		lineNumber++
		if isMarker(line, delimiter) {
			return lineNumber, true
		}
	}
	return 0, false
}
