package txtape

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The header line that starts every archive.
const (
	headerMagic   = "#!txtape/"
	formatVersion = "v1"
)

// Attribute names of header and marker lines.
const (
	attrDelimiter    = "delimiter"
	attrType         = "type"
	attrMode         = "mode"
	attrEncoding     = "encoding"
	attrFinalNewline = "final-newline"
)

// entryAttributes lists the attributes that each entry type accepts.
var entryAttributes = map[Type][]string{
	TypeFile:    {attrType, attrMode, attrEncoding, attrFinalNewline},
	TypeDir:     {attrType, attrMode},
	TypeSymlink: {attrType},
}

// A ParseError reports a malformed archive and the line where it was found.
type ParseError struct {
	// File is the path that ParseFile read, or empty for Parse.
	File string

	// Line is the 1-based number of the offending line.
	Line int

	// Err describes the problem.
	Err error
}

// Error returns the problem prefixed with its location, in the "file:line"
// form that editors and terminals recognize.
func (e *ParseError) Error() string {
	if e.File == "" {
		return fmt.Sprintf("line %d: %v", e.Line, e.Err)
	}
	return fmt.Sprintf("%s:%d: %v", e.File, e.Line, e.Err)
}

// Unwrap returns the underlying problem.
func (e *ParseError) Unwrap() error { return e.Err }

// Parse parses the serialized form of an archive.
//
// Parse checks the syntax of the archive and every entry on its own: names,
// attributes and content. It does not check how entries relate to each other,
// such as duplicate names. [Archive.FS] reports those.
//
// Errors are of type *ParseError. A missing newline at the end of data is
// treated as present.
func Parse(data []byte) (*Archive, error) {
	return parse("", data, defaultHexdumpLimit)
}

// ParseFile reads and parses the named archive. A *ParseError it returns names
// the file.
func ParseFile(name string) (*Archive, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return parse(name, data, defaultHexdumpLimit)
}

func parse(file string, data []byte, hexdumpLimit int) (*Archive, error) {
	p := parser{file: file, hexdumpLimit: hexdumpLimit}
	if err := p.run(withFinalNewline(data)); err != nil {
		return nil, err
	}
	return &p.archive, nil
}

// withFinalNewline returns data ending with a newline, so that every line,
// including the last one, is terminated.
func withFinalNewline(data []byte) []byte {
	if len(data) == 0 || data[len(data)-1] == '\n' {
		return data
	}
	return append(bytes.Clone(data), '\n')
}

// parser reads an archive line by line. Lines between two markers form the
// body of the entry above them. Lines before the first marker form the
// description.
type parser struct {
	file         string
	hexdumpLimit int
	delimiter    string
	archive      Archive

	entry     *entryHeader // entry whose body is being read; nil in the description
	bodyStart int          // byte offset of the current body
	bodyLine  int          // line number of the first line of the current body
}

func (p *parser) run(data []byte) error {
	header, _, _ := bytes.Cut(data, []byte("\n"))
	if err := p.readHeader(string(header)); err != nil {
		return p.errorAt(1, err)
	}

	offset := len(header) + 1
	p.beginBody(offset, 2)
	lineNumber := 1
	for line := range bytes.Lines(data[offset:]) {
		lineNumber++
		if isMarker(line, p.delimiter) {
			if err := p.endBody(data[p.bodyStart:offset]); err != nil {
				return err
			}
			if err := p.readMarker(line, lineNumber); err != nil {
				return err
			}
			p.beginBody(offset+len(line), lineNumber+1)
		}
		offset += len(line)
	}
	return p.endBody(data[p.bodyStart:])
}

func (p *parser) errorAt(line int, err error) error {
	return &ParseError{File: p.file, Line: line, Err: err}
}

