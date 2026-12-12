# txtape

Describe a directory hierarchy and its file content in one plain-text file, and hand it to Go code as a read-only [`fs.FS`](https://pkg.go.dev/io/fs#FS). txtape is for test suites whose fixtures are whole trees of files. An archive lists every entry in reading order, with its path, its attributes, and its content. Developers and large language models alike can write an archive from scratch, change it with an ordinary text edit, and reason about the whole tree without opening a single directory.

The `txtape` module extends the [txtar](https://pkg.go.dev/golang.org/x/tools/txtar) format with what fixture trees need beyond flat text files: symbolic links, permission bits, empty directories, and binary content. The file system that an archive serves is read-only and lives in memory. For a writable copy on disk, see [Copy a fixture to disk](#copy-a-fixture-to-disk).

Requires Go 1.25 or newer, for [`fs.ReadLinkFS`](https://pkg.go.dev/io/fs#ReadLinkFS). The package uses only the standard library.

## Quick start

To serve a fixture to a test, do the following:

1. Add the module:

   ```
   go get github.com/pkgshed/txtape
   ```

2. Save the fixture as `testdata/service.txtape`:

   ```
   #!txtape/v1
   A service with one configuration for each environment.
   -- config/staging.yaml
   listen: :8080
   -- config/production.yaml
   listen: :443
   -- config/current, type=symlink
   production.yaml
   -- bin/serve, mode=0755
   #!/bin/sh
   exec ./server --config config/current
   ```

3. Write a test that parses the archive and reads from its file system:

   ```go
   func TestCurrentConfig(t *testing.T) {
   	archive, err := txtape.ParseFile("testdata/service.txtape")
   	if err != nil {
   		t.Fatal(err)
   	}
   	service, err := archive.FS()
   	if err != nil {
   		t.Fatal(err)
   	}

   	config, err := fs.ReadFile(service, "config/current")
   	if err != nil {
   		t.Fatal(err)
   	}
   	if string(config) != "listen: :443\n" {
   		t.Errorf("config = %q", config)
   	}
   }
   ```

4. Run `go test`. The read of `config/current` follows the link to `config/production.yaml`, and the test passes.

In your own tests, pass the file system to the code under test wherever it accepts an `fs.FS`.

## Archive format

An archive is a header line, an optional description, and a sequence of entries. Each entry is a marker line followed by the content of the entry:

```
#!txtape/v1
Free text that describes the fixture.
-- hello.txt
Hello, world!
-- bin/probe.sh, mode=0755
#!/bin/sh
echo probe
-- cache, type=dir
-- latest, type=symlink
hello.txt
-- id.bin, encoding=hex
00ff00ff
```

The description runs from the line after the header to the first marker, and Parse keeps it verbatim.

### Header line

Every archive starts with the header line `#!txtape/v1`, so Parse rejects a txtar file instead of misreading it. The only header attribute is `delimiter`, which replaces the default delimiter `--`. Change the delimiter when content has lines that start with `--`, such as SQL comments or another archive:

```
#!txtape/v1 delimiter=~~~
~~~ schema.sql
-- Devices known to the scanner.
CREATE TABLE device (name TEXT PRIMARY KEY);
```

### Marker lines

A marker line starts with the delimiter and white space, followed by the entry name and its attributes, separated by commas. A line of the delimiter alone is an error, and every other line is content.

Quote a name or a value as a Go string literal when it contains white space, a control character, a comma, an equals sign, or a double quote, for example `-- "my file, final.txt"`. Dots, slashes, colons, tildes, and non-ASCII letters need no quotes.

The attribute syntax of format version `v1` is an interim, simplified form of [kaval](https://github.com/kaval-lang/kaval) field lists: values are plain strings, and the name comes before the `key=value` pairs. Because every archive names its format version in the header line, a later format version can change the syntax without changing how `v1` archives read.

### Entry attributes

Entries accept the following attributes:

`type`
: `file`, `dir`, or `symlink`. The default is `file`. The parents of every entry exist implicitly, so a `dir` entry is only needed for an empty directory or for a mode other than the default.

`mode`
: Permission bits in octal, such as `0644` or `755`. The default is `0644` for files and `0755` for directories. Symbolic links take no mode and report `0777`.

`encoding`
: `plaintext`, `base64`, `hex`, or `hexdump`. The default is `plaintext`. Only files take an encoding.

`final-newline`
: `true` or `false`. The default is `true`. Only plaintext files take it.

Parse rejects unknown and duplicate attributes, and attributes that don't apply to the type of the entry.

### Entry content

The content of an entry is every line between its marker and the next marker or the end of the archive. Blank lines belong to the content, so don't separate entries with blank lines. Parse treats a missing newline at the end of the archive as present.

Plaintext content is verbatim and ends with a newline. For a file without a final newline, such as golden JSON output, the marker carries `final-newline=false`, and the last newline above the next marker isn't part of the file. Format adds the attribute when the data needs it.

A directory has no content. A symbolic link has exactly one line of content, its target.

### Binary encodings

The following encodings spell arbitrary bytes:

`base64`
: The standard, padded alphabet of RFC 4648. Parse ignores white space, and Format wraps lines at 76 columns.

`hex`
: Pairs of hexadecimal digits in either case. Parse ignores white space, and Format writes 32 bytes a line.

`hexdump`
: The canonical layout of `hexdump -C`, so you can paste its output in unchanged. Format writes the same layout, including `*` lines for repeated lines.

The following hexdump describes a 512-byte boot sector:

```
-- mbr.img, encoding=hexdump
00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
*
000001f0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 55 aa  |..............U.|
00000200
```

In a hexdump, the hexadecimal bytes are the source of truth, and Parse ignores the printable column. Each offset must match the bytes before it, which catches a line that was lost or duplicated by hand. A `*` line repeats the line above it up to the next offset, and a line with an offset alone ends the content. A hexdump can describe at most 256 MiB.

## File system behaviour

`Archive.FS` returns an `*FS` that implements `fs.FS`, `fs.ReadFileFS`, `fs.ReadDirFS`, `fs.StatFS`, and `fs.ReadLinkFS`, and passes [`fstest.TestFS`](https://pkg.go.dev/testing/fstest#TestFS). The file system holds its own copy of the entries, never changes, and is safe for concurrent use.

Lookups treat symbolic links and metadata as follows:

- `Open`, `ReadFile`, `ReadDir`, and `Stat` follow symbolic links. `Lstat` and `ReadLink` don't follow a link in the final element of the name.
- A link target resolves relative to the directory that holds the link. A `..` in a target leaves the directory that the lookup reached, as on POSIX systems, rather than cancelling the element before it.
- A target that is absolute or climbs above the root names nothing, so following it reports `fs.ErrNotExist`, as `fstest.MapFS` does. More than 40 links in one lookup report a loop.
- Every file reports the zero modification time.

`Archive.FS` rejects entries that contradict each other: duplicate names, a name below an entry that isn't a directory, and a file in place of a directory that other entries imply. Parse checks each entry on its own and leaves these checks to `Archive.FS`.

## Copy a fixture to disk

To hand a fixture to code that reads real files, copy the file system to a temporary directory:

```go
dir := t.TempDir()
if err := os.CopyFS(dir, service); err != nil {
	t.Fatal(err)
}
```

`os.CopyFS` recreates the symbolic links and the executable bits of the archive.

## Write golden files

To record the output of the code under test as a golden archive, build an `Archive` and write it with `Format`:

```go
golden, err := txtape.Format(&txtape.Archive{
	Files: []txtape.File{
		{Name: "report.json", Data: report},
		{Name: "bin/report", Mode: 0o755, Data: script},
		{Name: "id.bin", Encoding: txtape.EncodingHex, Data: id},
	},
})
if err != nil {
	t.Fatal(err)
}
if err := os.WriteFile("testdata/report.txtape", golden, 0o644); err != nil {
	t.Fatal(err)
}
```

In the sample, `report`, `script`, and `id` hold the bytes that the code under test produced.

`Format` writes canonical text: attributes in a fixed order, and only where they differ from their default. Parse reads that text back into an equal `Archive`. If a content line would read as a marker, `Format` returns an error. In that case, choose another `Delimiter` for the archive or a binary `Encoding` for the entry.

## Parse errors

Parse reports a `*txtape.ParseError` that names the line, and `ParseFile` adds the file name in the form that editors and terminals link to. For example, if the symlink marker of the quick start fixture also carried `mode=0644`, `ParseFile` reports the following error:

```
testdata/service.txtape:7: entry "config/current": attribute "mode" does not apply to symlink entries
```

## Keep archives intact in Git

Content must stay byte for byte, so keep Git from converting line endings in archives. Add the following line to `.gitattributes`:

```
*.txtape -text
```

## Limitations

The format and the file system have the following limits:

- A mode of `0000` can't be expressed, because a zero `File.Mode` selects the default. Setuid, setgid, and sticky bits aren't supported.
- Symbolic link targets are single lines of plaintext.
- File types other than regular files, directories, and symbolic links aren't supported.

## Development

The `justfile` provides the following recipes:

```
just check     # formatting, tidy, vet, and lint, then tests and race detection
just test      # go test ./...
just fuzz      # go test -fuzz FuzzParse
```

The pinned development tools live in their own modules under `tools/`.

## Licence

See [LICENSE](LICENSE) and [AUTHORS](AUTHORS).
