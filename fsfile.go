package txtape

import (
	"bytes"
	"io"
	"io/fs"
	"slices"
	"time"
)

// fileInfo describes a node under the name it was looked up by.
type fileInfo struct {
	name string
	node *node
}

var _ fs.FileInfo = fileInfo{}

func (i fileInfo) Name() string { return i.name }

// Size returns the length of the content for files and of the target for
// symbolic links, as lstat does.
func (i fileInfo) Size() int64 {
	if i.node.isDir() {
		return 0
	}
	return int64(len(i.node.data))
}

func (i fileInfo) Mode() fs.FileMode { return i.node.mode }

func (i fileInfo) ModTime() time.Time { return time.Time{} }

func (i fileInfo) IsDir() bool { return i.node.isDir() }

func (i fileInfo) Sys() any { return nil }

func (i fileInfo) String() string { return fs.FormatFileInfo(i) }

// openFile is an open regular file. It supports reading, seeking and reading at
// offsets.
type openFile struct {
	path   string
	info   fileInfo
	reader *bytes.Reader
}

var (
	_ io.Seeker   = (*openFile)(nil)
	_ io.ReaderAt = (*openFile)(nil)
)

func (f *openFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (f *openFile) Read(p []byte) (int, error) { return f.reader.Read(p) }

func (f *openFile) Seek(offset int64, whence int) (int64, error) {
	position, err := f.reader.Seek(offset, whence)
	if err != nil {
		return 0, &fs.PathError{Op: "seek", Path: f.path, Err: fs.ErrInvalid}
	}
	return position, nil
}

func (f *openFile) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, &fs.PathError{Op: "read", Path: f.path, Err: fs.ErrInvalid}
	}
	return f.reader.ReadAt(p, offset)
}

func (f *openFile) Close() error { return nil }

// openDir is an open directory. It lists its entries once, in name order.
type openDir struct {
	path    string
	info    fileInfo
	entries []fs.DirEntry
	offset  int // number of entries returned so far
}

var _ fs.ReadDirFile = (*openDir)(nil)

func (d *openDir) Stat() (fs.FileInfo, error) { return d.info, nil }

func (d *openDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.path, Err: errIsDir}
}

// ReadDir follows the contract of fs.ReadDirFile: with count > 0 it returns at
// most count entries and io.EOF once none remain, and otherwise it returns all
// remaining entries.
func (d *openDir) ReadDir(count int) ([]fs.DirEntry, error) {
	remaining := d.entries[d.offset:]
	if count <= 0 {
		d.offset = len(d.entries)
		return slices.Clone(remaining), nil
	}
	if len(remaining) == 0 {
		return nil, io.EOF
	}

	n := min(count, len(remaining))
	d.offset += n
	return slices.Clone(remaining[:n]), nil
}

func (d *openDir) Close() error { return nil }