// readHeader reads the header line, which names the format version and may
// declare a delimiter.
func (p *parser) readHeader(line string) error {
	rest, found := strings.CutPrefix(line, headerMagic)
	if !found {
		return fmt.Errorf("missing %q header", headerMagic+formatVersion)
	}
	version, attributes := cutAtSpace(rest)
	if version != formatVersion {
		return fmt.Errorf("unsupported format version %q", version)
	}

	fields, err := parseFields(attributes)
	if err != nil {
		return fmt.Errorf("header: %w", err)
	}
	attrs, err := collectAttributes(fields, []string{attrDelimiter})
	if err != nil {
		return fmt.Errorf("header: %w", err)
	}
	if delimiter, found := attrs[attrDelimiter]; found {
		if err := checkDelimiter(delimiter); err != nil {
			return fmt.Errorf("header: %w", err)
		}
		p.archive.Delimiter = delimiter
	}
	p.delimiter = cmp.Or(p.archive.Delimiter, DefaultDelimiter)
	return nil
}

// cutAtSpace splits s at its first white space.
func cutAtSpace(s string) (before, after string) {
	index := strings.IndexAny(s, " \t\r")
	if index < 0 {
		return s, ""
	}
	return s[:index], s[index:]
}

// isMarker reports whether line starts an entry: the delimiter at the start of
// the line, followed by white space or nothing.
func isMarker(line []byte, delimiter string) bool {
	text := bytes.TrimSuffix(line, []byte("\n"))
	if !bytes.HasPrefix(text, []byte(delimiter)) {
		return false
	}
	return len(text) == len(delimiter) || isFieldSpace(text[len(delimiter)])
}

func (p *parser) readMarker(line []byte, lineNumber int) error {
	text := strings.TrimSuffix(string(line), "\n")
	header, err := parseMarker(text[len(p.delimiter):])
	if err != nil {
		return p.errorAt(lineNumber, err)
	}
	header.line = lineNumber
	p.entry = &header
	return nil
}

func (p *parser) beginBody(offset, line int) {
	p.bodyStart = offset
	p.bodyLine = line
}

// endBody completes the description or the entry that body belongs to.
func (p *parser) endBody(body []byte) error {
	if p.entry == nil {
		p.archive.Description = string(body)
		return nil
	}

	h := *p.entry
	data, err := decodeBody(h, body, p.bodyLine, p.hexdumpLimit)
	if err != nil {
		return p.entryError(h, err)
	}
	if len(data) == 0 {
		data = nil
	}

	f := File{
		Name:     h.name,
		Type:     h.typ,
		Mode:     h.mode,
		Encoding: h.encoding,
		Data:     data,
	}
	if err := checkFile(f); err != nil {
		return p.errorAt(h.line, err)
	}
	p.archive.Files = append(p.archive.Files, f)
	return nil
}

// entryError locates err at the body line it names, or else at the marker of
// the entry.
func (p *parser) entryError(h entryHeader, err error) error {
	line := h.line
	var lineErr *lineError
	if errors.As(err, &lineErr) {
		line = lineErr.line
	}
	return p.errorAt(line, fmt.Errorf("entry %q: %w", h.name, err))
}

// entryHeader holds what a marker line says about its entry.
type entryHeader struct {
	name         string
	typ          Type
	mode         fs.FileMode
	encoding     Encoding
	finalNewline bool
	line         int // line number of the marker
}

// parseMarker reads the text after the delimiter of a marker line: the entry
// name, followed by the attributes of the entry.
func parseMarker(text string) (entryHeader, error) {
	fields, err := parseFields(text)
	if err != nil {
		return entryHeader{}, fmt.Errorf("marker: %w", err)
	}
	if len(fields) == 0 || fields[0].key != "" {
		return entryHeader{}, errors.New("marker has no entry name")
	}
	name := fields[0].value
	if len(fields) > 1 && fields[1].key == "" {
		return entryHeader{}, fmt.Errorf("entry %q: unexpected second name %q", name, fields[1].value)
	}

	h, err := readEntryAttributes(name, fields[1:])
	if err != nil {
		return entryHeader{}, fmt.Errorf("entry %q: %w", name, err)
	}
	return h, nil
}

