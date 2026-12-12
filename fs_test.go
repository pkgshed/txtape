package txtape

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// mustFS parses an archive and returns its file system.
func mustFS(t *testing.T, archive string) *FS {
	t.Helper()
	parsed, err := Parse([]byte(archive))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fsys, err := parsed.FS()
	if err != nil {
		t.Fatalf("FS: %v", err)
	}
	return fsys
}

func mustFixtureFS(t *testing.T, name string) *FS {
	t.Helper()
	archive, err := ParseFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := archive.FS()
	if err != nil {
		t.Fatalf("FS: %v", err)
	}
	return fsys
}

// TestFSConformance runs the checks of fstest.TestFS over every fixture.
func TestFSConformance(t *testing.T) {
	tests := []struct {
		fixture  string
		expected []string
	}{
		{
			fixture: "sysfs.txtape",
			expected: []string{
				"block/sda",
				"dev/block/259:0",
				"devices/virtual/block/md0/slaves",
				"devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda/size",
				"firmware",
			},
		},
		{
			fixture: "encodings.txtape",
			expected: []string{
				"bin/pattern.b64",
				"bin/mbr.img",
				"bin/empty.img",
				"notes/file with spaces, and a comma.txt",
				"notes/équipe.txt",
				"empty.txt",
				"secrets",
				"latest",
			},
		},
		{
			fixture:  "nested.txtape",
			expected: []string{"schema.sql", "inner.txtape"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			if err := fstest.TestFS(mustFixtureFS(t, tt.fixture), tt.expected...); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestFSFollowsSymlinks reads files of the sysfs fixture through chains of relative links.
func TestFSFollowsSymlinks(t *testing.T) {
	sysfs := mustFixtureFS(t, "sysfs.txtape")
	tests := []struct {
		name string
		want string
	}{
		{"block/sda/size", "3907029168\n"},
		{"block/sda/device/model", "Example SATA HDD\n"},
		{"dev/block/259:0/device/model", "Example NVMe SSD 1TB\n"},
		{"dev/block/259:1/device/model", "Example NVMe SSD 1TB\n"},
		{"block/nvme0n1/holders/md0/md/level", "raid1\n"},
		{"dev/block/8:0/sda3/holders/dm-2/size", "104857600\n"},
		{"block/md0/size", "1953260544\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fs.ReadFile(sysfs, tt.name)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("ReadFile = %q, want %q", got, tt.want)
			}
		})
	}
}

const linkArchive = "#!txtape/v1\n" +
	"-- real/file.txt\n" +
	"shallow\n" +
	"-- real/deep/file.txt\n" +
	"deep\n" +
	"-- link, type=symlink\n" +
	"real/deep\n" +
	"-- via-parent, type=symlink\n" +
	"link/../file.txt\n" +
	"-- chain, type=symlink\n" +
	"link\n" +
	"-- real/up, type=symlink\n" +
	"..\n" +
	"-- slash, type=symlink\n" +
	"real/deep/\n" +
	"-- dot, type=symlink\n" +
	"./real//deep/./file.txt\n" +
	"-- to-file, type=symlink\n" +
	"real/file.txt\n" +
	"-- loop-a, type=symlink\n" +
	"loop-b\n" +
	"-- loop-b, type=symlink\n" +
	"loop-a\n" +
	"-- self, type=symlink\n" +
	"self/x\n" +
	"-- absolute, type=symlink\n" +
	"/etc/hostname\n" +
	"-- escape, type=symlink\n" +
	"../outside\n" +
	"-- dangling, type=symlink\n" +
	"missing\n"

// TestFSResolvesTargets checks how link targets resolve: physical "..", trailing slashes and "." elements.
func TestFSResolvesTargets(t *testing.T) {
	fsys := mustFS(t, linkArchive)
	tests := []struct {
		name string
		want string
	}{
		// ".." leaves the directory that the link resolved to, as on POSIX
		// systems, rather than cancelling the "link" element lexically.
		{"via-parent", "shallow\n"},
		{"chain/file.txt", "deep\n"},
		{"real/up/real/file.txt", "shallow\n"},
		{"slash/file.txt", "deep\n"},
		{"dot", "deep\n"},
		{"to-file", "shallow\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fsys.ReadFile(tt.name)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("ReadFile = %q, want %q", got, tt.want)
			}
		})
	}

	entries, err := fsys.ReadDir("real/up")
	if err != nil {
		t.Fatalf("ReadDir of a link to the parent: %v", err)
	}
	if got := entryNames(entries); !slices.Contains(got, "real") {
		t.Errorf("ReadDir(real/up) = %q, want the root entries", got)
	}
}

