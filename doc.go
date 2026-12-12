// Package txtape implements txtape, a plain-text archive format that
// describes a directory tree in one file, and serves archives as read-only
// [io/fs.FS] trees for tests.
//
// An archive lists every entry in reading order, with its path, its
// attributes and its content, so developers and LLMs alike can write it, edit
// it and reason about the whole tree as plain text. txtape extends the txtar
// format of golang.org/x/tools with entry types, permission bits and binary
// encodings, so a fixture can hold symbolic links, empty directories and
// binary files as well:
//
//	archive, err := txtape.ParseFile("testdata/sysfs.txtape")
//	if err != nil {
//		t.Fatal(err)
//	}
//	sysfs, err := archive.FS()
//	if err != nil {
//		t.Fatal(err)
//	}
//	size, err := fs.ReadFile(sysfs, "block/sda/size")
//
// # Format
//
// An archive is a header line, an optional description and a sequence of
// entries. Each entry is a marker line followed by the content of the entry:
//
//	#!txtape/v1
//	Fixture for the device scanner.
//	-- block/sda, type=symlink
//	../devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda
//	-- devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda/size
//	1953525168
//	-- bin/probe.sh, mode=0755
//	#!/bin/sh
//	echo probe
//	-- empty, type=dir
//	-- id.bin, encoding=hex
//	00ff00ff
//
// The header line is "#!txtape/v1", optionally followed by white space and
// attributes. The only header attribute is delimiter, which replaces the
// default delimiter "--" for archives whose content has lines that start with
// it, such as SQL files or other archives:
//
//	#!txtape/v1 delimiter=~~~
//
// The description runs from the line after the header to the first marker.
// It is free text that Parse keeps verbatim.
//
// A marker line starts with the delimiter followed by white space. The rest
// of the line is the entry name and its attributes, separated by commas. A
// line of the delimiter alone is an error. Any other line is content.
//
//	-- name, type=dir, mode=0700
//
// # Attributes
//
// Attributes are key=value pairs. Spaces and tabs around names, values,
// equals signs and commas are ignored. A value or an entry name that is
// empty, or contains white space, a control character, a comma, an equals
// sign or a double quote, must be quoted as a Go string literal, such as
// "my file.txt". The attribute syntax stands in for kaval field lists
// (https://github.com/kaval-lang/kaval), which a later format version will
// adopt.
//
// Entries accept these attributes:
//
//   - type: file, dir or symlink. The default is file. The parents of every
//     entry exist implicitly, so a dir entry is only needed for an empty
//     directory or for a mode other than the default.
//   - mode: permission bits in octal, such as 0644. The default is 0644 for
//     files and 0755 for directories. Symbolic links take no mode and report
//     0777.
//   - encoding: plaintext, base64, hex or hexdump. The default is plaintext.
//     Only files take an encoding.
//   - final-newline: true or false. The default is true. Only plaintext files
//     take it, see below.
//
// Parse rejects unknown and duplicate attributes, and attributes that do not
// apply to the type of the entry.
//
// # Content
//
// The content of an entry is every line between its marker and the next
// marker, or the end of the archive. A missing newline at the end of the
// archive is treated as present. Blank lines belong to the content, so do not
// separate entries with blank lines.
//
// Plaintext content is verbatim and ends with a newline. When a file does not
// end with one, its marker carries final-newline=false, and the last newline
// above the next marker is not part of the file. Format adds the attribute
// when needed.
//
// The other encodings spell arbitrary bytes. Base64 uses the standard, padded
// alphabet. Hex uses pairs of hexadecimal digits in either case. Both ignore
// white space, so content can be wrapped freely. Hexdump uses the canonical
// layout of "hexdump -C", so its output can be pasted in unchanged:
//
//	00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
//	*
//	000001f0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 55 aa  |..............U.|
//	00000200
//
// The hexadecimal bytes are the source of truth, and the printable column is
// ignored. Offsets must match the bytes before them, a "*" line repeats the
// line above it up to the next offset, and a line of a lone offset ends the
// content. A hexdump may describe at most 256 MiB.
//
// A directory has no content. A symbolic link has exactly one line of
// content: its target, which must be relative to resolve within the archive.
//
// # Editing archives
//
// Content must stay byte for byte, so keep version control from converting
// line endings, for example with "*.txtape -text" in .gitattributes.
package txtape
