package core

import (
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
)

// readDirectorySnapshot owns file and publishes entries only after a successful close.
func readDirectorySnapshot(file fs.File) ([]FileEntry, error) {
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
	}()
	dir, ok := file.(fs.ReadDirFile)
	if !ok {
		return nil, errors.New("directory listing unavailable")
	}
	const maxEntries = 5000
	var entries []fs.DirEntry
	for {
		batch, err := dir.ReadDir(maxEntries + 1 - len(entries))
		if len(batch) > maxEntries-len(entries) {
			return nil, errors.New("directory exceeds 5000-entry listing limit")
		}
		entries = append(entries, batch...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			return nil, errors.New("directory listing made no progress")
		}
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	next := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		mode := info.Mode()
		next = append(next, FileEntry{
			Name: e.Name(), Directory: e.IsDir(),
			Regular: mode.IsRegular(), Symlink: mode&fs.ModeSymlink != 0,
		})
	}
	closed = true
	if err := file.Close(); err != nil {
		return nil, err
	}
	return next, nil
}
