package txtape

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestFormat checks the canonical text that Format writes.
func TestFormat(t *testing.T) {
	tests := []struct {
		name    string
		archive *Archive
		want    string
	}{
		{
			name:    "empty",
			archive: &Archive{},
			want:    "#!txtape/v1\n",
		},
		{
			name: "entry types in canonical attribute order",
			archive: &Archive{
				Description: "Fixture.\n",
				Files: []File{
					{Name: "bin/run.sh", Mode: 0o755, Data: []byte("#!/bin/sh\n")},
					{Name: "private", Type: TypeDir, Mode: 0o700},
					{Name: "empty", Type: TypeDir},
					{Name: "current", Type: TypeSymlink, Data: []byte("releases/v2")},
					{Name: "empty.txt"},
				},
			},
			want: "#!txtape/v1\n" +
				"Fixture.\n" +
				"-- bin/run.sh, mode=0755\n" +
				"#!/bin/sh\n" +
				"-- private, type=dir, mode=0700\n" +
				"-- empty, type=dir\n" +
				"-- current, type=symlink\n" +
				"releases/v2\n" +
				"-- empty.txt\n",
		},
		{
			name: "custom delimiter",
			archive: &Archive{
				Delimiter: "~~~",
				Files:     []File{{Name: "query.sql", Data: []byte("-- a comment\nSELECT 1;\n")}},
			},
			want: "#!txtape/v1 delimiter=~~~\n" +
				"~~~ query.sql\n" +
				"-- a comment\n" +
				"SELECT 1;\n",
		},
		{
			name: "content without final newline",
			archive: &Archive{
				Files: []File{
					{Name: "out.json", Data: []byte(`{"a":1}`)},
					{Name: "hex.bin", Encoding: EncodingHex, Data: []byte("no newline")},
				},
			},
			want: "#!txtape/v1\n" +
				"-- out.json, final-newline=false\n" +
				"{\"a\":1}\n" +
				"-- hex.bin, encoding=hex\n" +
				"6e6f206e65776c696e65\n",
		},
		{
			name: "wrapped encodings",
			archive: &Archive{
				Files: []File{
					{Name: "a.b64", Encoding: EncodingBase64, Data: bytes.Repeat([]byte{0xff}, 60)},
					{Name: "a.hex", Encoding: EncodingHex, Data: bytes.Repeat([]byte{0xab}, 33)},
					{Name: "a.dump", Encoding: EncodingHexdump, Data: []byte("hi")},
				},
			},
			want: "#!txtape/v1\n" +
				"-- a.b64, encoding=base64\n" +
				strings.Repeat("/", 76) + "\n" +
				"////\n" +
				"-- a.hex, encoding=hex\n" +
				strings.Repeat("ab", 32) + "\n" +
				"ab\n" +
				"-- a.dump, encoding=hexdump\n" +
				"00000000  68 69                                             |hi|\n" +
				"00000002\n",
		},
		{
			name:    "description without final newline",
			archive: &Archive{Description: "note"},
			want:    "#!txtape/v1\nnote\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Format(tt.archive)
			if err != nil {
				t.Fatalf("Format: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Format mismatch\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestFormatQuotesNames checks that names with syntax characters are quoted and read back unchanged.
func TestFormatQuotesNames(t *testing.T) {
	names := []string{"my file.txt", "a,b", "x=y", `"quoted"`, "bell\a", "trailing ", "päth/ünïcode", "colon:ok"}
	archive := &Archive{}
	for _, name := range names {
		archive.Files = append(archive.Files, File{Name: name})
	}

	formatted, err := Format(archive)
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	for _, want := range []string{
		`-- "my file.txt"`, `-- "a,b"`, `-- "x=y"`, `-- "\"quoted\""`, `-- "bell\a"`,
		`-- "trailing "`, "-- päth/ünïcode", "-- colon:ok",
	} {
		if !strings.Contains(string(formatted), want+"\n") {
			t.Errorf("Format output lacks the line %q:\n%s", want, formatted)
		}
	}

	parsed, err := Parse(formatted)
	if err != nil {
		t.Fatalf("Parse of formatted archive: %v\n%s", err, formatted)
	}
	if !reflect.DeepEqual(parsed, archive) {
		t.Errorf("round trip mismatch\ngot:  %#v\nwant: %#v", parsed, archive)
	}
}

// TestFormatErrors checks that Format refuses entries that Parse would reject or read differently.
func TestFormatErrors(t *testing.T) {
	tests := []struct {
		name    string
		archive *Archive
		wantErr string
	}{
		{
			name:    "content line starting with the delimiter",
			archive: &Archive{Files: []File{{Name: "q.sql", Data: []byte("SELECT 1;\n-- comment\n")}}},
			wantErr: `entry "q.sql": content line 2 would read as a marker for delimiter "--"`,
		},
		{
			name:    "content line of the delimiter alone",
			archive: &Archive{Files: []File{{Name: "a", Data: []byte("--")}}},
			wantErr: "content line 1 would read as a marker",
		},
		{
			name:    "symlink target starting with the delimiter",
			archive: &Archive{Files: []File{{Name: "l", Type: TypeSymlink, Data: []byte("-- x")}}},
			wantErr: "content line 1 would read as a marker",
		},
		{
			name: "hexdump offsets that look like markers",
			archive: &Archive{
				Delimiter: "00000000",
				Files:     []File{{Name: "a", Encoding: EncodingHexdump, Data: []byte("x")}},
			},
			wantErr: "content line 1 would read as a marker",
		},
		{
			name:    "description line starting with the delimiter",
			archive: &Archive{Description: "intro\n-- not an entry\n"},
			wantErr: "description line 2 would read as a marker",
		},
		{
			name:    "delimiter with white space",
			archive: &Archive{Delimiter: "- -"},
			wantErr: "contains white space",
		},
		{
			name:    "invalid name",
			archive: &Archive{Files: []File{{Name: "a//b"}}},
			wantErr: `invalid name "a//b"`,
		},
		{
			name:    "unknown type",
			archive: &Archive{Files: []File{{Name: "a", Type: 9}}},
			wantErr: `entry "a": unknown type Type(9)`,
		},
		{
			name:    "unknown encoding",
			archive: &Archive{Files: []File{{Name: "a", Encoding: 9}}},
			wantErr: `entry "a": unknown encoding Encoding(9)`,
		},
		{
			name:    "mode beyond permissions",
			archive: &Archive{Files: []File{{Name: "a", Mode: fs.ModeSetuid | 0o755}}},
			wantErr: "has bits beyond the permissions",
		},
		{
			name:    "directory mode beyond permissions",
			archive: &Archive{Files: []File{{Name: "d", Type: TypeDir, Mode: fs.ModeSticky | 0o777}}},
			wantErr: "has bits beyond the permissions",
		},
		{
			name:    "directory with content",
			archive: &Archive{Files: []File{{Name: "d", Type: TypeDir, Data: []byte("x")}}},
			wantErr: `entry "d": directory has content`,
		},
		{
			name:    "directory with encoding",
			archive: &Archive{Files: []File{{Name: "d", Type: TypeDir, Encoding: EncodingHex}}},
			wantErr: "directories take no encoding",
		},
		{
			name: "symlink with mode",
			archive: &Archive{Files: []File{
				{Name: "l", Type: TypeSymlink, Mode: 0o777, Data: []byte("x")},
			}},
			wantErr: "symlinks take no mode",
		},
		{
			name: "symlink with encoding",
			archive: &Archive{Files: []File{
				{Name: "l", Type: TypeSymlink, Encoding: EncodingHex, Data: []byte("x")},
			}},
			wantErr: "symlinks take no encoding",
		},
		{
			name:    "symlink without target",
			archive: &Archive{Files: []File{{Name: "l", Type: TypeSymlink}}},
			wantErr: "symlink has no target",
		},
		{
			name:    "symlink target with newline",
			archive: &Archive{Files: []File{{Name: "l", Type: TypeSymlink, Data: []byte("a\nb")}}},
			wantErr: "symlink target contains a newline",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Format(tt.archive)
			if err == nil {
				t.Fatalf("Format succeeded with\n%s\nwant error %q", got, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Format error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestFormatRoundTripsTestdata checks that the fixtures are canonical: Format
// writes back exactly what Parse read.
func TestFormatRoundTripsTestdata(t *testing.T) {
	names, err := filepath.Glob(filepath.Join("testdata", "*.txtape"))
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no fixtures in testdata")
	}
	for _, name := range names {
		t.Run(filepath.Base(name), func(t *testing.T) {
			original, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			archive, err := ParseFile(name)
			if err != nil {
				t.Fatal(err)
			}
			formatted, err := Format(archive)
			if err != nil {
				t.Fatalf("Format: %v", err)
			}
			if !bytes.Equal(formatted, original) {
				t.Errorf("Format does not reproduce the fixture\ngot:\n%s\nwant:\n%s",
					formatted, original)
			}
		})
	}
}
