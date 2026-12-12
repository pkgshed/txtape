package txtape

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// maxSymlinkHops bounds how many symbolic links one lookup follows, the limit
// that Linux applies as well.
const maxSymlinkHops = 40

var (
	errSymlinkLoop = errors.New("too many levels of symbolic links")
	errIsDir       = errors.New("is a directory")
	errNotDir      = errors.New("not a directory")
)

// FS is a read-only file system that serves the entries of an archive. It
// implements [fs.FS], [fs.ReadFileFS], [fs.ReadDirFS], [fs.StatFS] and
// [fs.ReadLinkFS], and is safe for concurrent use.
//
// Open, ReadFile, ReadDir and Stat follow symbolic links. Lstat and ReadLink
// do not follow a link in the final element of the name. A link target is
// resolved relative to the directory that holds the link, and ".." in a
// target leaves the directory that the lookup reached, as on POSIX systems.
// A target that is absolute or climbs above the root names nothing, so
// following it reports [fs.ErrNotExist], as [testing/fstest.MapFS] does.
//
// Every file reports the zero modification time.
type FS struct {
	root *node
}

var (
	_ fs.ReadFileFS = (*FS)(nil)
	_ fs.ReadDirFS  = (*FS)(nil)
	_ fs.StatFS     = (*FS)(nil)
	_ fs.ReadLinkFS = (*FS)(nil)
)

// node is a file, directory or symbolic link in the tree of an FS.
type node struct {
	name     string      // base name, or "." for the root
	mode     fs.FileMode // type bits and permissions
	data     []byte      // file content or link target
	parent   *node       // nil for the root
	children []*node     // directory entries, sorted by name
}

func (n *node) isDir() bool { return n.mode.IsDir() }

func (n *node) isSymlink() bool { return n.mode.Type() == fs.ModeSymlink }

func (n *node) child(name string) *node {
	index, found := slices.BinarySearchFunc(n.children, name, compareNodeName)
	if !found {
		return nil
	}
	return n.children[index]
}

func (n *node) addChild(child *node) {
	index, _ := slices.BinarySearchFunc(n.children, child.name, compareNodeName)
	n.children = slices.Insert(n.children, index, child)
}

func compareNodeName(n *node, name string) int { return strings.Compare(n.name, name) }

// FS returns a file system that serves the entries of a. The file system holds
// a copy of the entries, so later changes to a do not affect it.
//
// FS reports entries that Parse would reject, and entries that contradict each
// other: duplicate names, and names below an entry that is not a directory.
// The parents of every entry exist implicitly with mode 0755.
func (a *Archive) FS() (*FS, error) {
	b := treeBuilder{
		root:     &node{name: ".", mode: fs.ModeDir | defaultDirMode},
		declared: make(map[string]bool, len(a.Files)),
	}
	for _, f := range a.Files {
		if err := checkFile(f); err != nil {
			return nil, err
		}
		if err := b.add(f); err != nil {
			return nil, err
		}
	}
	return &FS{root: b.root}, nil
}

// treeBuilder assembles the tree of an FS from archive entries.
type treeBuilder struct {
	root     *node
	declared map[string]bool // names of the entries added so far
}

func (b *treeBuilder) add(f File) error {
	if b.declared[f.Name] {
		return fmt.Errorf("duplicate entry %q", f.Name)
	}
	b.declared[f.Name] = true

	dirName, base := path.Split(f.Name)
	parent, err := b.ensureDir(strings.TrimSuffix(dirName, "/"))
	if err != nil {
		return fmt.Errorf("entry %q: %w", f.Name, err)
	}

	existing := parent.child(base)
	if existing == nil {
		parent.addChild(newNode(f, base, parent))
		return nil
	}
	// Only a directory implied by earlier entries can be in place already.
	if f.Type != TypeDir {
		return fmt.Errorf("entry %q: conflicts with the directory that other entries imply", f.Name)
	}
	existing.mode = fs.ModeDir | permissions(f)
	return nil
}

// ensureDir returns the directory named by dirName, creating any directories
// that are missing on the way.
func (b *treeBuilder) ensureDir(dirName string) (*node, error) {
	dir := b.root
	if dirName == "" {
		return dir, nil
	}
	elements := strings.Split(dirName, "/")
	for i, element := range elements {
		child := dir.child(element)
		if child == nil {
			child = &node{name: element, mode: fs.ModeDir | defaultDirMode, parent: dir}
			dir.addChild(child)
		}
		if !child.isDir() {
			return nil, fmt.Errorf("parent %q is not a directory", path.Join(elements[:i+1]...))
		}
		dir = child
	}
	return dir, nil
}

func newNode(f File, name string, parent *node) *node {
	return &node{
		name:   name,
		mode:   typeBits(f.Type) | permissions(f),
		data:   bytes.Clone(f.Data),
		parent: parent,
	}
}

// typeBits returns the fs.FileMode type bits of entries of type t.
func typeBits(t Type) fs.FileMode {
	switch t {
	case TypeDir:
		return fs.ModeDir
	case TypeSymlink:
		return fs.ModeSymlink
	default:
		return 0
	}
}

