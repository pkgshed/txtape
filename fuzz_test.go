package txtape

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// fuzzHexdumpLimit keeps squeezed hexdumps from allocating much while the
// fuzzer explores large offsets.
const fuzzHexdumpLimit = 1 << 16

// FuzzParse checks that Parse terminates on arbitrary bytes and that every
// archive it accepts survives Format unchanged, both as an Archive and as the
// canonical text that Format writes.
func FuzzParse(f *testing.F) {
	addFixtureSeeds(f)
	for _, seed := range []string{
		"",
		"#!txtape/v1\n",
		"#!txtape/v1 delimiter=\"a b\"\n",
		"#!txtape/v1\n-- a, final-newline=false\nx\n",
		"#!txtape/v1\n-- \"a,b\", mode=0600\n-- d, type=dir\n-- l, type=symlink\nd\n",
		"#!txtape/v1\n-- a, encoding=base64\naGk=\n-- b, encoding=hex\n6869\n",
		"#!txtape/v1\n-- a, encoding=hexdump\n" +
			"00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n*\n00000040\n",
		"#!txtape/v1\r\n-- a\r\nb\r\n",
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		archive, err := parse("", data, fuzzHexdumpLimit)
		if err != nil {
			return
		}
		formatted, err := Format(archive)
		if err != nil {
			t.Fatalf("Format rejected a parsed archive: %v\narchive: %#v", err, archive)
		}
		reparsed, err := parse("", formatted, fuzzHexdumpLimit)
		if err != nil {
			t.Fatalf("Parse rejected formatted output: %v\n%s", err, formatted)
		}
		if !reflect.DeepEqual(reparsed, archive) {
			t.Fatalf("round trip changed the archive\nfirst:  %#v\nsecond: %#v", archive, reparsed)
		}
		reformatted, err := Format(reparsed)
		if err != nil || !bytes.Equal(reformatted, formatted) {
			t.Fatalf("Format is not canonical: %v\nfirst:\n%s\nsecond:\n%s", err, formatted, reformatted)
		}
		walkFS(t, archive)
	})
}

// walkFS reads every file of the archive's file system, when the entries are
// consistent enough to form one.
func walkFS(t *testing.T, archive *Archive) {
	fsys, err := archive.FS()
	if err != nil {
		return
	}
	err = fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			_, err = fsys.ReadFile(name)
		}
		return err
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
}

func addFixtureSeeds(f *testing.F) {
	names, err := filepath.Glob(filepath.Join("testdata", "*.txtape"))
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
}