// TestFSLookupErrors checks the errors that every lookup method reports for names that resolve to nothing.
func TestFSLookupErrors(t *testing.T) {
	fsys := mustFS(t, linkArchive)
	tests := []struct {
		name string
		want error
	}{
		{"loop-a", errSymlinkLoop},
		{"self", errSymlinkLoop},
		{"absolute", fs.ErrNotExist},
		{"escape", fs.ErrNotExist},
		{"dangling", fs.ErrNotExist},
		{"missing", fs.ErrNotExist},
		{"real/file.txt/x", fs.ErrNotExist},
		{"to-file/x", fs.ErrNotExist},
		{"/real", fs.ErrInvalid},
		{"real/", fs.ErrInvalid},
		{"real/../link", fs.ErrInvalid},
		{"", fs.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			operations := map[string]func() error{
				"Open":     func() error { _, err := fsys.Open(tt.name); return err },
				"ReadFile": func() error { _, err := fsys.ReadFile(tt.name); return err },
				"ReadDir":  func() error { _, err := fsys.ReadDir(tt.name); return err },
				"Stat":     func() error { _, err := fsys.Stat(tt.name); return err },
			}
			for operation, call := range operations {
				err := call()
				if !errors.Is(err, tt.want) {
					t.Errorf("%s(%q) error = %v, want %v", operation, tt.name, err, tt.want)
				}
				var pathErr *fs.PathError
				if !errors.As(err, &pathErr) || pathErr.Path != tt.name {
					t.Errorf("%s(%q) error = %v, want an *fs.PathError for the name",
						operation, tt.name, err)
				}
			}
		})
	}
}

// TestFSLstatAndReadLink checks that Lstat and ReadLink describe a link in the final element itself.
func TestFSLstatAndReadLink(t *testing.T) {
	fsys := mustFS(t, linkArchive)
	for _, name := range []string{"loop-a", "absolute", "escape", "dangling", "chain"} {
		info, err := fsys.Lstat(name)
		if err != nil {
			t.Errorf("Lstat(%q): %v", name, err)
			continue
		}
		target, err := fsys.ReadLink(name)
		if err != nil {
			t.Errorf("ReadLink(%q): %v", name, err)
			continue
		}
		wantMode := fs.ModeSymlink | 0o777
		if info.Mode() != wantMode || info.Size() != int64(len(target)) || info.Name() != name {
			t.Errorf("Lstat(%q) = %v, want %v of size %d", name, info, wantMode, len(target))
		}
	}

	target, err := fsys.ReadLink("chain/file.txt")
	if !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("ReadLink of a regular file = %q, %v, want fs.ErrInvalid", target, err)
	}
	info, err := fsys.Lstat("chain/file.txt")
	if err != nil || !info.Mode().IsRegular() {
		t.Errorf("Lstat through a link in a parent element = %v, %v, want the regular file", info, err)
	}
	if _, err := fsys.ReadLink("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadLink of a missing name error = %v, want fs.ErrNotExist", err)
	}
	if target, err := fsys.ReadLink("real/up"); err != nil || target != ".." {
		t.Errorf(`ReadLink("real/up") = %q, %v, want ".."`, target, err)
	}
}

// TestFSModes checks the permission bits that entries report, with and without a mode attribute.
func TestFSModes(t *testing.T) {
	fsys := mustFS(t, "#!txtape/v1\n"+
		"-- implied/file.txt\n"+
		"-- run.sh, mode=0755\n"+
		"-- private, type=dir, mode=0700\n"+
		"-- empty, type=dir\n"+
		"-- link, type=symlink\n"+
		"run.sh\n")
	tests := []struct {
		name string
		want fs.FileMode
	}{
		{".", fs.ModeDir | 0o755},
		{"implied", fs.ModeDir | 0o755},
		{"implied/file.txt", 0o644},
		{"run.sh", 0o755},
		{"private", fs.ModeDir | 0o700},
		{"empty", fs.ModeDir | 0o755},
		{"link", 0o755},
	}
	for _, tt := range tests {
		info, err := fsys.Stat(tt.name)
		if err != nil {
			t.Errorf("Stat(%q): %v", tt.name, err)
			continue
		}
		if info.Mode() != tt.want {
			t.Errorf("Stat(%q).Mode() = %v, want %v", tt.name, info.Mode(), tt.want)
		}
		if info.Sys() != nil {
			t.Errorf("Stat(%q).Sys() = %v, want nil", tt.name, info.Sys())
		}
		if !info.ModTime().IsZero() {
			t.Errorf("Stat(%q).ModTime() = %v, want the zero time", tt.name, info.ModTime())
		}
	}
}

