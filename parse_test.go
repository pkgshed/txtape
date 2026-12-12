package txtape

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestParse checks the Archive that Parse returns for well-formed archives.
func TestParse(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  *Archive
	}{
		{
			name:  "header only",
			input: "#!txtape/v1\n",
			want:  &Archive{},
		},
		{
			name: "custom delimiter and description",
			input: "#!txtape/v1 delimiter=~~~\n" +
				"\n" +
				"An optional archive description.\n" +
				"\n" +
				"~~~ main.go \n" +
				"package main\n" +
				"\n",
			want: &Archive{
				Delimiter:   "~~~",
				Description: "\nAn optional archive description.\n\n",
				Files: []File{
					{Name: "main.go", Data: []byte("package main\n\n")},
				},
			},
		},
		{
			name: "entry types and attributes in any order",
			input: "#!txtape/v1\n" +
				"-- bin/run.sh, mode=0755\n" +
				"#!/bin/sh\n" +
				"-- empty-directory-name, type=dir\n" +
				"-- private, mode=700, type=dir\n" +
				"-- current, type=symlink\n" +
				"releases/v2\n" +
				"-- \"type=file.txt\", type=file\n" +
				"x\n",
			want: &Archive{
				Files: []File{
					{Name: "bin/run.sh", Mode: 0o755, Data: []byte("#!/bin/sh\n")},
					{Name: "empty-directory-name", Type: TypeDir},
					{Name: "private", Type: TypeDir, Mode: 0o700},
					{Name: "current", Type: TypeSymlink, Data: []byte("releases/v2")},
					{Name: "type=file.txt", Data: []byte("x\n")},
				},
			},
		},
		{
			name: "names that need no quotes",
			input: "#!txtape/v1\n" +
				"-- devices/pci0000:00/0000:00:1f.2/target1:0:0/size\n" +
				"1\n" +
				"-- ~user/.config/app@2/[x]\n",
			want: &Archive{
				Files: []File{
					{Name: "devices/pci0000:00/0000:00:1f.2/target1:0:0/size", Data: []byte("1\n")},
					{Name: "~user/.config/app@2/[x]"},
				},
			},
		},
		{
			name: "quoted name and quoted delimiter",
			input: "#!txtape/v1 delimiter = \"==\"\n" +
				"== \"my file, final.txt\" , mode = 0600\n" +
				"== \"tab\\there\"\n",
			want: &Archive{
				Delimiter: "==",
				Files: []File{
					{Name: "my file, final.txt", Mode: 0o600},
					{Name: "tab\there"},
				},
			},
		},
		{
			name: "content without final newline",
			input: "#!txtape/v1\n" +
				"-- out.json, final-newline=false\n" +
				"{}\n" +
				"-- blank.txt, final-newline=false\n" +
				"\n" +
				"-- kept.txt, final-newline=true\n" +
				"x\n",
			want: &Archive{
				Files: []File{
					{Name: "out.json", Data: []byte("{}")},
					{Name: "blank.txt"},
					{Name: "kept.txt", Data: []byte("x\n")},
				},
			},
		},
		{
			name: "lines that resemble markers",
			input: "#!txtape/v1\n" +
				"-- notes.txt\n" +
				"--no-space\n" +
				" -- indented\n" +
				"- single\n",
			want: &Archive{
				Files: []File{
					{Name: "notes.txt", Data: []byte("--no-space\n -- indented\n- single\n")},
				},
			},
		},
		{
			name:  "delimiter followed by a tab",
			input: "#!txtape/v1\n--\ta\n",
			want:  &Archive{Files: []File{{Name: "a"}}},
		},
		{
			name:  "missing newline at end of archive",
			input: "#!txtape/v1\n-- a\nlast line",
			want:  &Archive{Files: []File{{Name: "a", Data: []byte("last line\n")}}},
		},
		{
			name:  "missing newline after header",
			input: "#!txtape/v1",
			want:  &Archive{},
		},
		{
			name: "carriage returns in marker lines",
			input: "#!txtape/v1\r\n" +
				"-- a, mode=0600\r\n" +
				"x\r\n",
			want: &Archive{
				Files: []File{{Name: "a", Mode: 0o600, Data: []byte("x\r\n")}},
			},
		},
		{
			name: "binary encodings",
			input: "#!txtape/v1\n" +
				"-- a.bin, encoding=base64\n" +
				"aGVs\n" +
				"bG8=\n" +
				"-- b.bin, encoding=hex\n" +
				"68 65 6C\n" +
				"6c6f\n" +
				"-- c.bin, encoding=hexdump\n" +
				"00000000  68 65 6c 6c 6f                                    |hello|\n" +
				"00000005\n" +
				"-- empty.bin, encoding=base64\n",
			want: &Archive{
				Files: []File{
					{Name: "a.bin", Encoding: EncodingBase64, Data: []byte("hello")},
					{Name: "b.bin", Encoding: EncodingHex, Data: []byte("hello")},
					{Name: "c.bin", Encoding: EncodingHexdump, Data: []byte("hello")},
					{Name: "empty.bin", Encoding: EncodingBase64},
				},
			},
		},
		{
			name: "duplicate names are left to FS",
			input: "#!txtape/v1\n" +
				"-- a\n" +
				"-- a\n",
			want: &Archive{Files: []File{{Name: "a"}, {Name: "a"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.input))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Parse mismatch\ngot:  %#v\nwant: %#v", got, tt.want)
			}
		})
	}
}

