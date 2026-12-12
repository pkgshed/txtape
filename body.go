package txtape

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

// Line widths of the encodings that Format wraps.
const (
	base64LineWidth = 76 // the MIME line length of RFC 2045
	hexLineWidth    = 64 // 32 bytes
)

// lineError attributes a problem to a line of an entry body rather than to the
// entry's marker.
type lineError struct {
	line int
	err  error
}

func (e *lineError) Error() string { return e.err.Error() }

func (e *lineError) Unwrap() error { return e.err }

// decodeBody turns the raw lines below a marker into entry data. Body holds
// whole lines including their newlines, and firstLine is the line number of
// its first line.
func decodeBody(h entryHeader, body []byte, firstLine, hexdumpLimit int) ([]byte, error) {
	switch h.typ {
	case TypeDir:
		if len(body) > 0 {
			return nil, &lineError{firstLine, errors.New("directory has content")}
		}
		return nil, nil
	case TypeSymlink:
		return decodeSymlinkTarget(body, firstLine)
	}

	switch h.encoding {
	case EncodingBase64:
		return decodeBase64(body)
	case EncodingHex:
		return decodeHex(body)
	case EncodingHexdump:
		return decodeHexdump(body, firstLine, hexdumpLimit)
	default:
		return decodePlaintext(body, h.finalNewline)
	}
}

// decodeSymlinkTarget reads the single line that holds a link target.
func decodeSymlinkTarget(body []byte, firstLine int) ([]byte, error) {
	target, rest, _ := bytes.Cut(body, []byte("\n"))
	if len(rest) > 0 {
		return nil, &lineError{firstLine + 1, errors.New("symlink target spans more than one line")}
	}
	if len(target) == 0 {
		return nil, errors.New("symlink has no target")
	}
	return bytes.Clone(target), nil
}

func decodePlaintext(body []byte, finalNewline bool) ([]byte, error) {
	if finalNewline {
		return bytes.Clone(body), nil
	}
	content, found := bytes.CutSuffix(body, []byte("\n"))
	if !found {
		return nil, errors.New("final-newline=false needs content to remove the newline from")
	}
	return bytes.Clone(content), nil
}

func decodeBase64(body []byte) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(withoutSpace(body))
	if err != nil {
		return nil, fmt.Errorf("decode base64: %w", err)
	}
	return data, nil
}

func decodeHex(body []byte) ([]byte, error) {
	data, err := hex.DecodeString(withoutSpace(body))
	if err != nil {
		return nil, fmt.Errorf("decode hex: %w", err)
	}
	return data, nil
}

// withoutSpace returns body with all spaces, tabs and line breaks removed, so
// that encoded content can be wrapped and indented freely.
func withoutSpace(body []byte) string {
	isSpace := func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }
	return string(bytes.Join(bytes.FieldsFunc(body, isSpace), nil))
}

// lacksFinalNewline reports whether f is plaintext content that ends without a
// newline, which the archive marks with final-newline=false.
func lacksFinalNewline(f File) bool {
	isPlaintextFile := f.Type == TypeFile && f.Encoding == EncodingPlaintext
	return isPlaintextFile && len(f.Data) > 0 && f.Data[len(f.Data)-1] != '\n'
}

// encodeBody returns the lines that Format writes below the marker of f.
func encodeBody(f File) []byte {
	switch f.Type {
	case TypeDir:
		return nil
	case TypeSymlink:
		return append(bytes.Clone(f.Data), '\n')
	}

	switch f.Encoding {
	case EncodingBase64:
		return wrapLines(base64.StdEncoding.EncodeToString(f.Data), base64LineWidth)
	case EncodingHex:
		return wrapLines(hex.EncodeToString(f.Data), hexLineWidth)
	case EncodingHexdump:
		return encodeHexdump(f.Data)
	}

	if lacksFinalNewline(f) {
		return append(bytes.Clone(f.Data), '\n')
	}
	return f.Data
}

// wrapLines breaks s into newline-terminated lines of at most width bytes.
func wrapLines(s string, width int) []byte {
	var out bytes.Buffer
	for len(s) > 0 {
		n := min(width, len(s))
		out.WriteString(s[:n])
		out.WriteByte('\n')
		s = s[n:]
	}
	return out.Bytes()
}
