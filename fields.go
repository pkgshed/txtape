package txtape

// This file implements the attribute syntax of format version 1. It stands in
// for kaval field lists (https://github.com/kaval-lang/kaval) until kaval is
// ready, and keeps their shape: comma-separated fields, positional values
// before key=value pairs, and quoting for values with special characters.
// Unlike kaval, values are plain strings and need no quotes for characters
// such as dots, slashes, tildes or colons.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A field is one element of a field list.
type field struct {
	key   string // empty for a positional value
	value string
}

// isFieldSpace reports whether b is white space between the tokens of a field
// list. A carriage return counts so that archives with CRLF line endings
// still parse.
func isFieldSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r'
}

// isFieldSyntax reports whether r ends an unquoted value.
func isFieldSyntax(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == ',' || r == '=' || r == '"'
}

// isKey reports whether s can be an attribute name: a letter followed by
// letters, digits, hyphens or underscores.
func isKey(s string) bool {
	if s == "" || !isASCIILetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		isKeyByte := isASCIILetter(b) || ('0' <= b && b <= '9') || b == '-' || b == '_'
		if !isKeyByte {
			return false
		}
	}
	return true
}

func isASCIILetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// isBareValue reports whether s can be written without quotes and read back
// unchanged.
func isBareValue(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if isFieldSyntax(r) || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// formatValue spells s as a field value, quoting it when needed.
func formatValue(s string) string {
	if isBareValue(s) {
		return s
	}
	return strconv.Quote(s)
}

// parseFields splits a field list into its fields.
func parseFields(input string) ([]field, error) {
	s := fieldScanner{input: input}
	s.skipSpace()
	if s.done() {
		return nil, nil
	}

	var fields []field
	for {
		f, err := s.field()
		if err != nil {
			return nil, err
		}
		isLateValue := f.key == "" && len(fields) > 0 && fields[len(fields)-1].key != ""
		if isLateValue {
			return nil, fmt.Errorf("positional value %q follows key=value attributes", f.value)
		}
		fields = append(fields, f)

		s.skipSpace()
		if s.done() {
			return fields, nil
		}
		if !s.consume(',') {
			return nil, fmt.Errorf("unexpected %q, want a comma", s.rest())
		}
		s.skipSpace()
		if s.done() {
			return nil, errors.New("trailing comma")
		}
	}
}

// fieldScanner reads a field list from left to right.
type fieldScanner struct {
	input string
	pos   int
}

func (s *fieldScanner) done() bool { return s.pos >= len(s.input) }

func (s *fieldScanner) rest() string { return s.input[s.pos:] }

func (s *fieldScanner) skipSpace() {
	for !s.done() && isFieldSpace(s.input[s.pos]) {
		s.pos++
	}
}

func (s *fieldScanner) consume(b byte) bool {
	if s.done() || s.input[s.pos] != b {
		return false
	}
	s.pos++
	return true
}

// field reads a positional value or a key=value pair.
func (s *fieldScanner) field() (field, error) {
	first, quoted, err := s.value()
	if err != nil {
		return field{}, err
	}
	s.skipSpace()
	if !s.consume('=') {
		return field{value: first}, nil
	}

	if quoted || !isKey(first) {
		return field{}, fmt.Errorf("invalid attribute name %q", first)
	}
	s.skipSpace()
	if s.done() || s.input[s.pos] == ',' {
		return field{}, fmt.Errorf("attribute %q has no value", first)
	}
	value, _, err := s.value()
	if err != nil {
		return field{}, err
	}
	return field{key: first, value: value}, nil
}

// value reads a quoted or an unquoted value and reports which it was.
func (s *fieldScanner) value() (string, bool, error) {
	if !s.done() && s.input[s.pos] == '"' {
		value, err := s.quoted()
		return value, true, err
	}
	value, err := s.bare()
	return value, false, err
}

func (s *fieldScanner) bare() (string, error) {
	start := s.pos
	for !s.done() {
		r, size := utf8.DecodeRuneInString(s.rest())
		if isFieldSyntax(r) {
			break
		}
		isInvalidUTF8 := r == utf8.RuneError && size == 1
		if isInvalidUTF8 || !unicode.IsPrint(r) {
			return "", fmt.Errorf("invalid character %q in unquoted value, quote the value", r)
		}
		s.pos += size
	}
	if s.pos == start {
		return "", fmt.Errorf("missing value before %q", s.rest())
	}
	return s.input[start:s.pos], nil
}

// quoted reads a double-quoted string with the escapes of a Go string literal.
func (s *fieldScanner) quoted() (string, error) {
	start := s.pos
	s.pos++ // opening quote
	for !s.done() {
		switch s.input[s.pos] {
		case '\\':
			s.pos += 2
		case '"':
			s.pos++
			literal := s.input[start:s.pos]
			value, err := strconv.Unquote(literal)
			if err != nil {
				return "", fmt.Errorf("invalid quoted string %s", literal)
			}
			return value, nil
		default:
			s.pos++
		}
	}
	return "", fmt.Errorf("unterminated quoted string %s", strings.TrimRight(s.input[start:], "\r"))
}