// TestFSDirectoryDeclarations checks that a directory entry sets the mode of a directory that other
// entries imply, whichever comes first.
func TestFSDirectoryDeclarations(t *testing.T) {
	tests := []struct {
		name    string
		archive string
		want    fs.FileMode
	}{
		{
			name:    "declared after its contents",
			archive: "#!txtape/v1\n-- d/file\n-- d, type=dir, mode=0700\n",
			want:    fs.ModeDir | 0o700,
		},
		{
			name:    "declared before its contents",
			archive: "#!txtape/v1\n-- d, type=dir, mode=0700\n-- d/file\n",
			want:    fs.ModeDir | 0o700,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := mustFS(t, tt.archive)
			info, err := fsys.Stat("d")
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != tt.want {
				t.Errorf("Stat(d).Mode() = %v, want %v", info.Mode(), tt.want)
			}
			if _, err := fsys.Stat("d/file"); err != nil {
				t.Errorf("Stat(d/file): %v", err)
			}
		})
	}
}

// TestFSBuildErrors checks that FS rejects entries that contradict each other.
func TestFSBuildErrors(t *testing.T) {
	tests := []struct {
		name    string
		files   []File
		wantErr string
	}{
		{
			name:    "duplicate file",
			files:   []File{{Name: "a"}, {Name: "a"}},
			wantErr: `duplicate entry "a"`,
		},
		{
			name:    "duplicate directory",
			files:   []File{{Name: "d", Type: TypeDir}, {Name: "d", Type: TypeDir}},
			wantErr: `duplicate entry "d"`,
		},
		{
			name:    "file below a file",
			files:   []File{{Name: "a"}, {Name: "a/b/c"}},
			wantErr: `entry "a/b/c": parent "a" is not a directory`,
		},
		{
			name: "file below a symlink",
			files: []File{
				{Name: "l", Type: TypeSymlink, Data: []byte("d")},
				{Name: "d", Type: TypeDir},
				{Name: "l/x"},
			},
			wantErr: `entry "l/x": parent "l" is not a directory`,
		},
		{
			name:    "file in place of an implied directory",
			files:   []File{{Name: "a/b"}, {Name: "a"}},
			wantErr: `entry "a": conflicts with the directory that other entries imply`,
		},
		{
			name:    "invalid entry",
			files:   []File{{Name: "a/./b"}},
			wantErr: `invalid name "a/./b"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys, err := (&Archive{Files: tt.files}).FS()
			if err == nil {
				t.Fatalf("FS succeeded with %v, want error %q", fsys, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("FS error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestFSIsIndependentOfArchive checks that changes to the archive or to returned content do not reach
// the file system.
func TestFSIsIndependentOfArchive(t *testing.T) {
	archive := &Archive{Files: []File{{Name: "a", Data: []byte("original")}}}
	fsys, err := archive.FS()
	if err != nil {
		t.Fatal(err)
	}
	archive.Files[0].Data[0] = 'X'
	archive.Files[0].Name = "b"

	first, err := fsys.ReadFile("a")
	if err != nil {
		t.Fatal(err)
	}
	first[0] = 'Y'
	second, err := fsys.ReadFile("a")
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != "original" {
		t.Errorf("ReadFile = %q after changes to the archive and to an earlier result, want %q",
			second, "original")
	}
}

// TestOpenFile checks reading, seeking and reading at offsets of an open file.
func TestOpenFile(t *testing.T) {
	fsys := mustFS(t, "#!txtape/v1\n-- a.txt, final-newline=false\n0123456789\n")
	file := mustOpen(t, fsys, "a.txt")

	head := make([]byte, 4)
	if n, err := file.Read(head); n != 4 || err != nil || string(head) != "0123" {
		t.Errorf("Read = %d, %v, %q, want 4, nil, %q", n, err, head, "0123")
	}

	seeker := file.(io.Seeker)
	if position, err := seeker.Seek(-2, io.SeekEnd); position != 8 || err != nil {
		t.Errorf("Seek(-2, end) = %d, %v, want 8, nil", position, err)
	}
	rest, err := io.ReadAll(file)
	if err != nil || string(rest) != "89" {
		t.Errorf("ReadAll after Seek = %q, %v, want %q", rest, err, "89")
	}
	if _, err := seeker.Seek(-1, io.SeekStart); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("Seek before the start error = %v, want fs.ErrInvalid", err)
	}

	readerAt := file.(io.ReaderAt)
	middle := make([]byte, 3)
	if n, err := readerAt.ReadAt(middle, 5); n != 3 || err != nil || string(middle) != "567" {
		t.Errorf("ReadAt(5) = %d, %v, %q, want 3, nil, %q", n, err, middle, "567")
	}
	if _, err := readerAt.ReadAt(middle, 9); !errors.Is(err, io.EOF) {
		t.Errorf("ReadAt past the end error = %v, want io.EOF", err)
	}
	if _, err := readerAt.ReadAt(middle, -1); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("ReadAt before the start error = %v, want fs.ErrInvalid", err)
	}

	info, err := file.Stat()
	if err != nil || info.Name() != "a.txt" || info.Size() != 10 || info.IsDir() {
		t.Errorf("Stat = %v, %v, want a.txt of size 10", info, err)
	}
	if got, want := fmt.Sprint(info), "-rw-r--r-- 10 0001-01-01 00:00:00 a.txt"; got != want {
		t.Errorf("Stat formats as %q, want %q", got, want)
	}
}

// TestOpenDirectory checks paged ReadDir on an open directory and the errors for treating a
// file as a directory and the other way round.
func TestOpenDirectory(t *testing.T) {
	fsys := mustFS(t, "#!txtape/v1\n-- d/c\n-- d/a\n-- d/b, type=dir\n")
	file := mustOpen(t, fsys, "d")
	dir := file.(fs.ReadDirFile)

	if _, err := dir.Read(make([]byte, 1)); !errors.Is(err, errIsDir) {
		t.Errorf("Read of a directory error = %v, want %v", err, errIsDir)
	}

	first, err := dir.ReadDir(2)
	if err != nil || !slices.Equal(entryNames(first), []string{"a", "b"}) {
		t.Errorf("ReadDir(2) = %q, %v, want [a b], nil", entryNames(first), err)
	}
	second, err := dir.ReadDir(2)
	if err != nil || !slices.Equal(entryNames(second), []string{"c"}) {
		t.Errorf("second ReadDir(2) = %q, %v, want [c], nil", entryNames(second), err)
	}
	if third, err := dir.ReadDir(2); len(third) != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("ReadDir(2) at the end = %q, %v, want none, io.EOF", entryNames(third), err)
	}
	if rest, err := dir.ReadDir(-1); len(rest) != 0 || err != nil {
		t.Errorf("ReadDir(-1) at the end = %q, %v, want none, nil", entryNames(rest), err)
	}

	if _, err := fsys.ReadFile("d"); !errors.Is(err, errIsDir) {
		t.Errorf("ReadFile of a directory error = %v, want %v", err, errIsDir)
	}
	if _, err := fsys.ReadDir("d/a"); !errors.Is(err, errNotDir) {
		t.Errorf("ReadDir of a file error = %v, want %v", err, errNotDir)
	}
}

// TestCopyFS writes an archive to disk, which is how a test hands a fixture to
// code that only reads real files.
func TestCopyFS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symbolic links on Windows requires a privilege")
	}
	fsys := mustFixtureFS(t, "encodings.txtape")
	dir := t.TempDir()
	if err := os.CopyFS(dir, fsys); err != nil {
		t.Fatalf("CopyFS: %v", err)
	}

	target, err := os.Readlink(filepath.Join(dir, "latest"))
	if err != nil || target != "scripts/run.sh" {
		t.Errorf("Readlink(latest) = %q, %v, want %q", target, err, "scripts/run.sh")
	}
	info, err := os.Stat(filepath.Join(dir, "scripts", "run.sh"))
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Errorf("Stat(scripts/run.sh) = %v, %v, want an executable file", info, err)
	}
	image, err := os.ReadFile(filepath.Join(dir, "bin", "mbr.img"))
	if err != nil || len(image) != 512 || !bytes.HasSuffix(image, []byte{0x55, 0xaa}) {
		t.Errorf("ReadFile(bin/mbr.img) = %d bytes, %v, want a 512-byte boot sector", len(image), err)
	}
}

// mustOpen opens name and closes it when the test ends.
func mustOpen(t *testing.T, fsys fs.FS, name string) fs.File {
	t.Helper()
	file, err := fsys.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Errorf("Close(%q): %v", name, err)
		}
	})
	return file
}

func entryNames(entries []fs.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}
