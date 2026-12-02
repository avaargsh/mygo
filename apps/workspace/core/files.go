package core

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// FileBrowser lists directories within an explicitly granted OS root.
type FileBrowser struct {
	root    fs.ReadLinkFS
	open    func(string) (fs.File, error)
	current string
	entries []FileEntry
}

type FileEntry struct {
	Name      string
	Directory bool
	Regular   bool
	Symlink   bool
}

// MaxFileReadBytes bounds a single in-memory preview.
const MaxFileReadBytes int64 = 1 << 20

func NewFileBrowser(root *os.Root) (*FileBrowser, error) {
	if root == nil {
		return nil, errors.New("directory not authorized")
	}
	return newFileBrowser(root.FS().(fs.ReadLinkFS), func(name string) (fs.File, error) {
		return root.OpenFile(filepath.FromSlash(name), fileBrowserOpenFlags, 0)
	})
}

// The filesystem seam keeps the listing and preview rules testable without I/O.
func newFileBrowser(root fs.ReadLinkFS, open func(string) (fs.File, error)) (*FileBrowser, error) {
	b := &FileBrowser{root: root, open: open, current: "."}
	if err := b.Refresh(); err != nil {
		return nil, err
	}
	return b, nil
}
func (b *FileBrowser) Path() string         { return b.current }
func (b *FileBrowser) Entries() []FileEntry { return append([]FileEntry(nil), b.entries...) }
func (b *FileBrowser) Refresh() error       { return b.load(b.current) }
func (b *FileBrowser) Up() error {
	if b.current == "." {
		return nil
	}
	return b.load(path.Dir(b.current))
}
func (b *FileBrowser) Enter(name string) error {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "/\\") {
		return errors.New("invalid directory name")
	}
	for _, e := range b.entries {
		if e.Name == name && e.Directory {
			return b.load(path.Join(b.current, name))
		}
	}
	return errors.New("not a listed directory")
}

// ReadFile reads a listed regular file within a strict caller-supplied limit.
// It does not follow entries identified as symlinks by the directory snapshot.
func (b *FileBrowser) ReadFile(name string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > MaxFileReadBytes {
		return nil, errors.New("file preview limit must be between 1 byte and 1 MiB")
	}
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "/\\") {
		return nil, errors.New("invalid file name")
	}
	found := false
	for _, e := range b.entries {
		if e.Name == name && e.Regular && !e.Symlink {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("file is not a listed regular file")
	}
	file, info, err := b.openChecked(path.Join(b.current, name), false)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info.Size() < 0 || info.Size() > maxBytes {
		return nil, errors.New("file exceeds preview size limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("file exceeds preview size limit")
	}
	return data, nil
}
func (b *FileBrowser) load(p string) error {
	file, _, err := b.openChecked(p, true)
	if err != nil {
		return err
	}
	defer file.Close()
	dir, ok := file.(fs.ReadDirFile)
	if !ok {
		return errors.New("directory listing unavailable")
	}
	const maxEntries = 5000
	var entries []fs.DirEntry
	for {
		batch, err := dir.ReadDir(maxEntries + 1 - len(entries))
		entries = append(entries, batch...)
		if len(entries) > maxEntries {
			return errors.New("directory exceeds 5000-entry listing limit")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	next := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		next = append(next, FileEntry{
			Name: e.Name(), Directory: e.IsDir(),
			Regular: mode.IsRegular(), Symlink: mode&fs.ModeSymlink != 0,
		})
	}
	b.current, b.entries = p, next
	return nil
}

// checkPath validates every component, rather than trusting a stale directory
// snapshot or following a newly substituted symlink in a parent directory.
func (b *FileBrowser) checkPath(p string, directory bool) (fs.FileInfo, error) {
	parts := strings.Split(p, "/")
	for i := range parts {
		name := strings.Join(parts[:i+1], "/")
		info, err := b.root.Lstat(name)
		if err != nil {
			return nil, err
		}
		last := i == len(parts)-1
		switch {
		case !last || directory:
			if !info.IsDir() {
				return nil, errors.New("path is no longer a regular directory; refresh files")
			}
		case !info.Mode().IsRegular():
			return nil, errors.New("file is no longer a regular file; refresh files")
		}
		if last {
			return info, nil
		}
	}
	return nil, errors.New("invalid path")
}

// On Unix the rooted opener uses nonblocking mode, so even a FIFO substituted
// between Lstat and Open cannot hang the UI during open. Check the actual
// opened handle before reading, then check the path again. The OS root is the
// containment boundary; these checks do not make concurrent rename atomic.
func (b *FileBrowser) openChecked(p string, directory bool) (fs.File, fs.FileInfo, error) {
	before, err := b.checkPath(p, directory)
	if err != nil {
		return nil, nil, err
	}
	file, err := b.open(p)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && ((directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular())) {
		err = errors.New("file type changed; refresh files")
	}
	if err == nil {
		var after fs.FileInfo
		after, err = b.checkPath(p, directory)
		if _, osFile := file.(*os.File); err == nil && osFile &&
			(!os.SameFile(before, info) || !os.SameFile(info, after)) {
			err = errors.New("file changed; refresh files")
		}
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}
