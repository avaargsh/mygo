package core

import (
	"errors"
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"
)

var errListingFixture = errors.New("injected directory failure")

type failingListingFS struct {
	fs.FS
	mode   string
	closes int
}

type failingListingFile struct {
	fs.File
	owner *failingListingFS
}

func (f *failingListingFile) Close() error {
	f.owner.closes++
	err := f.File.Close()
	if err == nil && f.owner.mode == "close" {
		return errListingFixture
	}
	return err
}

type failingListingDir struct {
	*failingListingFile
	reader fs.ReadDirFile
	reads  int
}

type failingListingEntry struct{ fs.DirEntry }

func (e failingListingEntry) Info() (fs.FileInfo, error) { return nil, errListingFixture }

func (d *failingListingDir) ReadDir(n int) ([]fs.DirEntry, error) {
	d.reads++
	switch d.owner.mode {
	case "no-progress":
		return nil, nil
	case "partial-read":
		if d.reads == 1 {
			return d.reader.ReadDir(1)
		}
		entries, _ := d.reader.ReadDir(1)
		return entries, errListingFixture
	case "metadata":
		entries, err := d.reader.ReadDir(n)
		if len(entries) > 0 {
			entries[len(entries)-1] = failingListingEntry{entries[len(entries)-1]}
		}
		return entries, err
	}
	return d.reader.ReadDir(n)
}

func (f *failingListingFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil || name != "docs" || f.mode == "" {
		return file, err
	}
	wrapped := &failingListingFile{File: file, owner: f}
	if f.mode == "unsupported" {
		return wrapped, nil
	}
	return &failingListingDir{failingListingFile: wrapped, reader: file.(fs.ReadDirFile)}, nil
}

func TestFilesListingFailuresPreserveSnapshotAndAllowRecovery(t *testing.T) {
	for _, mode := range []string{"partial-read", "no-progress", "unsupported", "metadata", "close"} {
		t.Run(mode, func(t *testing.T) {
			root := fstest.MapFS{"docs/old.txt": {}}
			fixture := &failingListingFS{FS: root}
			b, err := NewFileBrowser(fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Enter("docs"); err != nil {
				t.Fatal(err)
			}
			before := b.Entries()
			delete(root, "docs/old.txt")
			root["docs/new-a.txt"] = &fstest.MapFile{}
			root["docs/new-b.txt"] = &fstest.MapFile{}
			fixture.mode = mode
			err = b.Refresh()
			if err == nil {
				t.Fatal("failed directory read published as success")
			}
			if mode == "partial-read" || mode == "metadata" || mode == "close" {
				if !errors.Is(err, errListingFixture) {
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if b.Path() != "docs" || !reflect.DeepEqual(b.Entries(), before) {
				t.Fatal("failed refresh changed snapshot")
			}
			if fixture.closes != 1 {
				t.Fatalf("directory close count = %d, want 1", fixture.closes)
			}
			fixture.mode = ""
			if err := b.Refresh(); err != nil {
				t.Fatal(err)
			}
			if got := b.Entries(); len(got) != 2 || got[0].Name != "new-a.txt" || got[1].Name != "new-b.txt" {
				t.Fatalf("recovery listing: %v", got)
			}
		})
	}
}