// TestParseErrors checks the message and the line of each ParseError.
func TestParseErrors(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantLine int
		wantErr  string
	}{
		{"empty input", "", 1, `missing "#!txtape/v1" header`},
		{"txtar archive", "-- a.txt --\nx\n", 1, `missing "#!txtape/v1" header`},
		{"future version", "#!txtape/v2\n", 1, `unsupported format version "v2"`},
		{
			"version without space", "#!txtape/v1,delimiter=x\n",
			1, `unsupported format version "v1,delimiter=x"`,
		},
		{"unknown header attribute", "#!txtape/v1 delimter=x\n", 1, `header: unknown attribute "delimter"`},
		{"header trailing comma", "#!txtape/v1 delimiter=x,\n", 1, "header: trailing comma"},
		{"positional header value", "#!txtape/v1 strict\n", 1, `header: unexpected value "strict"`},
		{"empty delimiter", "#!txtape/v1 delimiter=\"\"\n", 1, "header: empty delimiter"},
		{"delimiter of invalid UTF-8", "#!txtape/v1 delimiter=\"\\xff\"\n", 1, "not valid UTF-8"},
		{"delimiter with space", "#!txtape/v1 delimiter=\"- -\"\n", 1, "contains white space"},
		{"bare marker", "#!txtape/v1\n-- a\nx\n--\n", 4, "marker has no entry name"},
		{"marker of spaces", "#!txtape/v1\n--   \n", 2, "marker has no entry name"},
		{"marker without name", "#!txtape/v1\n-- type=dir\n", 2, "marker has no entry name"},
		{"missing name before comma", "#!txtape/v1\n-- , type=dir\n", 2, `missing value before ", type=dir"`},
		{"second name", "#!txtape/v1\n-- a, b\n", 2, `entry "a": unexpected second name "b"`},
		{"positional after attribute", "#!txtape/v1\n-- a, mode=0644, b\n", 2, `positional value "b" follows`},
		{"trailing comma", "#!txtape/v1\n-- a,\n", 2, "trailing comma"},
		{"missing comma", "#!txtape/v1\n-- a type=dir\n", 2, `unexpected "type=dir", want a comma`},
		{"unquoted space", "#!txtape/v1\n-- my file\n", 2, `unexpected "file", want a comma`},
		{"unterminated quote", "#!txtape/v1\n-- \"a\n", 2, `unterminated quoted string "a`},
		{"invalid escape", "#!txtape/v1\n-- \"a\\q\"\n", 2, `invalid quoted string "a\q"`},
		{"control character", "#!txtape/v1\n-- a\x01b\n", 2, "invalid character"},
		{"quoted key", "#!txtape/v1\n-- a, \"type\"=dir\n", 2, `invalid attribute name "type"`},
		{"missing value", "#!txtape/v1\n-- a, mode=\n", 2, `attribute "mode" has no value`},
		{"unknown attribute", "#!txtape/v1\n-- a, colour=red\n", 2, `entry "a": unknown attribute "colour"`},
		{"duplicate attribute", "#!txtape/v1\n-- a, mode=0644, mode=0600\n", 2, `duplicate attribute "mode"`},
		{"unknown type", "#!txtape/v1\n-- a, type=fifo\n", 2, `unknown type "fifo"`},
		{"non-octal mode", "#!txtape/v1\n-- a, mode=0989\n", 2, `invalid mode "0989"`},
		{"mode beyond permissions", "#!txtape/v1\n-- a, mode=04755\n", 2, `invalid mode "04755"`},
		{"zero mode", "#!txtape/v1\n-- a, mode=0000\n", 2, `unsupported mode "0000"`},
		{"unknown encoding", "#!txtape/v1\n-- a, encoding=utf8\n", 2, `unknown encoding "utf8"`},
		{
			"directory encoding", "#!txtape/v1\n-- a, type=dir, encoding=hex\n",
			2, `"encoding" does not apply to dir entries`,
		},
		{
			"symlink mode", "#!txtape/v1\n-- a, type=symlink, mode=0777\n",
			2, `"mode" does not apply to symlink entries`,
		},
		{
			"final newline of hex", "#!txtape/v1\n-- a, encoding=hex, final-newline=false\n",
			2, "applies only to plaintext",
		},
		{
			"invalid final newline", "#!txtape/v1\n-- a, final-newline=no\n",
			2, `invalid final-newline value "no"`,
		},
		{"final newline of nothing", "#!txtape/v1\n-- a, final-newline=false\n-- b\n", 2, "needs content"},
		{"parent reference", "#!txtape/v1\n-- a/../b\n", 2, `invalid name "a/../b"`},
		{"absolute name", "#!txtape/v1\n-- /etc/passwd\n", 2, "name is absolute"},
		{"trailing slash", "#!txtape/v1\n-- dir/\n", 2, "declare directories with type=dir"},
		{"name of invalid UTF-8", "#!txtape/v1\n-- \"\\xff\"\n", 2, "name is not valid UTF-8"},
		{"empty name", "#!txtape/v1\n-- \"\"\n", 2, `invalid name "": empty name`},
		{"root name", "#!txtape/v1\n-- .\n", 2, "name refers to the root directory"},
		{"directory content", "#!txtape/v1\n-- d, type=dir\n\nx\n", 3, `entry "d": directory has content`},
		{
			"symlink without target", "#!txtape/v1\n-- l, type=symlink\n-- a\n",
			2, `entry "l": symlink has no target`,
		},
		{
			"symlink with blank target", "#!txtape/v1\n-- l, type=symlink\n\n",
			2, `entry "l": symlink has no target`,
		},
		{
			"symlink of two lines", "#!txtape/v1\n-- l, type=symlink\na\nb\n",
			4, "symlink target spans more than one line",
		},
		{"invalid base64", "#!txtape/v1\n-- a, encoding=base64\naGVsbG8\n", 2, "decode base64"},
		{"invalid hex", "#!txtape/v1\n-- a, encoding=hex\nabc\n", 2, "decode hex"},
		{
			"hexdump offset",
			"#!txtape/v1\n-- a, encoding=hexdump\n00000000  61\n00000002  62\n",
			4,
			"offset 00000002, want 00000001",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive, err := Parse([]byte(tt.input))
			if err == nil {
				t.Fatalf("Parse succeeded with %#v, want error %q", archive, tt.wantErr)
			}
			var parseErr *ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("Parse error %v is %T, want *ParseError", err, err)
			}
			if parseErr.Line != tt.wantLine {
				t.Errorf("Parse error %q on line %d, want line %d", err, parseErr.Line, tt.wantLine)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Parse error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestParseFile checks that ParseFile names the file in its errors.
func TestParseFile(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.txtape")
	invalid := filepath.Join(dir, "invalid.txtape")
	writeFile(t, valid, "#!txtape/v1\n-- a\nx\n")
	writeFile(t, invalid, "#!txtape/v1\n-- a\n--\n")

	archive, err := ParseFile(valid)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	want := &Archive{Files: []File{{Name: "a", Data: []byte("x\n")}}}
	if !reflect.DeepEqual(archive, want) {
		t.Errorf("ParseFile mismatch\ngot:  %#v\nwant: %#v", archive, want)
	}

	_, err = ParseFile(invalid)
	wantErr := invalid + ":3: marker has no entry name"
	if err == nil || err.Error() != wantErr {
		t.Errorf("ParseFile error %v, want %q", err, wantErr)
	}

	_, err = ParseFile(filepath.Join(dir, "missing.txtape"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ParseFile of a missing file reports %v, want os.ErrNotExist", err)
	}
}

// TestParseErrorFormat checks both layouts of ParseError messages.
func TestParseErrorFormat(t *testing.T) {
	cause := errors.New("bad")
	tests := []struct {
		err  *ParseError
		want string
	}{
		{&ParseError{Line: 7, Err: cause}, "line 7: bad"},
		{&ParseError{File: "testdata/a.txtape", Line: 7, Err: cause}, "testdata/a.txtape:7: bad"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
		if !errors.Is(tt.err, cause) {
			t.Errorf("%q does not unwrap to its cause", tt.err)
		}
	}
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
