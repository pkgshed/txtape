package txtape

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultDelimiter starts the marker lines of an archive whose header declares
// no delimiter.
const DefaultDelimiter = "--"

// Permission bits of entries that carry no mode attribute.
const (
	defaultFileMode fs.FileMode = 0o644
	defaultDirMode  fs.FileMode = 0o755
	symlinkMode     fs.FileMode = 0o777
)

// An Archive is the parsed form of a txtape archive.
type Archive struct {
	// Delimiter starts every marker line. The empty string selects
	// DefaultDelimiter, and Format then writes no delimiter attribute.
	Delimiter string

	// Description is the free text between the header line and the first
	// marker. Parse keeps it verbatim, so it is either empty or ends with a
	// newline.
	Description string

	// Files lists the entries in archive order.
	Files []File
}

// A File is one entry of an archive.
type File struct {
	// Name is the slash-separated path of the entry. It must satisfy
	// fs.ValidPath and must not name the root directory.
	Name string

	// Type is the kind of entry.
	Type Type

	// Mode holds the permission bits. Zero selects the default of the entry
	// type: 0644 for files and 0755 for directories. Symbolic links always
	// report 0777 and require zero. The format cannot express mode 0000.
	Mode fs.FileMode

	// Encoding selects how the archive spells the content of a regular file.
	// Directories and symbolic links require EncodingPlaintext.
	Encoding Encoding

	// Data is the content of a regular file or the target of a symbolic link.
	// Directories have none. Parse reports empty data as nil.
	Data []byte
}

// Type is the kind of an archive entry.
type Type uint8

// The entry types, named in archives by the type attribute.
const (
	// TypeFile is a regular file. It is the default when a marker gives no
	// type attribute.
	TypeFile Type = iota

	// TypeDir is a directory. The parents of every entry exist implicitly,
	// so a directory entry is only needed for an empty directory or for a
	// mode other than the default.
	TypeDir

	// TypeSymlink is a symbolic link. Its content is the link target.
	TypeSymlink
)

var typeNames = []string{
	TypeFile:    "file",
	TypeDir:     "dir",
	TypeSymlink: "symlink",
}

// String returns the name that the type attribute uses for t.
func (t Type) String() string {
	if int(t) < len(typeNames) {
		return typeNames[t]
	}
	return fmt.Sprintf("Type(%d)", uint8(t))
}

// Encoding is the spelling of regular file content in an archive.
type Encoding uint8

// The content encodings, named in archives by the encoding attribute.
const (
	// EncodingPlaintext writes the content verbatim. It is the default when
	// a marker gives no encoding attribute.
	EncodingPlaintext Encoding = iota

	// EncodingBase64 writes the content in the standard, padded base64
	// alphabet of RFC 4648, wrapped at 76 columns.
	EncodingBase64

	// EncodingHex writes the content as hexadecimal digits, 32 bytes a line.
	EncodingHex

	// EncodingHexdump writes the content in the canonical layout of
	// "hexdump -C": offsets, bytes and a printable column.
	EncodingHexdump
)

var encodingNames = []string{
	EncodingPlaintext: "plaintext",
	EncodingBase64:    "base64",
	EncodingHex:       "hex",
	EncodingHexdump:   "hexdump",
}

// String returns the name that the encoding attribute uses for e.
func (e Encoding) String() string {
	if int(e) < len(encodingNames) {
		return encodingNames[e]
	}
	return fmt.Sprintf("Encoding(%d)", uint8(e))
}

// lookupName returns the enumeration value whose name is s.
func lookupName[T ~uint8](names []string, s string) (T, bool) {
	index := slices.Index(names, s)
	if index < 0 {
		return 0, false
	}
	return T(index), true
}

// checkDelimiter reports whether d can start marker lines. A marker is the
// delimiter followed by white space, so the delimiter itself has none.
func checkDelimiter(d string) error {
	if d == "" {
		return errors.New("empty delimiter")
	}
	if !utf8.ValidString(d) {
		return fmt.Errorf("delimiter %q is not valid UTF-8", d)
	}
	isUnprintable := func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }
	if strings.ContainsFunc(d, isUnprintable) {
		return fmt.Errorf("delimiter %q contains white space or a control character", d)
	}
	return nil
}

// checkName reports whether name can name an entry, and why not.
func checkName(name string) error {
	if fs.ValidPath(name) && name != "." {
		return nil
	}

	var reason string
	switch {
	case name == "":
		reason = "empty name"
	case !utf8.ValidString(name):
		reason = "name is not valid UTF-8"
	case name == ".":
		reason = "name refers to the root directory"
	case strings.HasPrefix(name, "/"):
		reason = "name is absolute"
	case strings.HasSuffix(name, "/"):
		reason = "name ends with a slash, declare directories with type=dir"
	default:
		reason = `name contains an empty, "." or ".." element`
	}
	return fmt.Errorf("invalid name %q: %s", name, reason)
}

// checkFile reports whether f describes an entry that Parse could have
// produced.
func checkFile(f File) error {
	if err := checkName(f.Name); err != nil {
		return err
	}

	switch f.Type {
	case TypeFile:
		return checkRegularFile(f)
	case TypeDir:
		return checkDirectory(f)
	case TypeSymlink:
		return checkSymlink(f)
	default:
		return fmt.Errorf("entry %q: unknown type %v", f.Name, f.Type)
	}
}

func checkRegularFile(f File) error {
	if err := checkMode(f.Mode); err != nil {
		return fmt.Errorf("entry %q: %w", f.Name, err)
	}
	if int(f.Encoding) >= len(encodingNames) {
		return fmt.Errorf("entry %q: unknown encoding %v", f.Name, f.Encoding)
	}
	return nil
}

func checkDirectory(f File) error {
	if err := checkMode(f.Mode); err != nil {
		return fmt.Errorf("entry %q: %w", f.Name, err)
	}
	if f.Encoding != EncodingPlaintext {
		return fmt.Errorf("entry %q: directories take no encoding", f.Name)
	}
	if len(f.Data) > 0 {
		return fmt.Errorf("entry %q: directory has content", f.Name)
	}
	return nil
}

func checkSymlink(f File) error {
	if f.Mode != 0 {
		return fmt.Errorf("entry %q: symlinks take no mode", f.Name)
	}
	if f.Encoding != EncodingPlaintext {
		return fmt.Errorf("entry %q: symlinks take no encoding", f.Name)
	}
	if len(f.Data) == 0 {
		return fmt.Errorf("entry %q: symlink has no target", f.Name)
	}
	if slices.Contains(f.Data, '\n') {
		return fmt.Errorf("entry %q: symlink target contains a newline", f.Name)
	}
	return nil
}

// checkMode reports whether m is a mode that the mode attribute can express.
func checkMode(m fs.FileMode) error {
	if m&^fs.ModePerm != 0 {
		return fmt.Errorf("mode %#o has bits beyond the permissions", uint32(m))
	}
	return nil
}