// permissions returns the permission bits that f reports, applying the
// default of its type.
func permissions(f File) fs.FileMode {
	switch {
	case f.Type == TypeSymlink:
		return symlinkMode
	case f.Mode != 0:
		return f.Mode
	case f.Type == TypeDir:
		return defaultDirMode
	default:
		return defaultFileMode
	}
}

// linkPolicy says what a lookup does with a symbolic link in the final element
// of a name. Links in the other elements are always followed.
type linkPolicy uint8

const (
	followLink linkPolicy = iota // resolve the link, as stat does
	keepLink                     // return the link itself, as lstat does
)

// lookup finds the node that name refers to.
func (fsys *FS) lookup(name string, policy linkPolicy) (*node, error) {
	if !fs.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	r := resolver{
		current: fsys.root,
		pending: strings.Split(name, "/"),
		policy:  policy,
	}
	return r.resolve()
}

// resolver walks a name element by element, splicing in the target of each
// symbolic link that it follows.
type resolver struct {
	current *node    // node reached so far
	pending []string // elements still to walk
	policy  linkPolicy
	hops    int // symbolic links followed so far
}

func (r *resolver) resolve() (*node, error) {
	for len(r.pending) > 0 {
		element := r.pending[0]
		r.pending = r.pending[1:]
		if err := r.walk(element); err != nil {
			return nil, err
		}
	}
	return r.current, nil
}

// walk moves from the current node to element.
func (r *resolver) walk(element string) error {
	if !r.current.isDir() {
		return fs.ErrNotExist
	}
	switch element {
	case "", ".":
		return nil
	case "..":
		return r.climb()
	}

	child := r.current.child(element)
	if child == nil {
		return fs.ErrNotExist
	}
	isFinal := len(r.pending) == 0
	if child.isSymlink() && (!isFinal || r.policy == followLink) {
		return r.follow(child)
	}
	r.current = child
	return nil
}

// climb moves to the parent of the current directory. Climbing above the root
// leaves the archive, where nothing exists.
func (r *resolver) climb() error {
	if r.current.parent == nil {
		return fs.ErrNotExist
	}
	r.current = r.current.parent
	return nil
}

// follow continues the walk at the target of link, relative to the directory
// that holds link.
func (r *resolver) follow(link *node) error {
	r.hops++
	if r.hops > maxSymlinkHops {
		return errSymlinkLoop
	}
	target := string(link.data)
	if path.IsAbs(target) {
		return fs.ErrNotExist
	}
	r.pending = append(strings.Split(target, "/"), r.pending...)
	return nil
}

// Open opens the named file, following symbolic links. A directory opens as
// an [fs.ReadDirFile].
func (fsys *FS) Open(name string) (fs.File, error) {
	n, err := fsys.lookup(name, followLink)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	info := fileInfo{name: path.Base(name), node: n}
	if n.isDir() {
		return &openDir{path: name, info: info, entries: dirEntries(n)}, nil
	}
	return &openFile{path: name, info: info, reader: bytes.NewReader(n.data)}, nil
}

// ReadFile returns the content of the named file, following symbolic links.
// The caller may modify the returned slice.
func (fsys *FS) ReadFile(name string) ([]byte, error) {
	n, err := fsys.lookup(name, followLink)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if n.isDir() {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errIsDir}
	}
	return bytes.Clone(n.data), nil
}

// ReadDir returns the entries of the named directory sorted by name,
// following symbolic links.
func (fsys *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	n, err := fsys.lookup(name, followLink)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if !n.isDir() {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errNotDir}
	}
	return dirEntries(n), nil
}

// Stat describes the named file, following symbolic links.
func (fsys *FS) Stat(name string) (fs.FileInfo, error) {
	return fsys.stat("stat", name, followLink)
}

// Lstat describes the named file. A symbolic link in the final element of
// name is described itself rather than followed.
func (fsys *FS) Lstat(name string) (fs.FileInfo, error) {
	return fsys.stat("lstat", name, keepLink)
}

func (fsys *FS) stat(op, name string, policy linkPolicy) (fs.FileInfo, error) {
	n, err := fsys.lookup(name, policy)
	if err != nil {
		return nil, &fs.PathError{Op: op, Path: name, Err: err}
	}
	return fileInfo{name: path.Base(name), node: n}, nil
}

// ReadLink returns the target of the named symbolic link. It reports
// [fs.ErrInvalid] when name is not a symbolic link.
func (fsys *FS) ReadLink(name string) (string, error) {
	n, err := fsys.lookup(name, keepLink)
	if err != nil {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: err}
	}
	if !n.isSymlink() {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	return string(n.data), nil
}

func dirEntries(dir *node) []fs.DirEntry {
	entries := make([]fs.DirEntry, 0, len(dir.children))
	for _, child := range dir.children {
		entries = append(entries, fs.FileInfoToDirEntry(fileInfo{name: child.name, node: child}))
	}
	return entries
}