// readEntryAttributes interprets the key=value fields of a marker.
func readEntryAttributes(name string, fields []field) (entryHeader, error) {
	attrs, err := collectAttributes(fields, entryAttributes[TypeFile])
	if err != nil {
		return entryHeader{}, err
	}

	h := entryHeader{name: name, typ: TypeFile, finalNewline: true}
	if value, found := attrs[attrType]; found {
		if h.typ, err = parseType(value); err != nil {
			return entryHeader{}, err
		}
	}
	if err := checkApplicable(attrs, h.typ); err != nil {
		return entryHeader{}, err
	}
	if err := h.readContentAttributes(attrs); err != nil {
		return entryHeader{}, err
	}
	return h, nil
}

// readContentAttributes interprets the attributes that describe permissions
// and content, which checkApplicable has matched to the entry type.
func (h *entryHeader) readContentAttributes(attrs map[string]string) error {
	var err error
	if value, found := attrs[attrMode]; found {
		if h.mode, err = parseMode(value); err != nil {
			return err
		}
	}
	if value, found := attrs[attrEncoding]; found {
		if h.encoding, err = parseEncoding(value); err != nil {
			return err
		}
	}
	if value, found := attrs[attrFinalNewline]; found {
		if h.finalNewline, err = parseFinalNewline(value, h.encoding); err != nil {
			return err
		}
	}
	return nil
}

// collectAttributes maps the key=value fields to their values, rejecting
// positional values, duplicate keys and keys outside known.
func collectAttributes(fields []field, known []string) (map[string]string, error) {
	attrs := make(map[string]string, len(fields))
	for _, f := range fields {
		if f.key == "" {
			return nil, fmt.Errorf("unexpected value %q", f.value)
		}
		if !slices.Contains(known, f.key) {
			return nil, fmt.Errorf("unknown attribute %q", f.key)
		}
		if _, duplicate := attrs[f.key]; duplicate {
			return nil, fmt.Errorf("duplicate attribute %q", f.key)
		}
		attrs[f.key] = f.value
	}
	return attrs, nil
}

// checkApplicable rejects attributes that have no meaning for entries of typ.
func checkApplicable(attrs map[string]string, typ Type) error {
	for _, key := range entryAttributes[TypeFile] {
		_, present := attrs[key]
		if present && !slices.Contains(entryAttributes[typ], key) {
			return fmt.Errorf("attribute %q does not apply to %s entries", key, typ)
		}
	}
	return nil
}

func parseType(value string) (Type, error) {
	typ, known := lookupName[Type](typeNames, value)
	if !known {
		return 0, fmt.Errorf("unknown type %q, want file, dir or symlink", value)
	}
	return typ, nil
}

// parseMode reads permission bits in octal, as chmod takes them.
func parseMode(value string) (fs.FileMode, error) {
	bits, err := strconv.ParseUint(value, 8, 32)
	if err != nil || bits > uint64(fs.ModePerm) {
		return 0, fmt.Errorf("invalid mode %q, want octal permission bits such as 0644", value)
	}
	if bits == 0 {
		return 0, fmt.Errorf("unsupported mode %q, zero selects the default", value)
	}
	return fs.FileMode(bits), nil
}

func parseEncoding(value string) (Encoding, error) {
	encoding, known := lookupName[Encoding](encodingNames, value)
	if !known {
		return 0, fmt.Errorf("unknown encoding %q, want plaintext, base64, hex or hexdump", value)
	}
	return encoding, nil
}

func parseFinalNewline(value string, encoding Encoding) (bool, error) {
	if encoding != EncodingPlaintext {
		return false, fmt.Errorf("attribute %q applies only to plaintext content", attrFinalNewline)
	}
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("invalid %s value %q, want true or false", attrFinalNewline, value)
	}
}
